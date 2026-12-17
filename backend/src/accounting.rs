use rusqlite::{params, Connection, OptionalExtension};
use serde_json::{json, Value};

use crate::app::App;
use crate::jalali::normalize_jalali;
use crate::ledger::{now_unix, post_journal, JLine};
use crate::util::{
    bad_req, contains_str, created, errf, jarr, jf, ji, jstr, not_found, null_id, ok, round2, AResult, Out, Req, Route,
};

const ALL: &[&str] = &["admin", "cashier", "warehouse", "accountant"];
const ADMIN: &[&str] = &["admin"];
const ACC: &[&str] = &["admin", "accountant"];

fn account_type_valid(t: &str) -> bool {
    contains_str(&["asset", "liability", "equity", "revenue", "expense"], t)
}

fn claim_int(v: &Value, k: &str) -> i64 {
    ji(v, k)
}

fn handle_list_accounts(app: &App, _req: &Req) -> AResult<Out> {
    let conn = app.lock_conn();
    let mut stmt = conn.prepare("SELECT id, code, name, COALESCE(parent_id,0), type, is_group, system FROM accounts ORDER BY code")?;
    let rows = stmt.query_map([], |r| {
        Ok((
            r.get::<_, i64>(0)?,
            r.get::<_, String>(1)?,
            r.get::<_, String>(2)?,
            r.get::<_, i64>(3)?,
            r.get::<_, String>(4)?,
            r.get::<_, i64>(5)?,
            r.get::<_, i64>(6)?,
        ))
    })?;
    let mut out: Vec<Value> = Vec::new();
    let mut idx: std::collections::HashMap<i64, usize> = std::collections::HashMap::new();
    for row in rows {
        let (id, code, name, parent_id, typ, g, s) = row?;
        idx.insert(id, out.len());
        out.push(json!({
            "id": id, "code": code, "name": name, "parent_id": parent_id, "type": typ,
            "is_group": g == 1, "system": s == 1, "balance": 0.0, "map_key": ""
        }));
    }
    drop(stmt);
    if let Ok(mut ms) = conn.prepare("SELECT key, account_id FROM account_maps") {
        if let Ok(mrows) = ms.query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, i64>(1)?))) {
            for m in mrows.flatten() {
                if let Some(i) = idx.get(&m.1) {
                    out[*i]["map_key"] = Value::String(m.0);
                }
            }
        }
    }
    if let Ok(mut bs) = conn.prepare("SELECT account_id, COALESCE(SUM(debit-credit),0) FROM journal_lines GROUP BY account_id") {
        if let Ok(brows) = bs.query_map([], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, f64>(1)?))) {
            for b in brows.flatten() {
                if let Some(i) = idx.get(&b.0) {
                    out[*i]["balance"] = json!(round2(b.1));
                }
            }
        }
    }
    ok(Value::Array(out))
}

fn handle_create_account(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let code = jstr(&v, "code").trim().to_string();
    let name = jstr(&v, "name").trim().to_string();
    let parent_id = ji(&v, "parent_id");
    let mut typ = jstr(&v, "type");
    let is_group = crate::util::jbool(&v, "is_group");
    if code.is_empty() || name.is_empty() {
        return Err(bad_req("کد و نام حساب الزامی است"));
    }
    let conn = app.lock_conn();
    if parent_id > 0 {
        let row: Option<(String, i64)> = conn
            .query_row("SELECT type, is_group FROM accounts WHERE id=?", params![parent_id], |r| Ok((r.get(0)?, r.get(1)?)))
            .optional()?;
        let Some((ptype, is_group_parent)) = row else { return Err(not_found("حساب والد پیدا نشد")) };
        if is_group_parent != 1 {
            return Err(bad_req("حساب والد باید گروه باشد"));
        }
        if typ.is_empty() {
            typ = ptype;
        }
    }
    if !account_type_valid(&typ) {
        return Err(bad_req("نوع حساب نامعتبر است"));
    }
    let g = if is_group { 1 } else { 0 };
    let res = conn.execute(
        "INSERT INTO accounts(code,name,parent_id,type,is_group,system) VALUES(?,?,?,?,?,0)",
        params![code, name, null_id(parent_id), typ, g],
    );
    match res {
        Ok(_) => {
            let id = conn.last_insert_rowid();
            created(json!({"id": id}))
        }
        Err(e) => {
            if e.to_string().to_lowercase().contains("unique") {
                Err(errf(409, "DUPLICATE", "این کد حساب قبلاً ثبت شده است"))
            } else {
                Err(e.into())
            }
        }
    }
}

