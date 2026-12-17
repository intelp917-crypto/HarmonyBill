use rusqlite::{params, Connection};
use serde_json::{json, Value};

use crate::app::App;
use crate::employees::calc_hours;
use crate::jalali::{jalali_month, today_jalali};
use crate::util::{ok, round2, AResult, Out, Req, Route};

const ACC: &[&str] = &["admin", "accountant"];

fn current_month_range() -> (String, String) {
    let today = today_jalali();
    let month = jalali_month(&today);
    (format!("{}/01", month), today)
}

fn report_range(req: &Req) -> (String, String) {
    let (def_from, def_to) = current_month_range();
    let mut from = req.q("from");
    let mut to = req.q("to");
    if from.is_empty() {
        from = def_from;
    }
    if to.is_empty() {
        to = def_to;
    }
    (from, to)
}

fn trial_balance_rows(conn: &Connection, from: &str, to: &str) -> (Vec<Value>, f64, f64) {
    let mut out: Vec<Value> = Vec::new();
    let mut td = 0.0;
    let mut tc = 0.0;
    let Ok(mut stmt) = conn.prepare(
        "SELECT a.id, a.code, a.name, a.type, COALESCE(SUM(l.debit),0), COALESCE(SUM(l.credit),0) FROM accounts a JOIN journal_lines l ON l.account_id=a.id JOIN journal_entries e ON e.id=l.entry_id WHERE a.is_group=0 AND e.date >= ? AND e.date <= ? GROUP BY a.id ORDER BY a.code",
    ) else {
        return (out, 0.0, 0.0);
    };
    if let Ok(rows) = stmt.query_map(params![from, to], |r| {
        Ok((
            r.get::<_, i64>(0)?,
            r.get::<_, String>(1)?,
            r.get::<_, String>(2)?,
            r.get::<_, String>(3)?,
            r.get::<_, f64>(4)?,
            r.get::<_, f64>(5)?,
        ))
    }) {
        for row in rows.flatten() {
            let (account_id, code, name, typ, debit, credit) = row;
            let debit = round2(debit);
            let credit = round2(credit);
            let balance = round2(debit - credit);
            td += debit;
            tc += credit;
            out.push(json!({
                "account_id": account_id, "code": code, "name": name, "type": typ,
                "debit": debit, "credit": credit, "balance": balance
            }));
        }
    }
    (out, round2(td), round2(tc))
}

fn handle_trial_balance(app: &App, req: &Req) -> AResult<Out> {
    let (from, to) = report_range(req);
    let (rows, td, tc) = trial_balance_rows(&app.lock_conn(), &from, &to);
    ok(json!({"from": from, "to": to, "rows": rows, "total_debit": td, "total_credit": tc}))
}

fn handle_income_statement(app: &App, req: &Req) -> AResult<Out> {
    let (from, to) = report_range(req);
    let (rows, _, _) = trial_balance_rows(&app.lock_conn(), &from, &to);
    let mut revenues: Vec<Value> = Vec::new();
    let mut expenses: Vec<Value> = Vec::new();
    let mut total_rev = 0.0;
    let mut total_exp = 0.0;
    for x in rows {
        let typ = x.get("type").and_then(|v| v.as_str()).unwrap_or("");
        let debit = x.get("debit").and_then(|v| v.as_f64()).unwrap_or(0.0);
        let credit = x.get("credit").and_then(|v| v.as_f64()).unwrap_or(0.0);
        if typ == "revenue" {
            let val = round2(credit - debit);
            let mut y = x.clone();
            y["balance"] = json!(val);
            revenues.push(y);
            total_rev += val;
        } else if typ == "expense" {
            let val = round2(debit - credit);
            let mut y = x.clone();
            y["balance"] = json!(val);
            expenses.push(y);
            total_exp += val;
        }
    }
    let total_rev = round2(total_rev);
    let total_exp = round2(total_exp);
    ok(json!({
        "from": from, "to": to, "revenues": revenues, "expenses": expenses,
        "total_revenue": total_rev, "total_expense": total_exp, "net_profit": round2(total_rev - total_exp)
    }))
}

