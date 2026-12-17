use rusqlite::{params, Connection, OptionalExtension};
use serde_json::{json, Value};

use crate::app::{now_unix, App};
use crate::jalali::{jalali_add_days, jalali_month, today_jalali};
use crate::reports::sales_totals;
use crate::sales::{scan_sale, SALE_SELECT};
use crate::util::{bad_req, created, errf, jf, ji, jstr, not_found, ok, round2, AResult, Out, Req, Route};

const ALL: &[&str] = &["admin", "cashier", "warehouse", "accountant"];
const POS: &[&str] = &["admin", "cashier"];

fn handle_dashboard(app: &App, _req: &Req) -> AResult<Out> {
    let today = today_jalali();
    let month = jalali_month(&today);
    let conn = app.lock_conn();
    let (today_total, today_count): (f64, i64) = conn
        .query_row(
            "SELECT COALESCE(SUM(total),0), COUNT(*) FROM sales WHERE status='confirmed' AND doc_type='invoice' AND date=?",
            params![today],
            |r| Ok((r.get(0)?, r.get(1)?)),
        )
        .unwrap_or((0.0, 0));
    drop(conn);
    let month_totals = sales_totals(app, &format!("{}/01", month), &today);
    let conn = app.lock_conn();
    let customer_debt: f64 = conn
        .query_row(
            "SELECT COALESCE(SUM(bal),0) FROM (SELECT SUM(l.debit-l.credit) AS bal FROM party_ledger l WHERE l.party_type='customer' GROUP BY l.party_id HAVING bal > 0)",
            [],
            |r| r.get(0),
        )
        .unwrap_or(0.0);
    let low_stock: i64 = conn
        .query_row(
            "SELECT COUNT(*) FROM products p WHERE p.active=1 AND p.kind='goods' AND p.min_stock>0 AND COALESCE((SELECT SUM(m.qty) FROM stock_moves m WHERE m.product_id=p.id),0) <= p.min_stock",
            [],
            |r| r.get(0),
        )
        .unwrap_or(0);
    let week_ahead = jalali_add_days(&today, 7).unwrap_or_default();
    let (cheques_due_count, cheques_due_amount): (i64, f64) = conn
        .query_row(
            "SELECT COUNT(*), COALESCE(SUM(amount),0) FROM cheques WHERE status='pending' AND direction='received' AND due_date>=? AND due_date<=?",
            params![today, week_ahead],
            |r| Ok((r.get(0)?, r.get(1)?)),
        )
        .unwrap_or((0, 0.0));
    let (overdue_count, overdue_amount): (i64, f64) = conn
        .query_row(
            "SELECT COUNT(*), COALESCE(SUM(amount-paid_amount),0) FROM installments WHERE status<>'paid' AND due_date<?",
            params![today],
            |r| Ok((r.get(0)?, r.get(1)?)),
        )
        .unwrap_or((0, 0.0));

    let mut sales_by_date: std::collections::HashMap<String, f64> = std::collections::HashMap::new();
    let from_date = jalali_add_days(&today, -13).unwrap_or_else(|_| today.clone());
    if let Ok(mut stmt) = conn.prepare("SELECT date, COALESCE(SUM(total),0) FROM sales WHERE status='confirmed' AND doc_type='invoice' AND date>=? AND date<=? GROUP BY date") {
        if let Ok(rows) = stmt.query_map(params![from_date, today], |r| Ok((r.get::<_, String>(0)?, r.get::<_, f64>(1)?))) {
            for row in rows.flatten() {
                sales_by_date.insert(row.0, row.1);
            }
        }
    }
    let mut chart: Vec<Value> = Vec::new();
    for i in (0..=13).rev() {
        let Ok(d) = jalali_add_days(&today, -i) else { continue };
        let label = if d.len() >= 10 { d[8..10].to_string() } else { d.clone() };
        let total = sales_by_date.get(&d).copied().unwrap_or(0.0);
        chart.push(json!({"date": d, "label": label, "total": round2(total)}));
    }
    let mut top: Vec<Value> = Vec::new();
    if let Ok(mut stmt) = conn.prepare(
        "SELECT si.description, SUM(si.qty), SUM(si.total) FROM sale_items si JOIN sales s ON s.id=si.sale_id WHERE s.status='confirmed' AND s.doc_type='invoice' AND s.date>=? AND s.date<=? GROUP BY si.description ORDER BY 3 DESC LIMIT 5",
    ) {
        if let Ok(rows) = stmt.query_map(params![format!("{}/01", month), today], |r| {
            Ok((r.get::<_, String>(0)?, r.get::<_, f64>(1)?, r.get::<_, f64>(2)?))
        }) {
            for row in rows.flatten() {
                top.push(json!({"name": row.0, "qty": round2(row.1), "total": round2(row.2)}));
            }
        }
    }
    let mut recent: Vec<Value> = Vec::new();
    if let Ok(mut stmt) = conn.prepare(&format!("{} ORDER BY s.id DESC LIMIT 8", SALE_SELECT)) {
        if let Ok(rows) = stmt.query_map([], |r| scan_sale(r)) {
            for row in rows.flatten() {
                recent.push(row);
            }
        }
    }
    ok(json!({
        "today": today, "month": month,
        "today_total": round2(today_total), "today_count": today_count,
        "month_totals": month_totals,
        "customer_debt": round2(customer_debt),
        "low_stock_count": low_stock,
        "cheques_due_count": cheques_due_count, "cheques_due_amount": round2(cheques_due_amount),
        "overdue_installments_count": overdue_count, "overdue_installments_amount": round2(overdue_amount),
        "chart": chart, "top_products": top, "recent_sales": recent
    }))
}

