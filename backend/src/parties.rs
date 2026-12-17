use rusqlite::types::Value as SqlValue;
use rusqlite::{params, params_from_iter, Connection, OptionalExtension};
use serde_json::{json, Value};

use crate::app::{now_unix, App};
use crate::jalali::{normalize_jalali, today_jalali};
use crate::ledger::{add_party_ledger, post_journal, JLine};
use crate::util::{bad_req, contains_str, created, jarr, jf, ji, jopt_bool, jstr, not_found, null_id, ok, round2, AResult, Out, Req, Route};

const ALL: &[&str] = &["admin", "cashier", "warehouse", "accountant"];
const ADMIN: &[&str] = &["admin"];
const ACC: &[&str] = &["admin", "accountant"];
const WH: &[&str] = &["admin", "warehouse"];
const FRONT: &[&str] = &["admin", "cashier", "accountant"];

fn handle_list_parties(app: &App, req: &Req, table: &str) -> AResult<Out> {
    let q = req.q("q");
    let all = req.q("all") == "1";
    let party_type = table.trim_end_matches('s');
    let mut where_parts: Vec<&str> = vec!["1=1"];
    let mut args: Vec<SqlValue> = vec![SqlValue::Text(party_type.to_string())];
    if !q.is_empty() {
        where_parts.push("(t.name LIKE ? OR COALESCE(t.phone,'') LIKE ?)");
        args.push(SqlValue::Text(format!("%{}%", q)));
        args.push(SqlValue::Text(format!("%{}%", q)));
    }
    if !all {
        where_parts.push("t.active=1");
    }
    let sql = format!(
        "SELECT t.id, t.name, COALESCE(t.phone,''), COALESCE(t.address,''), COALESCE(t.note,''), t.active, t.created_at, COALESCE((SELECT SUM(l.debit-l.credit) FROM party_ledger l WHERE l.party_type=? AND l.party_id=t.id),0) AS balance FROM {} t WHERE {} ORDER BY t.name LIMIT 1000",
        table,
        where_parts.join(" AND ")
    );
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(&sql)?;
    let rows = stmt.query_map(params_from_iter(args.iter()), |r| {
        Ok(json!({
            "id": r.get::<_, i64>(0)?, "name": r.get::<_, String>(1)?, "phone": r.get::<_, String>(2)?,
            "address": r.get::<_, String>(3)?, "note": r.get::<_, String>(4)?,
            "active": r.get::<_, i64>(5)? == 1, "created_at": r.get::<_, i64>(6)?,
            "balance": round2(r.get::<_, f64>(7)?)
        }))
    })?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn handle_list_customers(app: &App, req: &Req) -> AResult<Out> {
    handle_list_parties(app, req, "customers")
}
fn handle_list_suppliers(app: &App, req: &Req) -> AResult<Out> {
    handle_list_parties(app, req, "suppliers")
}

fn save_party(app: &App, req: &Req, table: &str) -> AResult<Out> {
    let v = req.json()?;
    let id = ji(&v, "id");
    let name = jstr(&v, "name").trim().to_string();
    let phone = jstr(&v, "phone");
    let address = jstr(&v, "address");
    let note = jstr(&v, "note");
    if name.is_empty() {
        return Err(bad_req("نام الزامی است"));
    }
    let active = match jopt_bool(&v, "active") {
        Some(false) => 0,
        _ => 1,
    };
    let conn = app.lock_conn();
    if id > 0 {
        conn.execute(
            &format!("UPDATE {} SET name=?, phone=?, address=?, note=?, active=? WHERE id=?", table),
            params![name, phone, address, note, active, id],
        )?;
        return ok(json!({"id": id}));
    }
    conn.execute(
        &format!("INSERT INTO {}(name,phone,address,note,active,created_at) VALUES(?,?,?,?,1,?)", table),
        params![name, phone, address, note, now_unix()],
    )?;
    let new_id = conn.last_insert_rowid();
    created(json!({"id": new_id}))
}

fn handle_save_customer(app: &App, req: &Req) -> AResult<Out> {
    save_party(app, req, "customers")
}
fn handle_save_supplier(app: &App, req: &Req) -> AResult<Out> {
    save_party(app, req, "suppliers")
}

fn handle_party_statement(app: &App, req: &Req, table: &str, kind: &str) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let conn = app.lock_conn();
    let row: Option<(i64, String, String, String, String, i64, i64)> = conn
        .query_row(
            &format!("SELECT id, name, COALESCE(phone,''), COALESCE(address,''), COALESCE(note,''), active, created_at FROM {} WHERE id=?", table),
            params![id],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?, r.get(6)?)),
        )
        .optional()?;
    let Some((pid, name, phone, address, note, active, created_at)) = row else { return Err(not_found("رکورد پیدا نشد")) };
    let mut stmt = conn.prepare("SELECT id, date, COALESCE(ref_type,''), COALESCE(ref_id,0), debit, credit, COALESCE(description,'') FROM party_ledger WHERE party_type=? AND party_id=? ORDER BY date ASC, id ASC")?;
    let rows = stmt.query_map(params![kind, id], |r| {
        Ok((r.get::<_, i64>(0)?, r.get::<_, String>(1)?, r.get::<_, String>(2)?, r.get::<_, i64>(3)?, r.get::<_, f64>(4)?, r.get::<_, f64>(5)?, r.get::<_, String>(6)?))
    })?;
    let mut ledger = Vec::new();
    let mut bal = 0.0;
    for row in rows {
        let (lid, date, ref_type, ref_id, debit, credit, desc) = row?;
        if kind == "customer" {
            bal += debit - credit;
        } else {
            bal += credit - debit;
        }
        ledger.push(json!({
            "id": lid, "date": date, "ref_type": ref_type, "ref_id": ref_id,
            "debit": debit, "credit": credit, "description": desc, "balance": round2(bal)
        }));
    }
    let mut cheques: Vec<Value> = Vec::new();
    if let Ok(mut cs) = conn.prepare("SELECT id, number, COALESCE(bank,''), due_date, amount, direction, status, COALESCE(note,'') FROM cheques WHERE party_type=? AND party_id=? ORDER BY due_date DESC, id DESC") {
        if let Ok(crows) = cs.query_map(params![kind, id], |r| {
            Ok(json!({
                "id": r.get::<_, i64>(0)?, "number": r.get::<_, String>(1)?, "bank": r.get::<_, String>(2)?,
                "due_date": r.get::<_, String>(3)?, "amount": r.get::<_, f64>(4)?, "direction": r.get::<_, String>(5)?,
                "status": r.get::<_, String>(6)?, "note": r.get::<_, String>(7)?
            }))
        }) {
            for row in crows.flatten() {
                cheques.push(row);
            }
        }
    }
    let mut payments: Vec<Value> = Vec::new();
    if let Ok(mut ps) = conn.prepare("SELECT id, date, kind, amount, method, COALESCE(description,'') FROM payments WHERE party_type=? AND party_id=? ORDER BY date DESC, id DESC LIMIT 200") {
        if let Ok(prows) = ps.query_map(params![kind, id], |r| {
            Ok(json!({
                "id": r.get::<_, i64>(0)?, "date": r.get::<_, String>(1)?, "kind": r.get::<_, String>(2)?,
                "amount": r.get::<_, f64>(3)?, "method": r.get::<_, String>(4)?, "description": r.get::<_, String>(5)?
            }))
        }) {
            for row in prows.flatten() {
                payments.push(row);
            }
        }
    }
    let mut installments: Vec<Value> = Vec::new();
    if kind == "customer" {
        if let Ok(mut is) = conn.prepare("SELECT x.id, x.customer_id, COALESCE(x.sale_id,0), COALESCE(s.number,''), COALESCE(c.name,''), x.due_date, x.amount, x.paid_amount, x.status, COALESCE(x.note,'') FROM installments x LEFT JOIN sales s ON s.id=x.sale_id LEFT JOIN customers c ON c.id=x.customer_id WHERE x.customer_id=? ORDER BY x.due_date ASC, x.id ASC") {
            if let Ok(irows) = is.query_map(params![id], |r| {
                Ok(json!({
                    "id": r.get::<_, i64>(0)?, "customer_id": r.get::<_, i64>(1)?, "sale_id": r.get::<_, i64>(2)?,
                    "sale_number": r.get::<_, String>(3)?, "customer_name": r.get::<_, String>(4)?,
                    "due_date": r.get::<_, String>(5)?, "amount": r.get::<_, f64>(6)?,
                    "paid_amount": r.get::<_, f64>(7)?, "status": r.get::<_, String>(8)?, "note": r.get::<_, String>(9)?
                }))
            }) {
                for row in irows.flatten() {
                    installments.push(row);
                }
            }
        }
    }
    let party = json!({
        "id": pid, "name": name, "phone": phone, "address": address, "note": note,
        "active": active == 1, "created_at": created_at, "balance": round2(bal)
    });
    ok(json!({"party": party, "ledger": ledger, "cheques": cheques, "payments": payments, "installments": installments}))
}