fn handle_balance_sheet(app: &App, req: &Req) -> AResult<Out> {
    let mut as_of = req.q("as_of");
    if as_of.is_empty() {
        as_of = today_jalali();
    }
    let (rows, _, _) = trial_balance_rows(&app.lock_conn(), "1300/01/01", &as_of);
    let mut assets: Vec<Value> = Vec::new();
    let mut liabilities: Vec<Value> = Vec::new();
    let mut equity: Vec<Value> = Vec::new();
    let mut total_a = 0.0;
    let mut total_l = 0.0;
    let mut total_e = 0.0;
    let mut rev = 0.0;
    let mut exp = 0.0;
    for x in rows {
        let typ = x.get("type").and_then(|v| v.as_str()).unwrap_or("");
        let debit = x.get("debit").and_then(|v| v.as_f64()).unwrap_or(0.0);
        let credit = x.get("credit").and_then(|v| v.as_f64()).unwrap_or(0.0);
        let mut y = x.clone();
        match typ {
            "asset" => {
                let b = round2(debit - credit);
                y["balance"] = json!(b);
                total_a += b;
                assets.push(y);
            }
            "liability" => {
                let b = round2(credit - debit);
                y["balance"] = json!(b);
                total_l += b;
                liabilities.push(y);
            }
            "equity" => {
                let b = round2(credit - debit);
                y["balance"] = json!(b);
                total_e += b;
                equity.push(y);
            }
            "revenue" => rev += credit - debit,
            "expense" => exp += debit - credit,
            _ => {}
        }
    }
    let net_income = round2(rev - exp);
    let total_a = round2(total_a);
    let total_l = round2(total_l);
    let total_e = round2(total_e);
    ok(json!({
        "as_of": as_of, "assets": assets, "liabilities": liabilities, "equity": equity,
        "total_assets": total_a, "total_liabilities": total_l, "total_equity": total_e,
        "net_income": net_income, "total_liabilities_and_equity": round2(total_l + total_e + net_income)
    }))
}

fn handle_vat_report(app: &App, req: &Req) -> AResult<Out> {
    let (from, to) = report_range(req);
    let conn = app.lock_conn();
    let (sales_tax, return_tax): (f64, f64) = conn
        .query_row(
            "SELECT COALESCE(SUM(CASE WHEN doc_type='invoice' THEN tax ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN tax ELSE 0 END),0) FROM sales WHERE status='confirmed' AND date>=? AND date<=?",
            params![from, to],
            |r| Ok((r.get(0)?, r.get(1)?)),
        )
        .unwrap_or((0.0, 0.0));
    let (purchase_tax, purchase_return_tax): (f64, f64) = conn
        .query_row(
            "SELECT COALESCE(SUM(CASE WHEN doc_type='purchase' THEN tax ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN tax ELSE 0 END),0) FROM purchases WHERE status='confirmed' AND date>=? AND date<=?",
            params![from, to],
            |r| Ok((r.get(0)?, r.get(1)?)),
        )
        .unwrap_or((0.0, 0.0));
    let mut by_rate: Vec<Value> = Vec::new();
    if let Ok(mut stmt) = conn.prepare(
        "SELECT tax_rate, COALESCE(SUM(CASE WHEN doc_type='invoice' THEN tax ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN tax ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='invoice' THEN total-tax ELSE 0 END),0) - COALESCE(SUM(CASE WHEN doc_type='return' THEN total-tax ELSE 0 END),0) FROM sales WHERE status='confirmed' AND date>=? AND date<=? GROUP BY tax_rate ORDER BY tax_rate",
    ) {
        if let Ok(rows) = stmt.query_map(params![from, to], |r| {
            Ok((r.get::<_, f64>(0)?, r.get::<_, f64>(1)?, r.get::<_, f64>(2)?, r.get::<_, f64>(3)?))
        }) {
            for (rate, st, rt, base) in rows.flatten() {
                by_rate.push(json!({"rate": rate, "sales_tax": st, "return_tax": rt, "base": base}));
            }
        }
    }
    let output_tax = round2(sales_tax - return_tax);
    let input_tax = round2(purchase_tax - purchase_return_tax);
    ok(json!({
        "from": from, "to": to,
        "sales_tax": round2(sales_tax), "return_tax": round2(return_tax), "output_tax": output_tax,
        "purchase_tax": round2(purchase_tax), "purchase_return_tax": round2(purchase_return_tax), "input_tax": input_tax,
        "net_payable": round2(output_tax - input_tax), "by_rate": by_rate
    }))
}

