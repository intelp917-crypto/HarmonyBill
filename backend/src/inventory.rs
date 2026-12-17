use rusqlite::types::Value as SqlValue;
use rusqlite::{params, params_from_iter, Connection, OptionalExtension};
use serde_json::{json, Value};

use crate::app::{now_unix, App};
use crate::jalali::{normalize_jalali, today_jalali};
use crate::ledger::{post_journal, JLine};
use crate::products::{scan_product, PRODUCT_SELECT};
use crate::util::{bad_req, created, errf, jf, ji, jstr, not_found, null_id, null_str, ok, round2, AResult, Out, Req, Route};

const ALL: &[&str] = &["admin", "cashier", "warehouse", "accountant"];
const ADMIN: &[&str] = &["admin"];
const WH: &[&str] = &["admin", "warehouse"];
const INV: &[&str] = &["admin", "warehouse", "accountant"];

pub fn add_stock_move(
    tx: &Connection,
    product_id: i64,
    warehouse_id: i64,
    qty: f64,
    cost: f64,
    date: &str,
    ref_type: &str,
    ref_id: i64,
    note: &str,
) -> AResult<()> {
    tx.execute(
        "INSERT INTO stock_moves(product_id, warehouse_id, qty, cost, date, ref_type, ref_id, note, created_at) VALUES(?,?,?,?,?,?,?,?,?)",
        params![product_id, warehouse_id, qty, cost, date, null_str(ref_type), null_id(ref_id), note, now_unix()],
    )?;
    Ok(())
}

pub fn stock_at(tx: &Connection, product_id: i64, warehouse_id: i64) -> f64 {
    let s: f64 = if warehouse_id > 0 {
        tx.query_row(
            "SELECT COALESCE(SUM(qty),0) FROM stock_moves WHERE product_id=? AND warehouse_id=?",
            params![product_id, warehouse_id],
            |r| r.get(0),
        )
        .unwrap_or(0.0)
    } else {
        tx.query_row("SELECT COALESCE(SUM(qty),0) FROM stock_moves WHERE product_id=?", params![product_id], |r| r.get(0))
            .unwrap_or(0.0)
    };
    round2(s)
}

pub fn pad_number(n: i64, width: usize) -> String {
    let s = n.to_string();
    if s.len() >= width {
        s
    } else {
        format!("{}{}", "0".repeat(width - s.len()), s)
    }
}