fn handle_statement_customer(app: &App, req: &Req) -> AResult<Out> {
    handle_party_statement(app, req, "customers", "customer")
}
fn handle_statement_supplier(app: &App, req: &Req) -> AResult<Out> {
    handle_party_statement(app, req, "suppliers", "supplier")
}

fn delete_party(app: &App, req: &Req, table: &str, kind: &str) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let conn = app.lock_conn();
    let used: i64 = conn.query_row("SELECT COUNT(*) FROM party_ledger WHERE party_type=? AND party_id=?", params![kind, id], |r| r.get(0)).unwrap_or(0);
    let cheques: i64 = conn.query_row("SELECT COUNT(*) FROM cheques WHERE party_type=? AND party_id=?", params![kind, id], |r| r.get(0)).unwrap_or(0);
    if used > 0 || cheques > 0 {
        return Err(bad_req("این رکورد گردش مالی دارد و حذف نمی‌شود؛ آن را غیرفعال کنید"));
    }
    conn.execute(&format!("DELETE FROM {} WHERE id=?", table), params![id])?;
    ok(json!({"ok": true}))
}
fn handle_delete_customer(app: &App, req: &Req) -> AResult<Out> {
    delete_party(app, req, "customers", "customer")
}
fn handle_delete_supplier(app: &App, req: &Req) -> AResult<Out> {
    delete_party(app, req, "suppliers", "supplier")
}