pub fn sales_totals(app: &App, from: &str, to: &str) -> Value {
    let conn = app.lock_conn();
    let row = conn
        .query_row(
            "SELECT COALESCE(SUM(CASE WHEN doc_type='invoice' THEN 1 ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN 1 ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='invoice' THEN total-tax ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN total-tax ELSE 0 END),0), COALESCE(SUM(discount),0), COALESCE(SUM(tax),0), COALESCE(SUM(CASE WHEN doc_type='invoice' THEN paid_cash ELSE 0 END),0) - COALESCE(SUM(CASE WHEN doc_type='return' THEN paid_cash ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='invoice' THEN paid_card ELSE 0 END),0) - COALESCE(SUM(CASE WHEN doc_type='return' THEN paid_card ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='invoice' THEN credit ELSE 0 END),0) - COALESCE(SUM(CASE WHEN doc_type='return' THEN credit ELSE 0 END),0) FROM sales WHERE status='confirmed' AND doc_type IN ('invoice','return') AND date>=? AND date<=?",
            params![from, to],
            |r| {
                Ok((
                    r.get::<_, i64>(0)?, r.get::<_, i64>(1)?, r.get::<_, f64>(2)?, r.get::<_, f64>(3)?,
                    r.get::<_, f64>(4)?, r.get::<_, f64>(5)?, r.get::<_, f64>(6)?, r.get::<_, f64>(7)?, r.get::<_, f64>(8)?,
                ))
            },
        )
        .unwrap_or((0, 0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0));
    let (invoice_count, return_count, gross_sales, returns, discount, tax, cash, card, credit) = row;
    let (cogs_in, cogs_out): (f64, f64) = conn
        .query_row(
            "SELECT COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN si.unit_cost*si.qty ELSE 0 END),0), COALESCE(SUM(CASE WHEN s.doc_type='return' THEN si.unit_cost*si.qty ELSE 0 END),0) FROM sale_items si JOIN sales s ON s.id=si.sale_id WHERE s.status='confirmed' AND s.date>=? AND s.date<=?",
            params![from, to],
            |r| Ok((r.get(0)?, r.get(1)?)),
        )
        .unwrap_or((0.0, 0.0));
    let gross_sales = round2(gross_sales);
    let returns = round2(returns);
    let net_sales = round2(gross_sales - returns);
    let cogs = round2(cogs_in - cogs_out);
    json!({
        "invoice_count": invoice_count, "return_count": return_count,
        "gross_sales": gross_sales, "returns": returns, "discount": round2(discount), "tax": round2(tax),
        "net_sales": net_sales, "cogs": cogs, "profit": round2(net_sales - cogs),
        "cash": round2(cash), "card": round2(card), "credit": round2(credit)
    })
}