fn handle_list_warehouses(app: &App, _req: &Req) -> AResult<Out> {
    let conn = app.lock_conn();
    let mut stmt = conn.prepare("SELECT id, name, is_default FROM warehouses ORDER BY id")?;
    let rows = stmt.query_map([], |r| Ok(json!({"id": r.get::<_, i64>(0)?, "name": r.get::<_, String>(1)?, "is_default": r.get::<_, i64>(2)? == 1})))?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn handle_create_warehouse(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let name = jstr(&v, "name").trim().to_string();
    if name.is_empty() {
        return Err(bad_req("نام انبار الزامی است"));
    }
    let conn = app.lock_conn();
    conn.execute("INSERT INTO warehouses(name, is_default) VALUES(?,0)", params![name])?;
    let id = conn.last_insert_rowid();
    created(json!({"id": id}))
}

fn handle_update_warehouse(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let v = req.json()?;
    let name = jstr(&v, "name").trim().to_string();
    if name.is_empty() {
        return Err(bad_req("نام انبار الزامی است"));
    }
    app.lock_conn().execute("UPDATE warehouses SET name=? WHERE id=?", params![name, id])?;
    ok(json!({"ok": true}))
}

fn handle_delete_warehouse(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let conn = app.lock_conn();
    let is_default: Option<i64> = conn.query_row("SELECT is_default FROM warehouses WHERE id=?", params![id], |r| r.get(0)).optional()?;
    let Some(is_default) = is_default else { return Err(not_found("انبار پیدا نشد")) };
    if is_default == 1 {
        return Err(bad_req("انبار پیش‌فرض قابل حذف نیست"));
    }
    let moves: i64 = conn.query_row("SELECT COUNT(*) FROM stock_moves WHERE warehouse_id=?", params![id], |r| r.get(0)).unwrap_or(0);
    let transfers: i64 = conn
        .query_row("SELECT COUNT(*) FROM transfers WHERE from_warehouse_id=? OR to_warehouse_id=?", params![id, id], |r| r.get(0))
        .unwrap_or(0);
    if moves > 0 || transfers > 0 {
        return Err(bad_req("این انبار گردش دارد و حذف نمی‌شود"));
    }
    conn.execute("DELETE FROM warehouses WHERE id=?", params![id])?;
    ok(json!({"ok": true}))
}

fn handle_inventory_list(app: &App, req: &Req) -> AResult<Out> {
    let wh_id = req.q_int("warehouse_id", 0);
    let q = req.q("q");
    let mut where_parts: Vec<&str> = vec!["p.active=1", "p.kind='goods'"];
    let mut args: Vec<SqlValue> = vec![SqlValue::Integer(wh_id), SqlValue::Integer(wh_id)];
    let like = format!("%{}%", q);
    if !q.is_empty() {
        where_parts.push("(p.name LIKE ? OR COALESCE(p.barcode,'') LIKE ?)");
        args.push(SqlValue::Text(like.clone()));
        args.push(SqlValue::Text(like));
    }
    let sql = format!(
        "SELECT p.id, p.name, COALESCE(p.barcode,''), COALESCE(c.name,''), p.unit, p.cost, p.min_stock, p.price_retail, COALESCE(SUM(CASE WHEN (?=0 OR m.warehouse_id=?) THEN m.qty ELSE 0 END),0) AS stock FROM products p LEFT JOIN categories c ON c.id=p.category_id LEFT JOIN stock_moves m ON m.product_id=p.id WHERE {} GROUP BY p.id ORDER BY p.name",
        where_parts.join(" AND ")
    );
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(&sql)?;
    let rows = stmt.query_map(params_from_iter(args.iter()), |r| {
        Ok((
            r.get::<_, i64>(0)?,
            r.get::<_, String>(1)?,
            r.get::<_, String>(2)?,
            r.get::<_, String>(3)?,
            r.get::<_, String>(4)?,
            r.get::<_, f64>(5)?,
            r.get::<_, f64>(6)?,
            r.get::<_, f64>(7)?,
            r.get::<_, f64>(8)?,
        ))
    })?;
    let mut out: Vec<Value> = Vec::new();
    let mut total_value = 0.0;
    for row in rows {
        let (product_id, name, barcode, category, unit, cost, min_stock, price, stock) = row?;
        let stock = round2(stock);
        let value = round2(stock * cost);
        let low = min_stock > 0.0 && stock <= min_stock;
        total_value += value;
        out.push(json!({
            "product_id": product_id, "name": name, "barcode": barcode, "category_name": category,
            "unit": unit, "cost": cost, "min_stock": min_stock, "price_retail": price,
            "stock": stock, "value": value, "low": low
        }));
    }
    ok(json!({"items": out, "total_value": round2(total_value)}))
}

fn handle_stock_card(app: &App, req: &Req) -> AResult<Out> {
    let pid = req.q_int("product_id", 0);
    let wh_id = req.q_int("warehouse_id", 0);
    if pid == 0 {
        return Err(bad_req("کالا را انتخاب کنید"));
    }
    let conn = app.lock_conn();
    let p = conn
        .query_row(&format!("{} WHERE p.id=?", PRODUCT_SELECT), params![pid], scan_product)
        .optional()?
        .ok_or_else(|| not_found("کالا پیدا نشد"))?;
    let mut stmt = conn.prepare(
        "SELECT m.id, m.date, m.qty, m.cost, COALESCE(m.ref_type,''), COALESCE(m.ref_id,0), COALESCE(m.note,''), COALESCE(w.name,'') FROM stock_moves m LEFT JOIN warehouses w ON w.id=m.warehouse_id WHERE m.product_id=? AND (?=0 OR m.warehouse_id=?) ORDER BY m.date ASC, m.id ASC",
    )?;
    let rows = stmt.query_map(params![pid, wh_id, wh_id], |r| {
        Ok((
            r.get::<_, i64>(0)?,
            r.get::<_, String>(1)?,
            r.get::<_, f64>(2)?,
            r.get::<_, f64>(3)?,
            r.get::<_, String>(4)?,
            r.get::<_, i64>(5)?,
            r.get::<_, String>(6)?,
            r.get::<_, String>(7)?,
        ))
    })?;
    let mut moves = Vec::new();
    let mut bal = 0.0;
    for row in rows {
        let (id, date, qty, cost, ref_type, ref_id, note, warehouse) = row?;
        bal = round2(bal + qty);
        moves.push(json!({
            "id": id, "date": date, "qty": qty, "cost": round2(cost), "ref_type": ref_type,
            "ref_id": ref_id, "note": note, "warehouse": warehouse, "balance": bal
        }));
    }
    ok(json!({"product": p, "moves": moves, "balance": bal}))
}

fn handle_inventory_adjust(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let product_id = ji(&v, "product_id");
    let warehouse_id = ji(&v, "warehouse_id");
    let qty = jf(&v, "qty");
    let date_in = jstr(&v, "date");
    if product_id <= 0 || warehouse_id <= 0 {
        return Err(bad_req("کالا و انبار را انتخاب کنید"));
    }
    if qty < 0.0 {
        return Err(bad_req("موجودی شمارش‌شده نمی‌تواند منفی باشد"));
    }
    let date = if date_in.is_empty() { today_jalali() } else { date_in };
    let date = normalize_jalali(&date).map_err(|_| bad_req("تاریخ نامعتبر است"))?;
    let user = req.user().clone();
    let note_in = jstr(&v, "note");
    app.with_tx(|tx| {
        let p = tx
            .query_row(&format!("{} WHERE p.id=?", PRODUCT_SELECT), params![product_id], scan_product)
            .optional()?
            .ok_or_else(|| not_found("کالا پیدا نشد"))?;
        let kind = p.get("kind").and_then(|x| x.as_str()).unwrap_or("");
        if kind != "goods" {
            return Err(bad_req("اصلاح موجودی فقط برای کالای فیزیکی است"));
        }
        let name = p.get("name").and_then(|x| x.as_str()).unwrap_or("").to_string();
        let cost = p.get("cost").and_then(|x| x.as_f64()).unwrap_or(0.0);
        let cur = stock_at(tx, product_id, warehouse_id);
        let diff = round2(qty - cur);
        if diff == 0.0 {
            return Err(bad_req("موجودی واردشده با موجودی فعلی برابر است"));
        }
        let note = if note_in.trim().is_empty() { "اصلاح موجودی".to_string() } else { note_in.trim().to_string() };
        add_stock_move(tx, product_id, warehouse_id, diff, cost, &date, "adjust", 0, &note)?;
        let val = round2(diff.abs() * cost);
        if val > 0.0 {
            let inv_acc = app.map_account(tx, "inventory")?;
            if diff > 0.0 {
                let inc_acc = app.map_account(tx, "other_income")?;
                post_journal(
                    app,
                    tx,
                    &date,
                    &format!("مازاد شمارش موجودی: {} — {}", name, note),
                    "adjust",
                    product_id,
                    "inventory",
                    user.id,
                    &[
                        JLine::new(inv_acc, val, 0.0, name.clone()),
                        JLine::new(inc_acc, 0.0, val, note.clone()),
                    ],
                )?;
            } else {
                let exp_acc = app.map_account(tx, "adjust_expense")?;
                post_journal(
                    app,
                    tx,
                    &date,
                    &format!("کسری شمارش موجودی: {} — {}", name, note),
                    "adjust",
                    product_id,
                    "inventory",
                    user.id,
                    &[
                        JLine::new(exp_acc, val, 0.0, note.clone()),
                        JLine::new(inv_acc, 0.0, val, name.clone()),
                    ],
                )?;
            }
        }
        Ok(())
    })?;
    let stock = stock_at(&app.lock_conn(), product_id, warehouse_id);
    ok(json!({"ok": true, "stock": stock}))
}

fn handle_list_transfers(app: &App, _req: &Req) -> AResult<Out> {
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(
        "SELECT t.id, t.number, t.date, t.from_warehouse_id, fw.name, t.to_warehouse_id, tw.name, COALESCE(t.note,'') FROM transfers t JOIN warehouses fw ON fw.id=t.from_warehouse_id JOIN warehouses tw ON tw.id=t.to_warehouse_id ORDER BY t.date DESC, t.id DESC LIMIT 200",
    )?;
    let rows = stmt.query_map([], |r| {
        Ok((
            r.get::<_, i64>(0)?,
            r.get::<_, String>(1)?,
            r.get::<_, String>(2)?,
            r.get::<_, i64>(3)?,
            r.get::<_, String>(4)?,
            r.get::<_, i64>(5)?,
            r.get::<_, String>(6)?,
            r.get::<_, String>(7)?,
        ))
    })?;
    let mut out: Vec<Value> = Vec::new();
    let mut idx: std::collections::HashMap<i64, usize> = std::collections::HashMap::new();
    for row in rows {
        let (id, number, date, from_id, from_name, to_id, to_name, note) = row?;
        idx.insert(id, out.len());
        out.push(json!({
            "id": id, "number": number, "date": date, "from_warehouse_id": from_id, "from_name": from_name,
            "to_warehouse_id": to_id, "to_name": to_name, "note": note, "items": []
        }));
    }
    drop(stmt);
    if let Ok(mut is) = conn.prepare("SELECT ti.transfer_id, ti.product_id, p.name, p.unit, ti.qty FROM transfer_items ti JOIN products p ON p.id=ti.product_id ORDER BY ti.id") {
        if let Ok(irows) = is.query_map([], |r| {
            Ok((
                r.get::<_, i64>(0)?,
                json!({"product_id": r.get::<_, i64>(1)?, "name": r.get::<_, String>(2)?, "unit": r.get::<_, String>(3)?, "qty": r.get::<_, f64>(4)?}),
            ))
        }) {
            for row in irows.flatten() {
                if let Some(i) = idx.get(&row.0) {
                    if let Some(arr) = out[*i].get_mut("items").and_then(|x| x.as_array_mut()) {
                        arr.push(row.1);
                    }
                }
            }
        }
    }
    ok(Value::Array(out))
}

fn handle_create_transfer(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let from_id = ji(&v, "from_warehouse_id");
    let to_id = ji(&v, "to_warehouse_id");
    let items_raw = crate::util::jarr(&v, "items");
    if from_id <= 0 || to_id <= 0 || from_id == to_id {
        return Err(bad_req("انبار مبدأ و مقصد باید متفاوت و انتخاب‌شده باشند"));
    }
    if items_raw.is_empty() {
        return Err(bad_req("حداقل یک کالا اضافه کنید"));
    }
    let date_in = jstr(&v, "date");
    let date = if date_in.is_empty() { today_jalali() } else { date_in };
    let date = normalize_jalali(&date).map_err(|_| bad_req("تاریخ نامعتبر است"))?;
    let allow_neg = app.get_setting("allow_negative_stock") == "1";
    let user = req.user().clone();
    let note = jstr(&v, "note").trim().to_string();
    let prefix = app.get_setting("transfer_prefix");
    let mut tid = 0i64;
    app.with_tx(|tx| {
        let num = app.next_counter(tx, "transfer")?;
        let number = format!("{}{}", prefix, pad_number(num, 6));
        tx.execute(
            "INSERT INTO transfers(number,date,from_warehouse_id,to_warehouse_id,note,user_id,created_at) VALUES(?,?,?,?,?,?,?)",
            params![number, date, from_id, to_id, note, user.id, now_unix()],
        )?;
        tid = tx.last_insert_rowid();
        let mut seen: std::collections::HashSet<i64> = std::collections::HashSet::new();
        for it in items_raw {
            let product_id = ji(it, "product_id");
            let qty = jf(it, "qty");
            if product_id <= 0 || qty <= 0.0 {
                return Err(bad_req("کالا و تعداد باید معتبر باشند"));
            }
            if !seen.insert(product_id) {
                return Err(bad_req("هر کالا را فقط یک بار در انتقال وارد کنید"));
            }
            let p = tx
                .query_row(&format!("{} WHERE p.id=?", PRODUCT_SELECT), params![product_id], scan_product)
                .optional()?
                .ok_or_else(|| not_found("کالا پیدا نشد"))?;
            let kind = p.get("kind").and_then(|x| x.as_str()).unwrap_or("");
            let name = p.get("name").and_then(|x| x.as_str()).unwrap_or("").to_string();
            let cost = p.get("cost").and_then(|x| x.as_f64()).unwrap_or(0.0);
            if kind != "goods" {
                return Err(bad_req(format!("فقط کالای فیزیکی قابل انتقال است: {}", name)));
            }
            if !allow_neg && stock_at(tx, product_id, from_id) < qty {
                return Err(bad_req(format!("موجودی انبار مبدأ برای «{}» کافی نیست", name)));
            }
            tx.execute("INSERT INTO transfer_items(transfer_id, product_id, qty) VALUES(?,?,?)", params![tid, product_id, qty])?;
            add_stock_move(tx, product_id, from_id, -qty, cost, &date, "transfer", tid, &format!("انتقال {}", number))?;
            add_stock_move(tx, product_id, to_id, qty, cost, &date, "transfer", tid, &format!("انتقال {}", number))?;
        }
        Ok(())
    })?;
    app.audit(user.id, "create_transfer", "transfer", tid, "");
    created(json!({"id": tid}))
}

fn handle_delete_transfer(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let user = req.user().clone();
    app.with_tx(|tx| {
        let row: Option<(String, String, i64, i64)> = tx
            .query_row("SELECT number, date, from_warehouse_id, to_warehouse_id FROM transfers WHERE id=?", params![id], |r| {
                Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?))
            })
            .optional()?;
        let Some((number, date, from, to)) = row else { return Err(not_found("انتقال پیدا نشد")) };
        let mut stmt = tx.prepare("SELECT product_id, qty FROM transfer_items WHERE transfer_id=?")?;
        let rows = stmt.query_map(params![id], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, f64>(1)?)))?;
        let mut items = Vec::new();
        for row in rows {
            items.push(row?);
        }
        drop(stmt);
        for (pid, qty) in items {
            let cost: f64 = tx.query_row("SELECT cost FROM products WHERE id=?", params![pid], |r| r.get(0)).unwrap_or(0.0);
            add_stock_move(tx, pid, to, -qty, cost, &date, "transfer_void", id, &format!("برگشت انتقال {}", number))?;
            add_stock_move(tx, pid, from, qty, cost, &date, "transfer_void", id, &format!("برگشت انتقال {}", number))?;
        }
        tx.execute("DELETE FROM transfer_items WHERE transfer_id=?", params![id])?;
        tx.execute("DELETE FROM transfers WHERE id=?", params![id])?;
        Ok(())
    })?;
    app.audit(user.id, "delete_transfer", "transfer", id, "");
    ok(json!({"ok": true}))
}

pub fn routes() -> Vec<Route> {
    vec![
        Route::get("/api/warehouses", handle_list_warehouses, ALL),
        Route::post("/api/warehouses", handle_create_warehouse, WH),
        Route::put("/api/warehouses/{id}", handle_update_warehouse, WH),
        Route::delete("/api/warehouses/{id}", handle_delete_warehouse, ADMIN),
        Route::get("/api/inventory", handle_inventory_list, INV),
        Route::get("/api/inventory/card", handle_stock_card, INV),
        Route::post("/api/inventory/adjust", handle_inventory_adjust, WH),
        Route::get("/api/transfers", handle_list_transfers, INV),
        Route::post("/api/transfers", handle_create_transfer, WH),
        Route::delete("/api/transfers/{id}", handle_delete_transfer, WH),
    ]
}

#[allow(dead_code)]
fn _unused() {
    let _ = (errf(400, "X", ""), add_stock_move as fn(&Connection, i64, i64, f64, f64, &str, &str, i64, &str) -> AResult<()>);
}