pub struct PaymentInput {
    pub date: String,
    pub kind: String,
    pub party_type: String,
    pub party_id: i64,
    pub amount: f64,
    pub method: String,
    pub description: String,
    pub sale_id: i64,
    pub cheque_no: String,
    pub cheque_bank: String,
    pub cheque_due: String,
    pub installment_id: i64,
}

impl PaymentInput {
    fn from_json(v: &Value) -> PaymentInput {
        PaymentInput {
            date: jstr(v, "date"),
            kind: jstr(v, "kind"),
            party_type: jstr(v, "party_type"),
            party_id: ji(v, "party_id"),
            amount: jf(v, "amount"),
            method: jstr(v, "method"),
            description: jstr(v, "description"),
            sale_id: ji(v, "sale_id"),
            cheque_no: jstr(v, "cheque_number"),
            cheque_bank: jstr(v, "cheque_bank"),
            cheque_due: jstr(v, "cheque_due_date"),
            installment_id: ji(v, "installment_id"),
        }
    }
}

pub fn create_payment(app: &App, tx: &Connection, input: &PaymentInput, user_id: i64, shift_id: i64) -> AResult<(i64, i64)> {
    if input.kind != "receipt" && input.kind != "payment" {
        return Err(bad_req("نوع پرداخت نامعتبر است"));
    }
    let mut party_type = input.party_type.clone();
    if party_type.is_empty() {
        party_type = if input.kind == "receipt" { "customer".into() } else { "supplier".into() };
    }
    if (input.kind == "receipt" && party_type != "customer") || (input.kind == "payment" && party_type != "supplier") {
        return Err(bad_req("نوع طرف حساب با نوع پرداخت هم‌خوانی ندارد"));
    }
    if input.amount <= 0.0 {
        return Err(bad_req("مبلغ باید بزرگ‌تر از صفر باشد"));
    }
    let date_in = if input.date.is_empty() { today_jalali() } else { input.date.clone() };
    let date = normalize_jalali(&date_in).map_err(|_| bad_req("تاریخ پرداخت نامعتبر است"))?;
    let table = if party_type == "supplier" { "suppliers" } else { "customers" };
    if input.party_id <= 0 {
        return Err(bad_req("طرف حساب را انتخاب کنید"));
    }
    let party_name: Option<String> = tx
        .query_row(&format!("SELECT name FROM {} WHERE id=?", table), params![input.party_id], |r| r.get(0))
        .optional()?;
    let Some(party_name) = party_name else { return Err(bad_req("طرف حساب پیدا نشد")) };
    let method = if input.method.is_empty() { "cash".to_string() } else { input.method.clone() };
    if !contains_str(&["cash", "card", "cheque"], &method) {
        return Err(bad_req("روش پرداخت نامعتبر است"));
    }
    let amount = round2(input.amount);
    let mut desc = input.description.trim().to_string();
    if desc.is_empty() {
        desc = if input.kind == "receipt" { format!("دریافت از {}", party_name) } else { format!("پرداخت به {}", party_name) };
    }
    let _num = app.next_counter(tx, "payment")?;
    let shift_arg = if shift_id > 0 { Some(shift_id) } else { None };
    tx.execute(
        "INSERT INTO payments(date,kind,party_type,party_id,amount,method,sale_id,description,user_id,shift_id,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)",
        params![date, input.kind, party_type, input.party_id, amount, method, null_id(input.sale_id), desc, null_id(user_id), shift_arg, now_unix()],
    )?;
    let pay_id = tx.last_insert_rowid();

    let cash_acc = app.map_account(tx, "cash")?;
    let bank_acc = app.map_account(tx, "bank")?;
    let ar_acc = app.map_account(tx, "ar")?;
    let ap_acc = app.map_account(tx, "ap")?;
    let chq_recv = app.map_account(tx, "cheque_receivable")?;
    let chq_pay = app.map_account(tx, "cheque_payable")?;

    let mut cheque_id = 0i64;
    let lines: Vec<JLine>;
    if input.kind == "receipt" {
        if method == "cheque" {
            if input.cheque_no.trim().is_empty() {
                return Err(bad_req("شماره چک را وارد کنید"));
            }
            let due_in = if input.cheque_due.is_empty() { date.clone() } else { input.cheque_due.clone() };
            let due = normalize_jalali(&due_in).map_err(|_| bad_req("تاریخ سررسید چک نامعتبر است"))?;
            tx.execute(
                "INSERT INTO cheques(number, bank, due_date, amount, party_type, party_id, direction, status, note, payment_id, created_at) VALUES(?,?,?,?,?,?,'received','pending',?,?,?)",
                params![input.cheque_no.trim(), input.cheque_bank.trim(), due, amount, party_type, input.party_id, desc, pay_id, now_unix()],
            )?;
            cheque_id = tx.last_insert_rowid();
            tx.execute("UPDATE payments SET cheque_id=? WHERE id=?", params![cheque_id, pay_id])?;
            lines = vec![
                JLine::new(chq_recv, amount, 0.0, format!("چک دریافتنی {}", desc)),
                JLine::new(ar_acc, 0.0, amount, desc.clone()),
            ];
        } else {
            let acc = if method == "card" { bank_acc } else { cash_acc };
            lines = vec![JLine::new(acc, amount, 0.0, desc.clone()), JLine::new(ar_acc, 0.0, amount, desc.clone())];
        }
        add_party_ledger(tx, "customer", input.party_id, &date, "payment", pay_id, 0.0, amount, &desc)?;
    } else {
        if method == "cheque" {
            if input.cheque_no.trim().is_empty() {
                return Err(bad_req("شماره چک را وارد کنید"));
            }
            let due_in = if input.cheque_due.is_empty() { date.clone() } else { input.cheque_due.clone() };
            let due = normalize_jalali(&due_in).map_err(|_| bad_req("تاریخ سررسید چک نامعتبر است"))?;
            tx.execute(
                "INSERT INTO cheques(number, bank, due_date, amount, party_type, party_id, direction, status, note, payment_id, created_at) VALUES(?,?,?,?,?,?,'issued','pending',?,?,?)",
                params![input.cheque_no.trim(), input.cheque_bank.trim(), due, amount, party_type, input.party_id, desc, pay_id, now_unix()],
            )?;
            cheque_id = tx.last_insert_rowid();
            tx.execute("UPDATE payments SET cheque_id=? WHERE id=?", params![cheque_id, pay_id])?;
            lines = vec![
                JLine::new(ap_acc, amount, 0.0, desc.clone()),
                JLine::new(chq_pay, 0.0, amount, format!("چک پرداختنی {}", desc)),
            ];
        } else {
            let acc = if method == "card" { bank_acc } else { cash_acc };
            lines = vec![JLine::new(ap_acc, amount, 0.0, desc.clone()), JLine::new(acc, 0.0, amount, desc.clone())];
        }
        add_party_ledger(tx, "supplier", input.party_id, &date, "payment", pay_id, amount, 0.0, &desc)?;
    }
    post_journal(app, tx, &date, &desc, "payment", pay_id, "payment", user_id, &lines)?;
    Ok((pay_id, cheque_id))
}