fn handle_sales_report(app: &App, req: &Req) -> AResult<Out> {
    let (from, to) = report_range(req);
    let mut group = req.q("group");
    if group.is_empty() {
        group = "day".into();
    }
    let totals = sales_totals(app, &from, &to);
    let conn = app.lock_conn();
    let mut rows_out: Vec<Value> = Vec::new();
    match group.as_str() {
        "day" | "month" => {
            let expr = if group == "month" { "substr(s.date,1,7)" } else { "s.date" };
            let sql = format!(
                "SELECT {} AS k, COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN s.total-s.tax ELSE 0 END),0), COALESCE(SUM(CASE WHEN s.doc_type='return' THEN s.total-s.tax ELSE 0 END),0), COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN 1 ELSE 0 END),0) FROM sales s WHERE s.status='confirmed' AND s.doc_type IN ('invoice','return') AND s.date>=? AND s.date<=? GROUP BY k ORDER BY k",
                expr
            );
            let mut stmt = conn.prepare(&sql)?;
            let rows = stmt.query_map(params![from, to], |r| {
                Ok((r.get::<_, String>(0)?, r.get::<_, f64>(1)?, r.get::<_, f64>(2)?, r.get::<_, i64>(3)?))
            })?;
            for row in rows {
                let (key, sales, returns, count) = row?;
                let sales = round2(sales);
                let returns = round2(returns);
                rows_out.push(json!({
                    "key": key, "label": key, "sales": sales, "returns": returns,
                    "net": round2(sales - returns), "cogs": 0.0, "profit": 0.0, "count": count
                }));
            }
            drop(stmt);
            let csql = format!(
                "SELECT {} AS k, COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN si.unit_cost*si.qty ELSE 0 END),0), COALESCE(SUM(CASE WHEN s.doc_type='return' THEN si.unit_cost*si.qty ELSE 0 END),0) FROM sale_items si JOIN sales s ON s.id=si.sale_id WHERE s.status='confirmed' AND s.date>=? AND s.date<=? GROUP BY k",
                expr
            );
            if let Ok(mut cstmt) = conn.prepare(&csql) {
                if let Ok(crows) = cstmt.query_map(params![from, to], |r| {
                    Ok((r.get::<_, String>(0)?, r.get::<_, f64>(1)?, r.get::<_, f64>(2)?))
                }) {
                    let mut cogs_map: std::collections::HashMap<String, f64> = std::collections::HashMap::new();
                    for crow in crows.flatten() {
                        cogs_map.insert(crow.0, round2(crow.1 - crow.2));
                    }
                    for r in rows_out.iter_mut() {
                        let key = r.get("key").and_then(|v| v.as_str()).unwrap_or("").to_string();
                        let cogs = cogs_map.get(&key).copied().unwrap_or(0.0);
                        let net = r.get("net").and_then(|v| v.as_f64()).unwrap_or(0.0);
                        r["cogs"] = json!(cogs);
                        r["profit"] = json!(round2(net - cogs));
                    }
                }
            }
        }
        "product" | "category" | "customer" => {
            let (key_expr, label_expr, join) = match group.as_str() {
                "product" => ("CAST(COALESCE(si.product_id,0) AS TEXT)", "si.description", ""),
                "category" => (
                    "CAST(COALESCE(p.category_id,0) AS TEXT)",
                    "COALESCE(cat.name,'بدون گروه')",
                    "LEFT JOIN products p ON p.id=si.product_id LEFT JOIN categories cat ON cat.id=p.category_id",
                ),
                _ => (
                    "CAST(COALESCE(s.customer_id,0) AS TEXT)",
                    "COALESCE(c.name,'مشتری متفرقه')",
                    "LEFT JOIN customers c ON c.id=s.customer_id",
                ),
            };
            let sql = format!(
                "SELECT {}, MAX({}), COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN si.total ELSE 0 END),0), COALESCE(SUM(CASE WHEN s.doc_type='return' THEN si.total ELSE 0 END),0), COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN si.unit_cost*si.qty ELSE 0 END),0), COALESCE(SUM(CASE WHEN s.doc_type='return' THEN si.unit_cost*si.qty ELSE 0 END),0), COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN 1 ELSE 0 END),0) FROM sale_items si JOIN sales s ON s.id=si.sale_id {} WHERE s.status='confirmed' AND s.date>=? AND s.date<=? GROUP BY 1 ORDER BY 3 DESC LIMIT 500",
                key_expr, label_expr, join
            );
            let mut stmt = conn.prepare(&sql)?;
            let rows = stmt.query_map(params![from, to], |r| {
                Ok((
                    r.get::<_, String>(0)?, r.get::<_, String>(1)?, r.get::<_, f64>(2)?, r.get::<_, f64>(3)?,
                    r.get::<_, f64>(4)?, r.get::<_, f64>(5)?, r.get::<_, i64>(6)?,
                ))
            })?;
            for row in rows {
                let (key, label, sales, returns, cogs_in, cogs_out, count) = row?;
                let sales = round2(sales);
                let returns = round2(returns);
                let net = round2(sales - returns);
                let cogs = round2(cogs_in - cogs_out);
                rows_out.push(json!({
                    "key": key, "label": label, "sales": sales, "returns": returns,
                    "net": net, "cogs": cogs, "profit": round2(net - cogs), "count": count
                }));
            }
        }
        _ => {}
    }
    ok(json!({"from": from, "to": to, "group": group, "rows": rows_out, "totals": totals}))
}