fn handle_update_account(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let v = req.json()?;
    let mut code = jstr(&v, "code").trim().to_string();
    let mut name = jstr(&v, "name").trim().to_string();
    let conn = app.lock_conn();
    let row: Option<(String, String, i64)> = conn
        .query_row("SELECT code, name, system FROM accounts WHERE id=?", params![id], |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)))
        .optional()?;
    let Some((cur_code, cur_name, system)) = row else { return Err(not_found("حساب پیدا نشد")) };
    if name.is_empty() {
        name = cur_name;
    }
    if code.is_empty() || system == 1 {
        code = cur_code;
    }
    let res = conn.execute("UPDATE accounts SET code=?, name=? WHERE id=?", params![code, name, id]);
    match res {
        Ok(_) => ok(json!({"ok": true})),
        Err(e) => {
            if e.to_string().to_lowercase().contains("unique") {
                Err(errf(409, "DUPLICATE", "این کد حساب قبلاً ثبت شده است"))
            } else {
                Err(e.into())
            }
        }
    }
}

fn count(conn: &Connection, sql: &str, id: i64) -> i64 {
    conn.query_row(sql, params![id], |r| r.get(0)).unwrap_or(0)
}

fn handle_delete_account(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let conn = app.lock_conn();
    let system: Option<i64> = conn.query_row("SELECT system FROM accounts WHERE id=?", params![id], |r| r.get(0)).optional()?;
    let Some(system) = system else { return Err(not_found("حساب پیدا نشد")) };
    if system == 1 {
        return Err(bad_req("حساب‌های پیش‌فرض قابل حذف نیستند"));
    }
    let children = count(&conn, "SELECT COUNT(*) FROM accounts WHERE parent_id=?", id);
    let lines = count(&conn, "SELECT COUNT(*) FROM journal_lines WHERE account_id=?", id);
    let maps = count(&conn, "SELECT COUNT(*) FROM account_maps WHERE account_id=?", id);
    if children > 0 || maps > 0 {
        return Err(bad_req("حساب دارای زیرمجموعه یا نقش پیش‌فرض است و حذف نمی‌شود"));
    }
    if lines > 0 {
        return Err(bad_req("حساب دارای گردش مالی است و حذف نمی‌شود"));
    }
    conn.execute("DELETE FROM accounts WHERE id=?", params![id])?;
    ok(json!({"ok": true}))
}

fn handle_list_journal(app: &App, req: &Req) -> AResult<Out> {
    let from = req.q("from");
    let to = req.q("to");
    let q = req.q("q");
    let source = req.q("source");
    let mut where_parts: Vec<&str> = vec!["1=1"];
    let mut args: Vec<Value> = Vec::new();
    if !from.is_empty() {
        where_parts.push("e.date >= ?");
        args.push(json!(from));
    }
    if !to.is_empty() {
        where_parts.push("e.date <= ?");
        args.push(json!(to));
    }
    if !source.is_empty() {
        where_parts.push("e.source = ?");
        args.push(json!(source));
    }
    if !q.is_empty() {
        where_parts.push("(COALESCE(e.description,'') LIKE ? OR e.ref_type LIKE ? OR CAST(e.number AS TEXT) LIKE ?)");
        let like = format!("%{}%", q);
        args.push(json!(like));
        args.push(json!(like));
        args.push(json!(like));
    }
    let sql = format!(
        "SELECT e.id, e.number, e.date, COALESCE(e.description,''), COALESCE(e.ref_type,''), COALESCE(e.source,''), e.created_at, (SELECT COALESCE(SUM(debit),0) FROM journal_lines l WHERE l.entry_id=e.id) FROM journal_entries e WHERE {} ORDER BY e.date DESC, e.id DESC LIMIT 500",
        where_parts.join(" AND ")
    );
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(&sql)?;
    let rows = stmt.query_map(rusqlite::params_from_iter(args.iter().map(|v| v.as_str().unwrap_or("").to_string())), |r| {
        Ok((
            r.get::<_, i64>(0)?,
            r.get::<_, i64>(1)?,
            r.get::<_, String>(2)?,
            r.get::<_, String>(3)?,
            r.get::<_, String>(4)?,
            r.get::<_, String>(5)?,
            r.get::<_, i64>(6)?,
            r.get::<_, f64>(7)?,
        ))
    })?;
    let mut out = Vec::new();
    for row in rows {
        let (id, number, date, description, ref_type, src, created_at, amount) = row?;
        out.push(json!({
            "id": id, "number": number, "date": date, "description": description,
            "ref_type": ref_type, "source": src, "created_at": created_at, "amount": round2(amount)
        }));
    }
    let _ = claim_int;
    ok(Value::Array(out))
}

