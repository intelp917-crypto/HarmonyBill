use rusqlite::types::Value as SqlValue;
use rusqlite::{params, params_from_iter, Connection, OptionalExtension};
use serde_json::{json, Value};

use crate::app::{now_unix, App, User};
use crate::inventory::{add_stock_move, pad_number, stock_at};
use crate::jalali::{normalize_jalali, today_jalali};
use crate::ledger::{add_party_ledger, post_journal, post_reverse, JLine};
use crate::products::{scan_product, PRODUCT_SELECT};
use crate::util::{bad_req, created, jarr, jf, ji, jstr, jstr_vec, not_found, null_id, ok, round2, AResult, Out, Req, Route};

const WH: &[&str] = &["admin", "warehouse"];

const PURCHASE_SELECT: &str = "SELECT p.id, p.number, p.doc_type, p.date, COALESCE(p.supplier_id,0), COALESCE(s.name,''), COALESCE(p.warehouse_id,0), COALESCE(w.name,''), p.subtotal, p.discount, p.tax_rate, p.tax, p.total, p.paid_cash, p.paid_card, p.credit, p.status, COALESCE(p.note,''), COALESCE(u.full_name,''), p.created_at FROM purchases p LEFT JOIN suppliers s ON s.id=p.supplier_id LEFT JOIN warehouses w ON w.id=p.warehouse_id LEFT JOIN users u ON u.id=p.user_id";

fn scan_purchase(row: &rusqlite::Row) -> rusqlite::Result<Value> {
    Ok(json!({
        "id": row.get::<_, i64>(0)?, "number": row.get::<_, String>(1)?, "doc_type": row.get::<_, String>(2)?,
        "date": row.get::<_, String>(3)?, "supplier_id": row.get::<_, i64>(4)?, "supplier_name": row.get::<_, String>(5)?,
        "warehouse_id": row.get::<_, i64>(6)?, "warehouse_name": row.get::<_, String>(7)?,
        "subtotal": row.get::<_, f64>(8)?, "discount": row.get::<_, f64>(9)?, "tax_rate": row.get::<_, f64>(10)?,
        "tax": row.get::<_, f64>(11)?, "total": row.get::<_, f64>(12)?, "paid_cash": row.get::<_, f64>(13)?,
        "paid_card": row.get::<_, f64>(14)?, "credit": row.get::<_, f64>(15)?, "status": row.get::<_, String>(16)?,
        "note": row.get::<_, String>(17)?, "user_name": row.get::<_, String>(18)?, "created_at": row.get::<_, i64>(19)?
    }))
}

pub fn purchase_detail(conn: &Connection, id: i64) -> AResult<Value> {
    let mut p = conn
        .query_row(&format!("{} WHERE p.id=?", PURCHASE_SELECT), params![id], scan_purchase)
        .optional()?
        .ok_or_else(|| not_found("فاکتور خرید پیدا نشد"))?;
    let mut items = Vec::new();
    if let Ok(mut stmt) = conn.prepare("SELECT id, COALESCE(product_id,0), description, qty, unit_price, total FROM purchase_items WHERE purchase_id=? ORDER BY id") {
        if let Ok(rows) = stmt.query_map(params![id], |r| {
            Ok(json!({
                "id": r.get::<_, i64>(0)?, "product_id": r.get::<_, i64>(1)?, "description": r.get::<_, String>(2)?,
                "qty": r.get::<_, f64>(3)?, "unit_price": r.get::<_, f64>(4)?, "total": r.get::<_, f64>(5)?
            }))
        }) {
            for row in rows.flatten() {
                items.push(row);
            }
        }
    }
    p["items"] = Value::Array(items);
    Ok(p)
}

fn default_warehouse(tx: &Connection) -> i64 {
    tx.query_row("SELECT id FROM warehouses ORDER BY is_default DESC, id ASC LIMIT 1", [], |r| r.get(0)).unwrap_or(0)
}
fn warehouse_exists(tx: &Connection, id: i64) -> bool {
    tx.query_row("SELECT COUNT(*) FROM warehouses WHERE id=?", params![id], |r| r.get::<_, i64>(0)).unwrap_or(0) > 0
}