fn handle_purchases_report(app: &App, req: &Req) -> AResult<Out> {
    let (from, to) = report_range(req);
    let conn = app.lock_conn();
    let (count, ret_count, total, returns, tax): (i64, i64, f64, f64, f64) = conn
        .query_row(
            "SELECT COALESCE(SUM(CASE WHEN doc_type='purchase' THEN 1 ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN 1 ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='purchase' THEN total ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN total ELSE 0 END),0), COALESCE(SUM(tax),0) FROM purchases WHERE status='confirmed' AND date>=? AND date<=?",
            params![from, to],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?)),
        )
        .unwrap_or((0, 0, 0.0, 0.0, 0.0));
    let mut stmt = conn.prepare(
        "SELECT p.date, p.number, p.doc_type, COALESCE(s.name,''), p.total, p.tax, p.status FROM purchases p LEFT JOIN suppliers s ON s.id=p.supplier_id WHERE p.date>=? AND p.date<=? ORDER BY p.date DESC, p.id DESC LIMIT 500",
    )?;
    let rows = stmt.query_map(params![from, to], |r| {
        Ok(json!({
            "date": r.get::<_, String>(0)?, "number": r.get::<_, String>(1)?, "doc_type": r.get::<_, String>(2)?,
            "supplier_name": r.get::<_, String>(3)?, "total": r.get::<_, f64>(4)?, "tax": r.get::<_, f64>(5)?, "status": r.get::<_, String>(6)?
        }))
    })?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(json!({
        "from": from, "to": to, "purchase_count": count, "return_count": ret_count,
        "total": round2(total), "returns": round2(returns), "net": round2(total - returns), "tax": round2(tax), "rows": out
    }))
}

fn handle_profit_report(app: &App, req: &Req) -> AResult<Out> {
    let (from, to) = report_range(req);
    let totals = sales_totals(app, &from, &to);
    ok(json!({"from": from, "to": to, "totals": totals}))
}

fn handle_inventory_report(app: &App, _req: &Req) -> AResult<Out> {
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(
        "SELECT p.id, p.name, COALESCE(p.barcode,''), p.unit, p.cost, p.min_stock, p.price_retail, COALESCE((SELECT SUM(m.qty) FROM stock_moves m WHERE m.product_id=p.id),0) AS stock FROM products p WHERE p.active=1 AND p.kind='goods' ORDER BY p.name",
    )?;
    let rows = stmt.query_map([], |r| {
        Ok((
            r.get::<_, i64>(0)?, r.get::<_, String>(1)?, r.get::<_, String>(2)?, r.get::<_, String>(3)?,
            r.get::<_, f64>(4)?, r.get::<_, f64>(5)?, r.get::<_, f64>(6)?, r.get::<_, f64>(7)?,
        ))
    })?;
    let mut out = Vec::new();
    let mut total_value = 0.0;
    let mut low_count = 0i64;
    for row in rows {
        let (product_id, name, barcode, unit, cost, min_stock, price, stock) = row?;
        let stock = round2(stock);
        let value = round2(stock * cost);
        let low = min_stock > 0.0 && stock <= min_stock;
        if low {
            low_count += 1;
        }
        total_value += value;
        out.push(json!({
            "product_id": product_id, "name": name, "barcode": barcode, "unit": unit, "cost": cost,
            "min_stock": min_stock, "price_retail": price, "stock": stock, "value": value, "low": low
        }));
    }
    ok(json!({"as_of": today_jalali(), "rows": out, "total_value": round2(total_value), "low_count": low_count}))
}