fn handle_list_quick_keys(app: &App, _req: &Req) -> AResult<Out> {
    let conn = app.lock_conn();
    let mut stmt = conn.prepare("SELECT q.id, q.product_id, COALESCE(q.label,''), q.sort, p.name, COALESCE(p.barcode,''), p.price_retail, p.unit, p.kind, p.active, COALESCE((SELECT SUM(m.qty) FROM stock_moves m WHERE m.product_id=p.id),0) FROM quick_keys q JOIN products p ON p.id=q.product_id ORDER BY q.sort, q.id")?;
    let rows = stmt.query_map([], |r| {
        Ok(json!({
            "id": r.get::<_, i64>(0)?, "product_id": r.get::<_, i64>(1)?, "label": r.get::<_, String>(2)?,
            "sort": r.get::<_, i64>(3)?, "name": r.get::<_, String>(4)?, "barcode": r.get::<_, String>(5)?,
            "price_retail": r.get::<_, f64>(6)?, "unit": r.get::<_, String>(7)?, "kind": r.get::<_, String>(8)?,
            "active": r.get::<_, i64>(9)? == 1, "stock": r.get::<_, f64>(10)?
        }))
    })?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn handle_create_quick_key(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let product_id = ji(&v, "product_id");
    let label = jstr(&v, "label").trim().to_string();
    if product_id <= 0 {
        return Err(bad_req("کالا را انتخاب کنید"));
    }
    let conn = app.lock_conn();
    let n: i64 = conn.query_row("SELECT COUNT(*) FROM quick_keys WHERE product_id=?", params![product_id], |r| r.get(0)).unwrap_or(0);
    if n > 0 {
        return Err(errf(409, "DUPLICATE", "این کالا قبلاً در کلیدهای سریع است"));
    }
    let sort: i64 = conn.query_row("SELECT COALESCE(MAX(sort),0)+1 FROM quick_keys", [], |r| r.get(0)).unwrap_or(1);
    conn.execute("INSERT INTO quick_keys(product_id, label, sort) VALUES(?,?,?)", params![product_id, label, sort])?;
    let id = conn.last_insert_rowid();
    created(json!({"id": id}))
}

fn handle_delete_quick_key(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    app.lock_conn().execute("DELETE FROM quick_keys WHERE id=?", params![id])?;
    ok(json!({"ok": true}))
}

fn shift_summary(conn: &Connection, id: i64) -> AResult<Value> {
    let row: Option<(i64, i64, String, i64, Option<i64>, f64, Option<f64>, String, String)> = conn
        .query_row(
            "SELECT sh.id, sh.user_id, COALESCE(u.full_name,''), sh.opened_at, sh.closed_at, sh.opening_cash, sh.closing_cash, sh.status, COALESCE(sh.note,'') FROM shifts sh LEFT JOIN users u ON u.id=sh.user_id WHERE sh.id=?",
            params![id],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?, r.get(6)?, r.get(7)?, r.get(8)?)),
        )
        .optional()?;
    let Some((sid, user_id, user_name, opened_at, closed_at, opening_cash, closing_cash, status, note)) = row else {
        return Err(not_found("شیفت پیدا نشد"));
    };
    let (sales_cash, sales_card, sales_credit, returns_cash, returns_card, returns_credit, sales_count, return_count): (f64, f64, f64, f64, f64, f64, i64, i64) = conn
        .query_row(
            "SELECT COALESCE(SUM(CASE WHEN doc_type='invoice' THEN paid_cash ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='invoice' THEN paid_card ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='invoice' THEN credit ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN paid_cash ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN paid_card ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN credit ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='invoice' THEN 1 ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN 1 ELSE 0 END),0) FROM sales WHERE shift_id=? AND status='confirmed'",
            params![id],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?, r.get(6)?, r.get(7)?)),
        )
        .unwrap_or((0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0, 0));
    let (receipts_cash, receipts_card, receipts_cheque): (f64, f64, f64) = conn
        .query_row(
            "SELECT COALESCE(SUM(CASE WHEN kind='receipt' AND method='cash' THEN amount ELSE 0 END),0), COALESCE(SUM(CASE WHEN kind='receipt' AND method='card' THEN amount ELSE 0 END),0), COALESCE(SUM(CASE WHEN kind='receipt' AND method='cheque' THEN amount ELSE 0 END),0) FROM payments WHERE shift_id=?",
            params![id],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)),
        )
        .unwrap_or((0.0, 0.0, 0.0));
    let closing_cash = closing_cash.unwrap_or(0.0);
    let expected_cash = round2(opening_cash + sales_cash - returns_cash + receipts_cash);
    let cash_difference = if status == "closed" { round2(closing_cash - expected_cash) } else { 0.0 };
    Ok(json!({
        "id": sid, "user_id": user_id, "user_name": user_name,
        "opened_at": opened_at, "closed_at": closed_at.unwrap_or(0),
        "opening_cash": opening_cash, "closing_cash": closing_cash, "status": status, "note": note,
        "sales_cash": sales_cash, "sales_card": sales_card, "sales_credit": sales_credit,
        "returns_cash": returns_cash, "returns_card": returns_card, "returns_credit": returns_credit,
        "receipts_cash": receipts_cash, "receipts_card": receipts_card, "receipts_cheque": receipts_cheque,
        "sales_count": sales_count, "return_count": return_count,
        "expected_cash": expected_cash, "cash_difference": cash_difference
    }))
}