fn handle_get_journal(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let conn = app.lock_conn();
    let row: Option<(i64, i64, String, String, Option<String>, Option<String>, i64)> = conn
        .query_row(
            "SELECT id, number, date, COALESCE(description,''), ref_type, source, created_at FROM journal_entries WHERE id=?",
            params![id],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?, r.get(6)?)),
        )
        .optional()?;
    let Some((eid, number, date, description, ref_type, source, created_at)) = row else {
        return Err(not_found("سند پیدا نشد"));
    };
    let mut stmt = conn.prepare(
        "SELECT l.account_id, a.code, a.name, l.debit, l.credit, COALESCE(l.description,'') FROM journal_lines l JOIN accounts a ON a.id=l.account_id WHERE l.entry_id=? ORDER BY l.id",
    )?;
    let rows = stmt.query_map(params![id], |r| {
        Ok((
            r.get::<_, i64>(0)?,
            r.get::<_, String>(1)?,
            r.get::<_, String>(2)?,
            r.get::<_, f64>(3)?,
            r.get::<_, f64>(4)?,
            r.get::<_, String>(5)?,
        ))
    })?;
    let mut lines = Vec::new();
    for row in rows {
        let (account_id, account_code, account_name, debit, credit, desc) = row?;
        lines.push(json!({
            "account_id": account_id, "account_code": account_code, "account_name": account_name,
            "debit": debit, "credit": credit, "description": desc
        }));
    }
    let entry = json!({
        "id": eid, "number": number, "date": date, "description": description,
        "ref_type": ref_type.unwrap_or_default(), "source": source.unwrap_or_default(),
        "created_at": created_at, "lines": Value::Null
    });
    ok(json!({"entry": entry, "lines": lines}))
}

fn parse_jline(v: &Value) -> JLine {
    JLine {
        account_id: ji(v, "account_id"),
        debit: jf(v, "debit"),
        credit: jf(v, "credit"),
        description: jstr(v, "description"),
    }
}

fn handle_create_journal(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let date = normalize_jalali(&jstr(&v, "date")).map_err(|_| bad_req("تاریخ سند نامعتبر است"))?;
    let lines_raw = jarr(&v, "lines");
    if lines_raw.len() < 2 {
        return Err(bad_req("سند باید حداقل دو ردیف داشته باشد"));
    }
    let mut sum_d = 0.0;
    let mut sum_c = 0.0;
    let lines: Vec<JLine> = lines_raw.iter().map(parse_jline).collect();
    for (i, l) in lines.iter().enumerate() {
        if l.debit < 0.0 || l.credit < 0.0 {
            return Err(bad_req("مبلغ ردیف‌ها نمی‌تواند منفی باشد"));
        }
        if (l.debit > 0.0) == (l.credit > 0.0) {
            return Err(bad_req("در هر ردیف فقط یکی از بدهکار یا بستانکار باید مقدار داشته باشد"));
        }
        let is_group: Option<i64> = {
            let conn = app.lock_conn();
            conn.query_row("SELECT is_group FROM accounts WHERE id=?", params![l.account_id], |r| r.get(0)).optional()?
        };
        let Some(is_group) = is_group else {
            let ch = char::from_u32('۱' as u32 + i as u32).unwrap_or('۱');
            return Err(bad_req(format!("حساب ردیف {} نامعتبر است", ch)));
        };
        if is_group == 1 {
            return Err(bad_req("حساب‌های گروهی قابل استفاده در سند نیستند"));
        }
        sum_d += l.debit;
        sum_c += l.credit;
    }
    if (sum_d - sum_c).abs() > 0.01 {
        return Err(errf(400, "UNBALANCED", "سند تراز نیست: جمع بدهکار و بستانکار برابر نیست"));
    }
    let user = req.user();
    let desc = jstr(&v, "description").trim().to_string();
    let mut entry_id = 0i64;
    app.with_tx(|tx| {
        entry_id = post_journal(app, tx, &date, &desc, "manual", 0, "manual", user.id, &lines)?;
        Ok(())
    })?;
    app.audit(user.id, "create_journal", "journal", entry_id, &desc);
    created(json!({"id": entry_id}))
}

fn handle_delete_journal(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let source: Option<String> = {
        let conn = app.lock_conn();
        conn.query_row("SELECT source FROM journal_entries WHERE id=?", params![id], |r| r.get(0)).optional()?
    };
    let Some(source) = source else { return Err(not_found("سند پیدا نشد")) };
    if source != "manual" {
        return Err(bad_req("سندهای خودکار از این بخش قابل حذف نیستند؛ از فاکتور مربوطه استفاده کنید"));
    }
    app.with_tx(|tx| {
        tx.execute("DELETE FROM journal_lines WHERE entry_id=?", params![id])?;
        tx.execute("DELETE FROM journal_entries WHERE id=?", params![id])?;
        Ok(())
    })?;
    app.audit(req.user().id, "delete_journal", "journal", id, "");
    ok(json!({"ok": true}))
}

pub fn routes() -> Vec<Route> {
    vec![
        Route::get("/api/accounts", handle_list_accounts, ACC),
        Route::post("/api/accounts", handle_create_account, ACC),
        Route::put("/api/accounts/{id}", handle_update_account, ACC),
        Route::delete("/api/accounts/{id}", handle_delete_account, ACC),
        Route::get("/api/journal", handle_list_journal, ACC),
        Route::get("/api/journal/{id}", handle_get_journal, ACC),
        Route::post("/api/journal", handle_create_journal, ACC),
        Route::delete("/api/journal/{id}", handle_delete_journal, ADMIN),
    ]
}

#[allow(dead_code)]
fn _unused() {
    let _ = (ALL, now_unix);
}