fn handle_customer_debts_report(app: &App, _req: &Req) -> AResult<Out> {
    let today = today_jalali();
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(
        "SELECT c.id, c.name, COALESCE(c.phone,''), COALESCE((SELECT SUM(l.debit-l.credit) FROM party_ledger l WHERE l.party_type='customer' AND l.party_id=c.id),0) AS balance, COALESCE((SELECT SUM(x.amount-x.paid_amount) FROM installments x WHERE x.customer_id=c.id AND x.status<>'paid' AND x.due_date<?),0) AS overdue FROM customers c ORDER BY balance DESC",
    )?;
    let rows = stmt.query_map(params![today], |r| {
        Ok((r.get::<_, i64>(0)?, r.get::<_, String>(1)?, r.get::<_, String>(2)?, r.get::<_, f64>(3)?, r.get::<_, f64>(4)?))
    })?;
    let mut out = Vec::new();
    let mut total = 0.0;
    let mut total_overdue = 0.0;
    for row in rows {
        let (customer_id, name, phone, balance, overdue) = row?;
        let balance = round2(balance);
        let overdue = round2(overdue);
        if balance > 0.009 || overdue > 0.009 {
            total += balance;
            total_overdue += overdue;
            out.push(json!({"customer_id": customer_id, "name": name, "phone": phone, "balance": balance, "overdue": overdue}));
        }
    }
    ok(json!({"as_of": today, "rows": out, "total": round2(total), "total_overdue": round2(total_overdue)}))
}

fn handle_cheques_report(app: &App, req: &Req) -> AResult<Out> {
    let (from, to) = report_range(req);
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(
        "SELECT ch.id, ch.number, COALESCE(ch.bank,''), ch.due_date, ch.amount, ch.direction, ch.status, CASE WHEN ch.party_type='customer' THEN COALESCE(c.name,'') ELSE COALESCE(s.name,'') END FROM cheques ch LEFT JOIN customers c ON c.id=ch.party_id AND ch.party_type='customer' LEFT JOIN suppliers s ON s.id=ch.party_id AND ch.party_type='supplier' WHERE ch.due_date>=? AND ch.due_date<=? ORDER BY ch.due_date ASC",
    )?;
    let rows = stmt.query_map(params![from, to], |r| {
        Ok((
            r.get::<_, i64>(0)?, r.get::<_, String>(1)?, r.get::<_, String>(2)?, r.get::<_, String>(3)?,
            r.get::<_, f64>(4)?, r.get::<_, String>(5)?, r.get::<_, String>(6)?, r.get::<_, String>(7)?,
        ))
    })?;
    let mut out = Vec::new();
    let mut received_pending = 0.0;
    let mut issued_pending = 0.0;
    for row in rows {
        let (id, number, bank, due_date, amount, direction, status, party) = row?;
        if status == "pending" {
            if direction == "received" {
                received_pending += amount;
            } else {
                issued_pending += amount;
            }
        }
        out.push(json!({
            "id": id, "number": number, "bank": bank, "due_date": due_date, "amount": amount,
            "direction": direction, "status": status, "party_name": party
        }));
    }
    ok(json!({"from": from, "to": to, "rows": out, "received_pending": round2(received_pending), "issued_pending": round2(issued_pending)}))
}