fn handle_current_shift(app: &App, req: &Req) -> AResult<Out> {
    let u = req.user();
    let conn = app.lock_conn();
    let id: Option<i64> = conn
        .query_row("SELECT id FROM shifts WHERE user_id=? AND status='open' ORDER BY id DESC LIMIT 1", params![u.id], |r| r.get(0))
        .optional()?;
    let Some(id) = id else { return ok(Value::Null) };
    ok(shift_summary(&conn, id)?)
}

fn handle_open_shift(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let opening_cash = jf(&v, "opening_cash");
    let _ = jstr(&v, "unused");
    if opening_cash < 0.0 {
        return Err(bad_req("موجودی اولیه نمی‌تواند منفی باشد"));
    }
    let u = req.user();
    let conn = app.lock_conn();
    let existing: Option<i64> = conn
        .query_row("SELECT id FROM shifts WHERE user_id=? AND status='open' LIMIT 1", params![u.id], |r| r.get(0))
        .optional()?;
    if existing.is_some() {
        return Err(errf(409, "SHIFT_OPEN", "شما یک شیفت باز دارید"));
    }
    conn.execute(
        "INSERT INTO shifts(user_id, opened_at, opening_cash, status) VALUES(?,?,?,'open')",
        params![u.id, now_unix(), round2(opening_cash)],
    )?;
    let id = conn.last_insert_rowid();
    let s = shift_summary(&conn, id)?;
    created(s)
}

fn handle_close_shift(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let v = req.json()?;
    let closing_cash = jf(&v, "closing_cash");
    let note = jstr(&v, "note").trim().to_string();
    if closing_cash < 0.0 {
        return Err(bad_req("موجودی پایانی نمی‌تواند منفی باشد"));
    }
    let u = req.user();
    let conn = app.lock_conn();
    let row: Option<(i64, String)> = conn
        .query_row("SELECT user_id, status FROM shifts WHERE id=?", params![id], |r| Ok((r.get(0)?, r.get(1)?)))
        .optional()?;
    let Some((owner, status)) = row else { return Err(not_found("شیفت پیدا نشد")) };
    if status != "open" {
        return Err(bad_req("این شیفت قبلاً بسته شده است"));
    }
    if owner != u.id && u.role != "admin" {
        return Err(errf(403, "FORBIDDEN", "فقط صاحب شیفت یا مدیر می‌تواند آن را ببندد"));
    }
    conn.execute(
        "UPDATE shifts SET closed_at=?, closing_cash=?, note=?, status='closed' WHERE id=?",
        params![now_unix(), round2(closing_cash), note, id],
    )?;
    let s = shift_summary(&conn, id)?;
    drop(conn);
    app.audit(u.id, "close_shift", "shift", id, "");
    ok(s)
}

fn handle_list_shifts(app: &App, _req: &Req) -> AResult<Out> {
    let conn = app.lock_conn();
    let mut stmt = conn.prepare("SELECT id FROM shifts ORDER BY id DESC LIMIT 50")?;
    let rows = stmt.query_map([], |r| r.get::<_, i64>(0))?;
    let mut ids = Vec::new();
    for row in rows {
        ids.push(row?);
    }
    drop(stmt);
    let mut out = Vec::new();
    for id in ids {
        if let Ok(s) = shift_summary(&conn, id) {
            out.push(s);
        }
    }
    ok(Value::Array(out))
}

pub fn routes() -> Vec<Route> {
    vec![
        Route::get("/api/dashboard", handle_dashboard, ALL),
        Route::get("/api/quick-keys", handle_list_quick_keys, ALL),
        Route::post("/api/quick-keys", handle_create_quick_key, POS),
        Route::delete("/api/quick-keys/{id}", handle_delete_quick_key, POS),
        Route::get("/api/shifts/current", handle_current_shift, ALL),
        Route::post("/api/shifts/open", handle_open_shift, POS),
        Route::post("/api/shifts/{id}/close", handle_close_shift, POS),
        Route::get("/api/shifts", handle_list_shifts, POS),
    ]
}