fn handle_create_payment(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let input = PaymentInput::from_json(&v);
    let user = req.user();
    let shift_id: Option<i64> = app
        .lock_conn()
        .query_row("SELECT id FROM shifts WHERE user_id=? AND status='open' ORDER BY id DESC LIMIT 1", params![user.id], |r| r.get(0))
        .optional()?;
    let mut ids = (0i64, 0i64);
    app.with_tx(|tx| {
        ids = create_payment(app, tx, &input, user.id, shift_id.unwrap_or(0))?;
        Ok(())
    })?;
    app.audit(user.id, "create_payment", "payment", ids.0, &input.kind);
    created(json!({"id": ids.0, "cheque_id": ids.1}))
}

fn handle_list_payments(app: &App, req: &Req) -> AResult<Out> {
    let kind = req.q("kind");
    let party_type = req.q("party_type");
    let party_id = req.q_int("party_id", 0);
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(
        "SELECT p.id, p.date, p.kind, p.party_type, p.party_id, CASE WHEN p.party_type='customer' THEN COALESCE(c.name,'') ELSE COALESCE(s.name,'') END, p.amount, p.method, COALESCE(p.description,''), COALESCE(p.cheque_id,0), COALESCE(u.full_name,'') FROM payments p LEFT JOIN customers c ON c.id=p.party_id AND p.party_type='customer' LEFT JOIN suppliers s ON s.id=p.party_id AND p.party_type='supplier' LEFT JOIN users u ON u.id=p.user_id WHERE (?='' OR p.kind=?) AND (?='' OR p.party_type=?) AND (?=0 OR p.party_id=?) ORDER BY p.date DESC, p.id DESC LIMIT 500",
    )?;
    let rows = stmt.query_map(params![kind, kind, party_type, party_type, party_id, party_id], |r| {
        Ok(json!({
            "id": r.get::<_, i64>(0)?, "date": r.get::<_, String>(1)?, "kind": r.get::<_, String>(2)?,
            "party_type": r.get::<_, String>(3)?, "party_id": r.get::<_, i64>(4)?, "party_name": r.get::<_, String>(5)?,
            "amount": r.get::<_, f64>(6)?, "method": r.get::<_, String>(7)?, "description": r.get::<_, String>(8)?,
            "cheque_id": r.get::<_, i64>(9)?, "user_name": r.get::<_, String>(10)?
        }))
    })?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn handle_list_cheques(app: &App, req: &Req) -> AResult<Out> {
    let status = req.q("status");
    let direction = req.q("direction");
    let party_id = req.q_int("party_id", 0);
    let from = req.q("from");
    let to = req.q("to");
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(
        "SELECT ch.id, ch.number, COALESCE(ch.bank,''), ch.due_date, ch.amount, ch.party_type, COALESCE(ch.party_id,0), CASE WHEN ch.party_type='customer' THEN COALESCE(c.name,'') ELSE COALESCE(s.name,'') END, ch.direction, ch.status, COALESCE(ch.note,''), COALESCE(ch.payment_id,0) FROM cheques ch LEFT JOIN customers c ON c.id=ch.party_id AND ch.party_type='customer' LEFT JOIN suppliers s ON s.id=ch.party_id AND ch.party_type='supplier' WHERE (?='' OR ch.status=?) AND (?='' OR ch.direction=?) AND (?=0 OR ch.party_id=?) AND (?='' OR ch.due_date>=?) AND (?='' OR ch.due_date<=?) ORDER BY ch.due_date ASC, ch.id DESC LIMIT 500",
    )?;
    let rows = stmt.query_map(params![status, status, direction, direction, party_id, party_id, from, from, to, to], |r| {
        Ok(json!({
            "id": r.get::<_, i64>(0)?, "number": r.get::<_, String>(1)?, "bank": r.get::<_, String>(2)?,
            "due_date": r.get::<_, String>(3)?, "amount": r.get::<_, f64>(4)?, "party_type": r.get::<_, String>(5)?,
            "party_id": r.get::<_, i64>(6)?, "party_name": r.get::<_, String>(7)?, "direction": r.get::<_, String>(8)?,
            "status": r.get::<_, String>(9)?, "note": r.get::<_, String>(10)?, "payment_id": r.get::<_, i64>(11)?
        }))
    })?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn handle_settle_cheque(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let action = req.param("action");
    if action != "cash" && action != "bounce" {
        return Err(bad_req("عملیات نامعتبر است"));
    }
    let user = req.user().clone();
    app.with_tx(|tx| {
        let row: Option<(String, String, String, f64, String, i64, String, String)> = tx
            .query_row(
                "SELECT number, COALESCE(bank,''), due_date, amount, party_type, COALESCE(party_id,0), direction, status FROM cheques WHERE id=?",
                params![id],
                |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?, r.get(6)?, r.get(7)?)),
            )
            .optional()?;
        let Some((number, bank, _due, amount, party_type, party_id, direction, status)) = row else {
            return Err(not_found("چک پیدا نشد"));
        };
        if status != "pending" {
            return Err(bad_req("این چک قبلاً تعیین وضعیت شده است"));
        }
        let today = today_jalali();
        let _cash_acc = app.map_account(tx, "cash")?;
        let bank_acc = app.map_account(tx, "bank")?;
        let ar_acc = app.map_account(tx, "ar")?;
        let ap_acc = app.map_account(tx, "ap")?;
        let chq_recv = app.map_account(tx, "cheque_receivable")?;
        let chq_pay = app.map_account(tx, "cheque_payable")?;
        if direction == "received" {
            if action == "cash" {
                post_journal(
                    app, tx, &today, &format!("وصول چک شماره {} ({})", number, bank), "cheque", id, "cheque", user.id,
                    &[JLine::new(bank_acc, amount, 0.0, format!("وصول چک {}", number)), JLine::new(chq_recv, 0.0, amount, format!("وصول چک {}", number))],
                )?;
            } else {
                post_journal(
                    app, tx, &today, &format!("برگشت چک شماره {} ({})", number, bank), "cheque", id, "cheque", user.id,
                    &[JLine::new(ar_acc, amount, 0.0, format!("برگشت چک {}", number)), JLine::new(chq_recv, 0.0, amount, format!("برگشت چک {}", number))],
                )?;
                add_party_ledger(tx, &party_type, party_id, &today, "cheque_bounce", id, amount, 0.0, &format!("برگشت چک شماره {}", number))?;
            }
        } else if action == "cash" {
            post_journal(
                app, tx, &today, &format!("پرداخت چک شماره {} ({})", number, bank), "cheque", id, "cheque", user.id,
                &[JLine::new(chq_pay, amount, 0.0, format!("پرداخت چک {}", number)), JLine::new(bank_acc, 0.0, amount, format!("پرداخت چک {}", number))],
            )?;
        } else {
            post_journal(
                app, tx, &today, &format!("برگشت چک پرداختنی شماره {}", number), "cheque", id, "cheque", user.id,
                &[JLine::new(chq_pay, amount, 0.0, format!("چک برگشتی {}", number)), JLine::new(ap_acc, 0.0, amount, format!("چک برگشتی {}", number))],
            )?;
            add_party_ledger(tx, &party_type, party_id, &today, "cheque_bounce", id, 0.0, amount, &format!("برگشت چک شماره {}", number))?;
        }
        let new_status = if action == "bounce" { "bounced" } else { "cashed" };
        tx.execute("UPDATE cheques SET status=?, settled_at=? WHERE id=?", params![new_status, now_unix(), id])?;
        Ok(())
    })?;
    app.audit(user.id, &format!("cheque_{}", action), "cheque", id, "");
    ok(json!({"ok": true}))
}