fn handle_payroll_report(app: &App, req: &Req) -> AResult<Out> {
    let mut ym = req.q("year_month");
    if ym.is_empty() {
        ym = jalali_month(&today_jalali());
    }
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(
        "SELECT p.id, p.employee_id, e.name, p.year_month, p.base_salary, p.additions, p.deductions, p.advance, p.net, p.date, COALESCE(p.note,'') FROM payrolls p JOIN employees e ON e.id=p.employee_id WHERE p.year_month=? ORDER BY e.name",
    )?;
    let rows = stmt.query_map(params![ym], |r| {
        Ok((
            json!({
                "id": r.get::<_, i64>(0)?, "employee_id": r.get::<_, i64>(1)?, "employee_name": r.get::<_, String>(2)?,
                "year_month": r.get::<_, String>(3)?, "base_salary": r.get::<_, f64>(4)?, "additions": r.get::<_, f64>(5)?,
                "deductions": r.get::<_, f64>(6)?, "advance": r.get::<_, f64>(7)?, "net": r.get::<_, f64>(8)?,
                "date": r.get::<_, String>(9)?, "note": r.get::<_, String>(10)?
            }),
            r.get::<_, f64>(8)?,
            r.get::<_, f64>(4)? + r.get::<_, f64>(5)?,
        ))
    })?;
    let mut out = Vec::new();
    let mut total_net = 0.0;
    let mut total_expense = 0.0;
    for row in rows {
        let (p, net, exp) = row?;
        total_net += net;
        total_expense += exp;
        out.push(p);
    }
    ok(json!({"year_month": ym, "rows": out, "total_net": round2(total_net), "total_expense": round2(total_expense)}))
}

fn handle_attendance_report(app: &App, req: &Req) -> AResult<Out> {
    let mut ym = req.q("year_month");
    if ym.is_empty() {
        ym = jalali_month(&today_jalali());
    }
    let conn = app.lock_conn();
    let mut out: Vec<Value> = Vec::new();
    {
        let mut stmt = conn.prepare(
            "SELECT e.id, e.name, COALESCE(e.position,''), COALESCE(SUM(CASE WHEN at.kind='work' THEN 1 ELSE 0 END),0), COALESCE(SUM(CASE WHEN at.kind='leave' THEN 1 ELSE 0 END),0), COALESCE(SUM(CASE WHEN at.kind='rest' THEN 1 ELSE 0 END),0) FROM employees e LEFT JOIN attendance at ON at.employee_id=e.id AND substr(at.date,1,7)=? WHERE e.active=1 GROUP BY e.id ORDER BY e.name",
        )?;
        let rows = stmt.query_map(params![ym], |r| {
            Ok(json!({
                "employee_id": r.get::<_, i64>(0)?, "name": r.get::<_, String>(1)?, "position": r.get::<_, String>(2)?,
                "work_days": r.get::<_, i64>(3)?, "leave_days": r.get::<_, i64>(4)?, "rest_days": r.get::<_, i64>(5)?,
                "hours": 0.0
            }))
        })?;
        for row in rows {
            out.push(row?);
        }
    }
    for x in out.iter_mut() {
        let emp_id = x.get("employee_id").and_then(|v| v.as_i64()).unwrap_or(0);
        let mut hours = 0.0;
        if let Ok(mut stmt) = conn.prepare("SELECT COALESCE(check_in,''), COALESCE(check_out,'') FROM attendance WHERE employee_id=? AND substr(date,1,7)=? AND kind='work'") {
            if let Ok(rows) = stmt.query_map(params![emp_id, ym], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?))) {
                for row in rows.flatten() {
                    hours = round2(hours + calc_hours(&row.0, &row.1));
                }
            }
        }
        x["hours"] = json!(hours);
    }
    ok(json!({"year_month": ym, "rows": out}))
}

pub fn routes() -> Vec<Route> {
    vec![
        Route::get("/api/reports/trial-balance", handle_trial_balance, ACC),
        Route::get("/api/reports/income-statement", handle_income_statement, ACC),
        Route::get("/api/reports/balance-sheet", handle_balance_sheet, ACC),
        Route::get("/api/reports/vat", handle_vat_report, ACC),
        Route::get("/api/reports/sales", handle_sales_report, ACC),
        Route::get("/api/reports/purchases", handle_purchases_report, ACC),
        Route::get("/api/reports/profit", handle_profit_report, ACC),
        Route::get("/api/reports/inventory", handle_inventory_report, ACC),
        Route::get("/api/reports/customer-debts", handle_customer_debts_report, ACC),
        Route::get("/api/reports/cheques", handle_cheques_report, ACC),
        Route::pro(Route::get("/api/reports/payroll", handle_payroll_report, ACC)),
        Route::pro(Route::get("/api/reports/attendance", handle_attendance_report, ACC)),
    ]
}