struct PItem {
    product: Value,
    qty: f64,
    price: f64,
    line_gross: f64,
    line_net: f64,
    net_unit: f64,
    serials: Vec<String>,
}

pub fn create_purchase(app: &App, tx: &Connection, input: &Value, user: &User) -> AResult<i64> {
    let mut doc_type = jstr(input, "doc_type");
    if doc_type.is_empty() {
        doc_type = "purchase".into();
    }
    if doc_type != "purchase" && doc_type != "return" {
        return Err(bad_req("نوع سند خرید نامعتبر است"));
    }
    let date_in = jstr(input, "date");
    let date = if date_in.is_empty() { today_jalali() } else { date_in };
    let date = normalize_jalali(&date).map_err(|_| bad_req("تاریخ سند نامعتبر است"))?;
    let items_in = jarr(input, "items");
    if items_in.is_empty() {
        return Err(bad_req("حداقل یک قلم کالا اضافه کنید"));
    }
    let supplier_id = ji(input, "supplier_id");
    let mut wh_id = ji(input, "warehouse_id");
    if wh_id == 0 {
        wh_id = default_warehouse(tx);
    }
    if wh_id == 0 || !warehouse_exists(tx, wh_id) {
        return Err(bad_req("انبار انتخاب‌شده معتبر نیست"));
    }
    if supplier_id > 0 {
        let n: i64 = tx.query_row("SELECT COUNT(*) FROM suppliers WHERE id=?", params![supplier_id], |r| r.get(0)).unwrap_or(0);
        if n == 0 {
            return Err(bad_req("تأمین‌کننده انتخاب‌شده پیدا نشد"));
        }
    }
    let discount_in = jf(input, "discount");
    let paid_cash_in = jf(input, "paid_cash");
    let paid_card_in = jf(input, "paid_card");
    if paid_cash_in < 0.0 || paid_card_in < 0.0 || discount_in < 0.0 {
        return Err(bad_req("مبالغ نمی‌توانند منفی باشند"));
    }
    let mut tax_rate = app.setting_float_tx(tx, "tax_rate", 10.0);
    if let Some(t) = input.get("tax_rate").and_then(|x| x.as_f64()) {
        tax_rate = t;
    }
    if !(0.0..=100.0).contains(&tax_rate) {
        return Err(bad_req("نرخ مالیات نامعتبر است"));
    }
    let allow_neg = app.get_setting_tx(tx, "allow_negative_stock") == "1";

    let mut items: Vec<PItem> = Vec::new();
    let mut subtotal = 0.0;
    for it in items_in {
        let product_id = ji(it, "product_id");
        let qty = jf(it, "qty");
        let price = jf(it, "unit_price");
        if product_id <= 0 {
            return Err(bad_req("کالای انتخاب‌شده معتبر نیست"));
        }
        if qty <= 0.0 {
            return Err(bad_req("تعداد باید بزرگ‌تر از صفر باشد"));
        }
        if price < 0.0 {
            return Err(bad_req("قیمت واحد نمی‌تواند منفی باشد"));
        }
        let p = tx
            .query_row(&format!("{} WHERE p.id=?", PRODUCT_SELECT), params![product_id], scan_product)
            .optional()?
            .ok_or_else(|| bad_req("کالای انتخاب‌شده پیدا نشد"))?;
        let kind = p.get("kind").and_then(|x| x.as_str()).unwrap_or("");
        let name = p.get("name").and_then(|x| x.as_str()).unwrap_or("").to_string();
        if kind != "goods" {
            return Err(bad_req(format!("فقط کالای فیزیکی قابل خرید است: {}", name)));
        }
        let line_gross = round2(qty * price);
        items.push(PItem { product: p, qty, price, line_gross, line_net: 0.0, net_unit: 0.0, serials: jstr_vec(it, "serials") });
        subtotal += line_gross;
    }
    let subtotal = round2(subtotal);
    if discount_in > subtotal + 0.01 {
        return Err(bad_req("تخفیف کل سند بیشتر از جمع اقلام است"));
    }
    let invoice_discount = round2(discount_in);
    let net = round2(subtotal - invoice_discount);
    let factor = if subtotal > 0.0 { net / subtotal } else { 1.0 };
    let mut allocated = 0.0;
    let len = items.len();
    for i in 0..len {
        if i == len - 1 {
            items[i].line_net = round2(net - allocated);
        } else {
            items[i].line_net = round2(items[i].line_gross * factor);
            allocated += items[i].line_net;
        }
        if items[i].qty > 0.0 {
            items[i].net_unit = items[i].line_net / items[i].qty;
        }
    }
    let tax = round2(net * tax_rate / 100.0);
    let total = round2(net + tax);
    let paid_cash = round2(paid_cash_in);
    let paid_card = round2(paid_card_in);
    let paid = round2(paid_cash + paid_card);
    if paid > total + 0.01 {
        return Err(bad_req("مبلغ پرداختی بیشتر از مبلغ سند است"));
    }
    let credit = round2(total - paid);
    if credit > 0.0 && supplier_id == 0 {
        return Err(bad_req("برای خرید نسیه، تأمین‌کننده را انتخاب کنید"));
    }
    let prefix_key = if doc_type == "return" { "purchase_return_prefix" } else { "purchase_prefix" };
    let num = app.next_counter(tx, &format!("purchase:{}", doc_type))?;
    let number = format!("{}{}", app.get_setting_tx(tx, prefix_key), pad_number(num, 6));
    let note = jstr(input, "note").trim().to_string();
    tx.execute(
        "INSERT INTO purchases(number,doc_type,date,supplier_id,warehouse_id,subtotal,discount,tax_rate,tax,total,paid_cash,paid_card,credit,status,note,user_id,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,'confirmed',?,?,?)",
        params![number, doc_type, date, null_id(supplier_id), wh_id, subtotal, invoice_discount, tax_rate, tax, total, paid_cash, paid_card, credit, note, user.id, now_unix()],
    )?;
    let purchase_id = tx.last_insert_rowid();
    for it in &items {
        let pid = it.product.get("id").and_then(|x| x.as_i64()).unwrap_or(0);
        let pname = it.product.get("name").and_then(|x| x.as_str()).unwrap_or("");
        tx.execute(
            "INSERT INTO purchase_items(purchase_id,product_id,description,qty,unit_price,total) VALUES(?,?,?,?,?,?)",
            params![purchase_id, pid, pname, it.qty, it.price, it.line_net],
        )?;
    }
    for it in &items {
        let pid = it.product.get("id").and_then(|x| x.as_i64()).unwrap_or(0);
        let pname = it.product.get("name").and_then(|x| x.as_str()).unwrap_or("").to_string();
        let pcost = it.product.get("cost").and_then(|x| x.as_f64()).unwrap_or(0.0);
        if doc_type == "purchase" {
            let cur_qty = stock_at(tx, pid, 0);
            let new_qty = cur_qty + it.qty;
            let new_cost = if new_qty > 0.0 {
                (cur_qty.abs() * pcost + it.qty * it.net_unit) / new_qty
            } else {
                it.net_unit
            };
            tx.execute("UPDATE products SET cost=? WHERE id=?", params![new_cost, pid])?;
            add_stock_move(tx, pid, wh_id, it.qty, it.net_unit, &date, "purchase", purchase_id, &format!("فاکتور خرید {}", number))?;
            for s in &it.serials {
                let s = s.trim();
                if s.is_empty() {
                    continue;
                }
                let _ = tx.execute("INSERT OR IGNORE INTO serials(product_id, serial, status) VALUES(?,?,'in_stock')", params![pid, s]);
            }
        } else {
            if !allow_neg && stock_at(tx, pid, wh_id) < it.qty {
                return Err(bad_req(format!("موجودی کالای «{}» برای برگشت به تأمین‌کننده کافی نیست", pname)));
            }
            add_stock_move(tx, pid, wh_id, -it.qty, pcost, &date, "purchase_return", purchase_id, &format!("برگشت به تأمین‌کننده {}", number))?;
            for s in &it.serials {
                let s = s.trim();
                if !s.is_empty() {
                    let _ = tx.execute("UPDATE serials SET status='returned' WHERE product_id=? AND serial=? AND status='in_stock'", params![pid, s]);
                }
            }
        }
    }
    let cash_acc = app.map_account(tx, "cash")?;
    let bank_acc = app.map_account(tx, "bank")?;
    let ap_acc = app.map_account(tx, "ap")?;
    let inv_acc = app.map_account(tx, "inventory")?;
    let vat_acc = app.map_account(tx, "vat")?;
    let lines: Vec<JLine>;
    let ledger_desc: String;
    if doc_type == "purchase" {
        ledger_desc = format!("فاکتور خرید {}", number);
        lines = vec![
            JLine::new(inv_acc, net, 0.0, format!("خرید کالا {}", number)),
            JLine::new(vat_acc, tax, 0.0, format!("مالیات خرید {}", number)),
            JLine::new(cash_acc, 0.0, paid_cash, format!("پرداخت نقدی {}", number)),
            JLine::new(bank_acc, 0.0, paid_card, format!("پرداخت کارتی {}", number)),
            JLine::new(ap_acc, 0.0, credit, format!("نسیه تأمین‌کننده {}", number)),
        ];
        if credit > 0.0 && supplier_id > 0 {
            add_party_ledger(tx, "supplier", supplier_id, &date, "purchase", purchase_id, 0.0, credit, &ledger_desc)?;
        }
    } else {
        ledger_desc = format!("برگشت به تأمین‌کننده {}", number);
        lines = vec![
            JLine::new(cash_acc, paid_cash, 0.0, format!("دریافت نقدی {}", number)),
            JLine::new(bank_acc, paid_card, 0.0, format!("دریافت کارتی {}", number)),
            JLine::new(ap_acc, credit, 0.0, format!("کاهش بدهی تأمین‌کننده {}", number)),
            JLine::new(inv_acc, 0.0, net, format!("برگشت کالا {}", number)),
            JLine::new(vat_acc, 0.0, tax, format!("برگشت مالیات خرید {}", number)),
        ];
        if credit > 0.0 && supplier_id > 0 {
            add_party_ledger(tx, "supplier", supplier_id, &date, "purchase_return", purchase_id, credit, 0.0, &ledger_desc)?;
        }
    }
    post_journal(app, tx, &date, &ledger_desc, "purchase", purchase_id, "purchase", user.id, &lines)?;
    Ok(purchase_id)
}