fn handle_list_installments(app: &App, req: &Req) -> AResult<Out> {
    let customer_id = req.q_int("customer_id", 0);
    let status = req.q("status");
    let due_before = req.q("due_before");
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(
        "SELECT x.id, x.customer_id, COALESCE(x.sale_id,0), COALESCE(s.number,''), COALESCE(c.name,''), x.due_date, x.amount, x.paid_amount, x.status, COALESCE(x.note,'') FROM installments x LEFT JOIN sales s ON s.id=x.sale_id LEFT JOIN customers c ON c.id=x.customer_id WHERE (?=0 OR x.customer_id=?) AND (?='' OR x.status=?) AND (?='' OR x.due_date<=?) ORDER BY x.due_date ASC, x.id ASC LIMIT 1000",
    )?;
    let rows = stmt.query_map(params![customer_id, customer_id, status, status, due_before, due_before], |r| {
        Ok(json!({
            "id": r.get::<_, i64>(0)?, "customer_id": r.get::<_, i64>(1)?, "sale_id": r.get::<_, i64>(2)?,
            "sale_number": r.get::<_, String>(3)?, "customer_name": r.get::<_, String>(4)?,
            "due_date": r.get::<_, String>(5)?, "amount": r.get::<_, f64>(6)?, "paid_amount": r.get::<_, f64>(7)?,
            "status": r.get::<_, String>(8)?, "note": r.get::<_, String>(9)?
        }))
    })?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn handle_pay_installment(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let v = req.json()?;
    let mut input = PaymentInput::from_json(&v);
    let user = req.user();
    let shift_id: Option<i64> = app
        .lock_conn()
        .query_row("SELECT id FROM shifts WHERE user_id=? AND status='open' ORDER BY id DESC LIMIT 1", params![user.id], |r| r.get(0))
        .optional()?;
    app.with_tx(|tx| {
        let row: Option<(i64, i64, f64, f64, String, String)> = tx
            .query_row("SELECT customer_id, COALESCE(sale_id,0), amount, paid_amount, due_date, status FROM installments WHERE id=?", params![id], |r| {
                Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?))
            })
            .optional()?;
        let Some((customer_id, sale_id, amount, paid, due_date, status)) = row else { return Err(not_found("قسط پیدا نشد")) };
        if status == "paid" {
            return Err(bad_req("این قسط قبلاً تسویه شده است"));
        }
        let remaining = round2(amount - paid);
        let pay = round2(input.amount);
        if pay <= 0.0 || pay > remaining + 0.01 {
            return Err(bad_req("مبلغ پرداخت باید بین صفر و مانده قسط باشد"));
        }
        input.kind = "receipt".into();
        input.party_type = "customer".into();
        input.party_id = customer_id;
        input.amount = pay;
        input.sale_id = sale_id;
        if input.description.is_empty() {
            input.description = format!("پرداخت قسط سررسید {}", due_date);
        }
        create_payment(app, tx, &input, user.id, shift_id.unwrap_or(0))?;
        let mut new_paid = round2(paid + pay);
        let mut new_status = "partial";
        if new_paid >= amount - 0.01 {
            new_status = "paid";
            new_paid = amount;
        }
        tx.execute("UPDATE installments SET paid_amount=?, status=? WHERE id=?", params![new_paid, new_status, id])?;
        Ok(())
    })?;
    ok(json!({"ok": true}))
}

pub fn routes() -> Vec<Route> {
    vec![
        Route::get("/api/customers", handle_list_customers, ALL),
        Route::get("/api/customers/{id}/statement", handle_statement_customer, FRONT),
        Route::post("/api/customers", handle_save_customer, FRONT),
        Route::put("/api/customers/{id}", handle_save_customer, FRONT),
        Route::delete("/api/customers/{id}", handle_delete_customer, ACC),
        Route::get("/api/suppliers", handle_list_suppliers, ALL),
        Route::get("/api/suppliers/{id}/statement", handle_statement_supplier, WH),
        Route::post("/api/suppliers", handle_save_supplier, WH),
        Route::put("/api/suppliers/{id}", handle_save_supplier, WH),
        Route::delete("/api/suppliers/{id}", handle_delete_supplier, ADMIN),
        Route::get("/api/payments", handle_list_payments, FRONT),
        Route::post("/api/payments", handle_create_payment, FRONT),
        Route::get("/api/cheques", handle_list_cheques, FRONT),
        Route::post("/api/cheques/{id}/{action}", handle_settle_cheque, FRONT),
        Route::get("/api/installments", handle_list_installments, FRONT),
        Route::post("/api/installments/{id}/pay", handle_pay_installment, FRONT),
    ]
}