fn handle_create_purchase(app: &App, req: &Req) -> AResult<Out> {
    let input = req.json()?;
    let user = req.user().clone();
    let mut id = 0i64;
    app.with_tx(|tx| {
        id = create_purchase(app, tx, &input, &user)?;
        Ok(())
    })?;
    app.audit(user.id, "create_purchase", "purchase", id, &jstr(&input, "doc_type"));
    created(purchase_detail(&app.lock_conn(), id)?)
}

fn handle_list_purchases(app: &App, req: &Req) -> AResult<Out> {
    let from = req.q("from");
    let to = req.q("to");
    let doc_type = req.q("doc_type");
    let status = req.q("status");
    let q = req.q("q");
    let supplier = req.q_int("supplier_id", 0);
    let limit = req.q_int("limit", 300);
    let mut where_parts: Vec<&str> = vec!["1=1"];
    let mut args: Vec<SqlValue> = Vec::new();
    if !from.is_empty() {
        where_parts.push("p.date >= ?");
        args.push(SqlValue::Text(from));
    }
    if !to.is_empty() {
        where_parts.push("p.date <= ?");
        args.push(SqlValue::Text(to));
    }
    if !doc_type.is_empty() {
        where_parts.push("p.doc_type = ?");
        args.push(SqlValue::Text(doc_type));
    }
    if !status.is_empty() {
        where_parts.push("p.status = ?");
        args.push(SqlValue::Text(status));
    }
    if !q.is_empty() {
        where_parts.push("(p.number LIKE ? OR COALESCE(s.name,'') LIKE ? OR COALESCE(p.note,'') LIKE ?)");
        let like = format!("%{}%", q);
        args.push(SqlValue::Text(like.clone()));
        args.push(SqlValue::Text(like.clone()));
        args.push(SqlValue::Text(like));
    }
    if supplier > 0 {
        where_parts.push("p.supplier_id = ?");
        args.push(SqlValue::Integer(supplier));
    }
    args.push(SqlValue::Integer(limit));
    let sql = format!("{} WHERE {} ORDER BY p.date DESC, p.id DESC LIMIT ?", PURCHASE_SELECT, where_parts.join(" AND "));
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(&sql)?;
    let rows = stmt.query_map(params_from_iter(args.iter()), scan_purchase)?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn handle_get_purchase(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    ok(purchase_detail(&app.lock_conn(), id)?)
}

fn handle_void_purchase(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let v = req.json().unwrap_or(Value::Null);
    let reason = jstr(&v, "reason").trim().to_string();
    let user = req.user().clone();
    app.with_tx(|tx| {
        let row: Option<(String, String, String, String, Option<i64>, Option<i64>, f64)> = tx
            .query_row(
                "SELECT number, doc_type, date, status, supplier_id, warehouse_id, credit FROM purchases WHERE id=?",
                params![id],
                |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?, r.get(6)?)),
            )
            .optional()?;
        let Some((number, doc_type, _date, status, supplier_id, warehouse_id, credit)) = row else {
            return Err(not_found("فاکتور خرید پیدا نشد"));
        };
        if status == "voided" {
            return Err(bad_req("این سند قبلاً ابطال شده است"));
        }
        let wh_id = warehouse_id.unwrap_or(0);
        let mut stmt = tx.prepare("SELECT COALESCE(product_id,0), description, qty, unit_price FROM purchase_items WHERE purchase_id=? ORDER BY id")?;
        let rows = stmt.query_map(params![id], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, String>(1)?, r.get::<_, f64>(2)?, r.get::<_, f64>(3)?)))?;
        let mut items = Vec::new();
        for row in rows {
            items.push(row?);
        }
        drop(stmt);
        let today = today_jalali();
        let allow_neg = app.get_setting_tx(tx, "allow_negative_stock") == "1";
        if doc_type == "purchase" {
            for (pid, desc, qty, _price) in &items {
                if !allow_neg && stock_at(tx, *pid, wh_id) < *qty {
                    return Err(bad_req(format!("ابطال خرید ممکن نیست چون موجودی کالای «{}» کافی نیست (قسمتی از آن فروخته شده است)", desc)));
                }
                let cost: f64 = tx.query_row("SELECT cost FROM products WHERE id=?", params![pid], |r| r.get(0)).unwrap_or(0.0);
                add_stock_move(tx, *pid, wh_id, -*qty, cost, &today, "purchase_void", id, &format!("ابطال فاکتور خرید {}", number))?;
            }
            post_reverse(app, tx, "purchase", id, &today, &format!("ابطال فاکتور خرید {}", number), "purchase_void", user.id)?;
            if credit > 0.0 {
                if let Some(sid) = supplier_id {
                    add_party_ledger(tx, "supplier", sid, &today, "purchase_void", id, credit, 0.0, &format!("ابطال فاکتور خرید {}", number))?;
                }
            }
        } else {
            for (pid, _desc, qty, _price) in &items {
                let cost: f64 = tx.query_row("SELECT cost FROM products WHERE id=?", params![pid], |r| r.get(0)).unwrap_or(0.0);
                add_stock_move(tx, *pid, wh_id, *qty, cost, &today, "purchase_return_void", id, &format!("ابطال برگشت به تأمین‌کننده {}", number))?;
            }
            post_reverse(app, tx, "purchase", id, &today, &format!("ابطال برگشت به تأمین‌کننده {}", number), "purchase_void", user.id)?;
            if credit > 0.0 {
                if let Some(sid) = supplier_id {
                    add_party_ledger(tx, "supplier", sid, &today, "purchase_return_void", id, 0.0, credit, &format!("ابطال برگشت به تأمین‌کننده {}", number))?;
                }
            }
        }
        tx.execute("UPDATE purchases SET status='voided', voided_by=?, voided_at=?, void_reason=? WHERE id=?", params![user.id, now_unix(), reason, id])?;
        Ok(())
    })?;
    app.audit(user.id, "void_purchase", "purchase", id, &reason);
    ok(purchase_detail(&app.lock_conn(), id)?)
}

pub fn routes() -> Vec<Route> {
    vec![
        Route::get("/api/purchases", handle_list_purchases, WH),
        Route::get("/api/purchases/{id}", handle_get_purchase, WH),
        Route::post("/api/purchases", handle_create_purchase, WH),
        Route::post("/api/purchases/{id}/void", handle_void_purchase, WH),
    ]
}
