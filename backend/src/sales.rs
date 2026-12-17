use rusqlite::types::Value as SqlValue;
use rusqlite::{params, params_from_iter, Connection, OptionalExtension};
use serde_json::{json, Value};

use crate::app::{now_unix, App, User};
use crate::auth::check_password;
use crate::inventory::{add_stock_move, pad_number, stock_at};
use crate::jalali::{normalize_jalali, today_jalali};
use crate::ledger::{add_party_ledger, post_journal, post_reverse, JLine};
use crate::products::{scan_product, PRODUCT_SELECT};
use crate::util::{bad_req, contains_str, created, errf, jarr, jf, ji, jstr, jstr_vec, not_found, null_id, ok, round2, AResult, Out, Req, Route};
use crate::util::jbool;

const ALL: &[&str] = &["admin", "cashier", "warehouse", "accountant"];
const POS: &[&str] = &["admin", "cashier"];

pub const SALE_SELECT: &str = "SELECT s.id, s.number, s.series, s.doc_type, s.date, COALESCE(s.customer_id,0), COALESCE(c.name,''), COALESCE(s.warehouse_id,0), COALESCE(w.name,''), s.subtotal, s.discount, s.tax_rate, s.tax, s.total, s.paid_cash, s.paid_card, s.credit, s.status, COALESCE(s.note,''), COALESCE(u.full_name,''), s.created_at FROM sales s LEFT JOIN customers c ON c.id=s.customer_id LEFT JOIN warehouses w ON w.id=s.warehouse_id LEFT JOIN users u ON u.id=s.user_id";

pub fn scan_sale(row: &rusqlite::Row) -> rusqlite::Result<Value> {
    Ok(json!({
        "id": row.get::<_, i64>(0)?,
        "number": row.get::<_, String>(1)?,
        "series": row.get::<_, String>(2)?,
        "doc_type": row.get::<_, String>(3)?,
        "date": row.get::<_, String>(4)?,
        "customer_id": row.get::<_, i64>(5)?,
        "customer_name": row.get::<_, String>(6)?,
        "warehouse_id": row.get::<_, i64>(7)?,
        "warehouse_name": row.get::<_, String>(8)?,
        "subtotal": row.get::<_, f64>(9)?,
        "discount": row.get::<_, f64>(10)?,
        "tax_rate": row.get::<_, f64>(11)?,
        "tax": row.get::<_, f64>(12)?,
        "total": row.get::<_, f64>(13)?,
        "paid_cash": row.get::<_, f64>(14)?,
        "paid_card": row.get::<_, f64>(15)?,
        "credit": row.get::<_, f64>(16)?,
        "status": row.get::<_, String>(17)?,
        "note": row.get::<_, String>(18)?,
        "user_name": row.get::<_, String>(19)?,
        "created_at": row.get::<_, i64>(20)?,
    }))
}

pub fn fill_sale_details(conn: &Connection, s: &mut Value) {
    let sid = s.get("id").and_then(|x| x.as_i64()).unwrap_or(0);
    let mut items: Vec<Value> = Vec::new();
    if let Ok(mut stmt) = conn.prepare("SELECT id, COALESCE(product_id,0), COALESCE(variant_id,0), description, qty, unit_price, unit_cost, discount, total FROM sale_items WHERE sale_id=? ORDER BY id") {
        if let Ok(rows) = stmt.query_map(params![sid], |r| {
            Ok(json!({
                "id": r.get::<_, i64>(0)?, "product_id": r.get::<_, i64>(1)?, "variant_id": r.get::<_, i64>(2)?,
                "description": r.get::<_, String>(3)?, "qty": r.get::<_, f64>(4)?, "unit_price": r.get::<_, f64>(5)?,
                "unit_cost": r.get::<_, f64>(6)?, "discount": r.get::<_, f64>(7)?, "total": r.get::<_, f64>(8)?
            }))
        }) {
            for row in rows.flatten() {
                items.push(row);
            }
        }
    }
    s["items"] = Value::Array(items);
    let doc_type = s.get("doc_type").and_then(|x| x.as_str()).unwrap_or("");
    let credit = s.get("credit").and_then(|x| x.as_f64()).unwrap_or(0.0);
    if doc_type == "invoice" && credit > 0.0 {
        let mut inst: Vec<Value> = Vec::new();
        if let Ok(mut stmt) = conn.prepare("SELECT id, customer_id, COALESCE(sale_id,0), due_date, amount, paid_amount, status, COALESCE(note,'') FROM installments WHERE sale_id=? ORDER BY due_date, id") {
            if let Ok(rows) = stmt.query_map(params![sid], |r| {
                Ok(json!({
                    "id": r.get::<_, i64>(0)?, "customer_id": r.get::<_, i64>(1)?, "sale_id": r.get::<_, i64>(2)?,
                    "sale_number": "", "customer_name": "", "due_date": r.get::<_, String>(3)?,
                    "amount": r.get::<_, f64>(4)?, "paid_amount": r.get::<_, f64>(5)?,
                    "status": r.get::<_, String>(6)?, "note": r.get::<_, String>(7)?
                }))
            }) {
                for row in rows.flatten() {
                    inst.push(row);
                }
            }
        }
        if !inst.is_empty() {
            s["installments"] = Value::Array(inst);
        }
    }
}

pub fn sale_detail(conn: &Connection, id: i64) -> AResult<Value> {
    let mut s = conn
        .query_row(&format!("{} WHERE s.id=?", SALE_SELECT), params![id], scan_sale)
        .optional()?
        .ok_or_else(|| not_found("فاکتور پیدا نشد"))?;
    fill_sale_details(conn, &mut s);
    Ok(s)
}

fn default_warehouse(tx: &Connection) -> i64 {
    tx.query_row("SELECT id FROM warehouses ORDER BY is_default DESC, id ASC LIMIT 1", [], |r| r.get(0)).unwrap_or(0)
}

fn warehouse_exists(tx: &Connection, id: i64) -> bool {
    tx.query_row("SELECT COUNT(*) FROM warehouses WHERE id=?", params![id], |r| r.get::<_, i64>(0)).unwrap_or(0) > 0
}

fn verify_manager(tx: &Connection, username: &str, password: &str) -> bool {
    if username.is_empty() || password.is_empty() {
        return false;
    }
    let hash: Option<String> = tx
        .query_row("SELECT password_hash FROM users WHERE username=? AND role='admin' AND active=1", params![username], |r| r.get(0))
        .optional()
        .ok()
        .flatten();
    match hash {
        Some(h) => check_password(&h, password),
        None => false,
    }
}

fn variant_name(tx: &Connection, variant_id: i64, product_id: i64) -> String {
    if variant_id <= 0 {
        return String::new();
    }
    tx.query_row("SELECT name FROM variants WHERE id=? AND product_id=?", params![variant_id, product_id], |r| r.get(0)).unwrap_or_default()
}

struct CalcItem {
    product: Value,
    product_id: i64,
    variant_id: i64,
    qty: f64,
    unit_price: f64,
    discount: f64,
    line_total: f64,
    unit_cost: f64,
    serials: Vec<String>,
}

pub fn create_sale(app: &App, tx: &Connection, input: &Value, user: &User, shift_id: i64) -> AResult<i64> {
    let mut doc_type = jstr(input, "doc_type");
    if doc_type.is_empty() {
        doc_type = "invoice".into();
    }
    if !contains_str(&["invoice", "proforma", "return"], &doc_type) {
        return Err(bad_req("نوع سند فروش نامعتبر است"));
    }
    let mut series = jstr(input, "series");
    if series.is_empty() {
        series = "official".into();
    }
    if !contains_str(&["official", "unofficial"], &series) {
        return Err(bad_req("سری فاکتور نامعتبر است"));
    }
    if doc_type == "proforma" {
        series = "unofficial".into();
    }
    let date_in = jstr(input, "date");
    let date = if date_in.is_empty() { today_jalali() } else { date_in };
    let date = normalize_jalali(&date).map_err(|_| bad_req("تاریخ سند نامعتبر است"))?;
    let items_in = jarr(input, "items");
    if items_in.is_empty() {
        return Err(bad_req("حداقل یک قلم کالا یا خدمت اضافه کنید"));
    }
    let mut wh_id = ji(input, "warehouse_id");
    if wh_id == 0 {
        wh_id = default_warehouse(tx);
    }
    if wh_id == 0 || !warehouse_exists(tx, wh_id) {
        return Err(bad_req("انبار انتخاب‌شده معتبر نیست"));
    }
    let customer_id = ji(input, "customer_id");
    if customer_id > 0 {
        let n: i64 = tx.query_row("SELECT COUNT(*) FROM customers WHERE id=?", params![customer_id], |r| r.get(0)).unwrap_or(0);
        if n == 0 {
            return Err(bad_req("مشتری انتخاب‌شده پیدا نشد"));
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

    let mut items: Vec<CalcItem> = Vec::new();
    let mut subtotal = 0.0;
    let mut line_discounts = 0.0;
    let mut goods_gross = 0.0;
    let mut services_gross = 0.0;
    let mut cogs = 0.0;
    for it in items_in {
        let product_id = ji(it, "product_id");
        let qty = jf(it, "qty");
        let unit_price = jf(it, "unit_price");
        let line_disc_in = jf(it, "discount");
        let variant_id = ji(it, "variant_id");
        if product_id <= 0 {
            return Err(bad_req("کالای انتخاب‌شده معتبر نیست"));
        }
        if qty <= 0.0 {
            return Err(bad_req("تعداد باید بزرگ‌تر از صفر باشد"));
        }
        if unit_price < 0.0 {
            return Err(bad_req("قیمت واحد نمی‌تواند منفی باشد"));
        }
        let p = tx
            .query_row(&format!("{} WHERE p.id=?", PRODUCT_SELECT), params![product_id], scan_product)
            .optional()?
            .ok_or_else(|| bad_req("کالای انتخاب‌شده پیدا نشد"))?;
        let p_name = p.get("name").and_then(|x| x.as_str()).unwrap_or("").to_string();
        let p_active = p.get("active").and_then(|x| x.as_bool()).unwrap_or(true);
        let p_kind = p.get("kind").and_then(|x| x.as_str()).unwrap_or("").to_string();
        let p_cost = p.get("cost").and_then(|x| x.as_f64()).unwrap_or(0.0);
        let p_track_serial = p.get("track_serial").and_then(|x| x.as_bool()).unwrap_or(false);
        if !p_active && doc_type != "return" {
            return Err(bad_req(format!("کالای «{}» غیرفعال است", p_name)));
        }
        let line_gross = round2(qty * unit_price);
        if line_disc_in < 0.0 || line_disc_in > line_gross + 0.01 {
            return Err(bad_req(format!("تخفیف ردیف «{}» نامعتبر است", p_name)));
        }
        let line_disc = round2(line_disc_in);
        let line_total = round2(line_gross - line_disc);
        let unit_cost = p_cost;
        let mut serials: Vec<String> = Vec::new();
        if p_kind == "goods" {
            if doc_type == "invoice" && !allow_neg && stock_at(tx, product_id, wh_id) < qty {
                return Err(bad_req(format!("موجودی کالای «{}» کافی نیست", p_name)));
            }
            if p_track_serial && doc_type == "invoice" {
                let raw_serials = jstr_vec(it, "serials");
                if raw_serials.len() != qty as usize {
                    return Err(bad_req(format!(
                        "برای کالای «{}» باید {} شماره سریال انتخاب شود",
                        p_name, qty as i64
                    )));
                }
                for s in raw_serials {
                    let s = s.trim().to_string();
                    if s.is_empty() {
                        return Err(bad_req("شماره سریال خالی است"));
                    }
                    let st: Option<String> = tx
                        .query_row("SELECT status FROM serials WHERE product_id=? AND serial=?", params![product_id, s], |r| r.get(0))
                        .optional()?;
                    let Some(st) = st else {
                        return Err(bad_req(format!("سریال «{}» برای کالای «{}» ثبت نشده است", s, p_name)));
                    };
                    if st != "in_stock" {
                        return Err(bad_req(format!("سریال «{}» در انبار موجود نیست", s)));
                    }
                    serials.push(s);
                }
            }
            if doc_type == "return" {
                for s in jstr_vec(it, "serials") {
                    let s = s.trim().to_string();
                    if !s.is_empty() {
                        serials.push(s);
                    }
                }
            }
            if doc_type == "invoice" || doc_type == "return" {
                cogs += unit_cost * qty;
                goods_gross += line_gross;
            }
        } else {
            services_gross += line_gross;
        }
        line_discounts += line_disc;
        subtotal += line_total;
        items.push(CalcItem { product: p, product_id, variant_id, qty, unit_price, discount: line_disc_in, line_total, unit_cost, serials });
    }
    let subtotal = round2(subtotal);
    let line_discounts = round2(line_discounts);
    if discount_in > subtotal + 0.01 {
        return Err(bad_req("تخفیف کل فاکتور بیشتر از جمع اقلام است"));
    }
    let invoice_discount = round2(discount_in);
    let taxable = round2(subtotal - invoice_discount);
    let tax = if doc_type == "proforma" { 0.0 } else { round2(taxable * tax_rate / 100.0) };
    let total = round2(taxable + tax);
    let cogs = round2(cogs);

    let total_discount = round2(line_discounts + invoice_discount);
    let mut price_changed = false;
    for ci in &items {
        let retail = ci.product.get("price_retail").and_then(|x| x.as_f64()).unwrap_or(0.0);
        if ci.unit_price != retail {
            price_changed = true;
            break;
        }
    }
    if user.role == "cashier" && doc_type != "proforma" {
        let limit_pct = app.setting_float_tx(tx, "discount_limit", 10.0);
        let gross_all = goods_gross + services_gross;
        let disc_pct = if gross_all > 0.0 { total_discount / gross_all * 100.0 } else { 0.0 };
        if disc_pct > limit_pct + 0.0001 || price_changed {
            let mgr_user = jstr(input, "manager_username");
            let mgr_pass = jstr(input, "manager_password");
            if !verify_manager(tx, &mgr_user, &mgr_pass) {
                if price_changed && disc_pct > limit_pct + 0.0001 {
                    return Err(errf(403, "MANAGER_APPROVAL", "تغییر قیمت و تخفیف بیش از سقف نیاز به تأیید مدیر دارد"));
                }
                if price_changed {
                    return Err(errf(403, "MANAGER_APPROVAL", "تغییر قیمت کالا نیاز به تأیید مدیر دارد"));
                }
                return Err(errf(403, "MANAGER_APPROVAL", "تخفیف بیش از سقف مجاز فروشنده نیاز به تأیید مدیر دارد"));
            }
        }
    }

    let mut paid_cash = round2(paid_cash_in);
    let mut paid_card = round2(paid_card_in);
    let paid = round2(paid_cash + paid_card);
    let credit;
    if doc_type == "proforma" {
        if paid > 0.0 {
            return Err(bad_req("پیش‌فاکتور پرداخت ندارد"));
        }
        paid_cash = 0.0;
        paid_card = 0.0;
        credit = 0.0;
    } else {
        if paid > total + 0.01 {
            return Err(bad_req("مبلغ پرداختی بیشتر از مبلغ فاکتور است"));
        }
        credit = round2(total - paid);
        if credit > 0.0 && customer_id == 0 {
            return Err(bad_req("برای فروش نسیه یا برگشت وجه نقدی‌نشده، مشتری را انتخاب کنید"));
        }
    }
    let installments_in = jarr(input, "installments");
    if !installments_in.is_empty() {
        if doc_type != "invoice" || credit <= 0.0 {
            return Err(bad_req("اقساط فقط برای فاکتور فروش نسیه قابل تعریف است"));
        }
        let mut sum = 0.0;
        for inst in installments_in {
            let amt = jf(inst, "amount");
            if amt <= 0.0 {
                return Err(bad_req("مبلغ قسط باید بزرگ‌تر از صفر باشد"));
            }
            if normalize_jalali(&jstr(inst, "due_date")).is_err() {
                return Err(bad_req("تاریخ سررسید قسط نامعتبر است"));
            }
            sum += amt;
        }
        if (round2(sum) - credit).abs() > 0.01 {
            return Err(bad_req("جمع اقساط باید برابر مبلغ نسیه فاکتور باشد"));
        }
    }

    let prefix_key = match doc_type.as_str() {
        "proforma" => "proforma_prefix",
        "return" => "return_prefix",
        _ => {
            if series == "official" {
                "invoice_official_prefix"
            } else {
                "invoice_unofficial_prefix"
            }
        }
    };
    let counter_key = format!("sale:{}:{}", doc_type, series);
    let num = app.next_counter(tx, &counter_key)?;
    let number = format!("{}{}", app.get_setting_tx(tx, prefix_key), pad_number(num, 6));
    let status = if doc_type == "proforma" { "proforma" } else { "confirmed" };
    let note = jstr(input, "note").trim().to_string();
    let shift_arg = if shift_id > 0 { Some(shift_id) } else { None };
    tx.execute(
        "INSERT INTO sales(number,series,doc_type,date,customer_id,warehouse_id,subtotal,discount,tax_rate,tax,total,paid_cash,paid_card,credit,status,note,user_id,shift_id,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
        params![number, series, doc_type, date, null_id(customer_id), wh_id, subtotal, invoice_discount, tax_rate, tax, total, paid_cash, paid_card, credit, status, note, user.id, shift_arg, now_unix()],
    )?;
    let sale_id = tx.last_insert_rowid();

    for ci in &items {
        let mut desc = ci.product.get("name").and_then(|x| x.as_str()).unwrap_or("").to_string();
        let vn = variant_name(tx, ci.variant_id, ci.product_id);
        if !vn.is_empty() {
            desc = format!("{} - {}", desc, vn);
        }
        tx.execute(
            "INSERT INTO sale_items(sale_id,product_id,variant_id,description,qty,unit_price,unit_cost,discount,total) VALUES(?,?,?,?,?,?,?,?,?)",
            params![sale_id, ci.product_id, null_id(ci.variant_id), desc, ci.qty, ci.unit_price, ci.unit_cost, round2(ci.discount), ci.line_total],
        )?;
    }
    if doc_type == "proforma" {
        return Ok(sale_id);
    }

    for ci in &items {
        let kind = ci.product.get("kind").and_then(|x| x.as_str()).unwrap_or("");
        if kind != "goods" {
            continue;
        }
        let pname = ci.product.get("name").and_then(|x| x.as_str()).unwrap_or("");
        if doc_type == "invoice" {
            if !allow_neg && stock_at(tx, ci.product_id, wh_id) < ci.qty {
                return Err(bad_req(format!("موجودی کالای «{}» کافی نیست", pname)));
            }
            add_stock_move(tx, ci.product_id, wh_id, -ci.qty, ci.unit_cost, &date, "sale", sale_id, &format!("فاکتور {}", number))?;
            for s in &ci.serials {
                tx.execute("UPDATE serials SET status='sold', sale_id=? WHERE product_id=? AND serial=?", params![sale_id, ci.product_id, s])?;
            }
        } else {
            add_stock_move(tx, ci.product_id, wh_id, ci.qty, ci.unit_cost, &date, "sale_return", sale_id, &format!("برگشت از فروش {}", number))?;
            for s in &ci.serials {
                tx.execute("UPDATE serials SET status='in_stock', sale_id=NULL WHERE product_id=? AND serial=?", params![ci.product_id, s])?;
            }
        }
    }

    let cash_acc = app.map_account(tx, "cash")?;
    let bank_acc = app.map_account(tx, "bank")?;
    let ar_acc = app.map_account(tx, "ar")?;
    let disc_acc = app.map_account(tx, "sales_discount")?;
    let goods_acc = app.map_account(tx, "sales_goods")?;
    let serv_acc = app.map_account(tx, "sales_services")?;
    let vat_acc = app.map_account(tx, "vat")?;
    let inv_acc = app.map_account(tx, "inventory")?;
    let cogs_acc = app.map_account(tx, "cogs")?;
    let lines: Vec<JLine>;
    let ledger_desc: String;
    if doc_type == "invoice" {
        ledger_desc = format!("فاکتور فروش {}", number);
        lines = vec![
            JLine::new(cash_acc, paid_cash, 0.0, format!("دریافت نقدی {}", number)),
            JLine::new(bank_acc, paid_card, 0.0, format!("دریافت کارتی {}", number)),
            JLine::new(ar_acc, credit, 0.0, format!("نسیه {}", number)),
            JLine::new(disc_acc, total_discount, 0.0, format!("تخفیف {}", number)),
            JLine::new(goods_acc, 0.0, round2(goods_gross), format!("فروش کالا {}", number)),
            JLine::new(serv_acc, 0.0, round2(services_gross), format!("فروش خدمات {}", number)),
            JLine::new(vat_acc, 0.0, tax, format!("مالیات {}", number)),
        ];
        if credit > 0.0 && customer_id > 0 {
            add_party_ledger(tx, "customer", customer_id, &date, "sale", sale_id, credit, 0.0, &ledger_desc)?;
        }
    } else {
        ledger_desc = format!("برگشت از فروش {}", number);
        lines = vec![
            JLine::new(goods_acc, round2(goods_gross), 0.0, format!("برگشت کالا {}", number)),
            JLine::new(serv_acc, round2(services_gross), 0.0, format!("برگشت خدمات {}", number)),
            JLine::new(vat_acc, tax, 0.0, format!("برگشت مالیات {}", number)),
            JLine::new(cash_acc, 0.0, paid_cash, format!("برگشت وجه نقدی {}", number)),
            JLine::new(bank_acc, 0.0, paid_card, format!("برگشت وجه کارتی {}", number)),
            JLine::new(ar_acc, 0.0, credit, format!("بستانکار مشتری {}", number)),
            JLine::new(disc_acc, 0.0, total_discount, format!("برگشت تخفیف {}", number)),
        ];
        if credit > 0.0 && customer_id > 0 {
            add_party_ledger(tx, "customer", customer_id, &date, "sale_return", sale_id, 0.0, credit, &ledger_desc)?;
        }
    }
    post_journal(app, tx, &date, &ledger_desc, "sale", sale_id, "sale", user.id, &lines)?;
    if cogs > 0.0 {
        let cl = if doc_type == "invoice" {
            vec![
                JLine::new(cogs_acc, cogs, 0.0, format!("بهای تمام‌شده {}", number)),
                JLine::new(inv_acc, 0.0, cogs, format!("کاهش موجودی {}", number)),
            ]
        } else {
            vec![
                JLine::new(inv_acc, cogs, 0.0, format!("افزایش موجودی {}", number)),
                JLine::new(cogs_acc, 0.0, cogs, format!("برگشت بهای تمام‌شده {}", number)),
            ]
        };
        post_journal(app, tx, &date, &format!("بهای تمام‌شده {}", number), "sale", sale_id, "sale", user.id, &cl)?;
    }
    for inst in installments_in {
        let dd = normalize_jalali(&jstr(inst, "due_date")).unwrap_or_default();
        tx.execute(
            "INSERT INTO installments(customer_id, sale_id, due_date, amount, paid_amount, status, created_at) VALUES(?,?,?,?,0,'pending',?)",
            params![customer_id, sale_id, dd, round2(jf(inst, "amount")), now_unix()],
        )?;
    }
    Ok(sale_id)
}

fn handle_create_sale(app: &App, req: &Req) -> AResult<Out> {
    let input = req.json()?;
    let user = req.user().clone();
    let mut shift_id = 0i64;
    let open_shift: Option<i64> = app
        .lock_conn()
        .query_row("SELECT id FROM shifts WHERE user_id=? AND status='open' ORDER BY id DESC LIMIT 1", params![user.id], |r| r.get(0))
        .optional()?;
    if app.get_setting("require_shift") == "1" {
        match open_shift {
            Some(id) => shift_id = id,
            None => {
                let dt = jstr(&input, "doc_type");
                if dt.is_empty() || dt == "invoice" {
                    return Err(errf(400, "NO_SHIFT", "برای ثبت فروش ابتدا صندوق (شیفت) را باز کنید"));
                }
            }
        }
    } else if let Some(id) = open_shift {
        shift_id = id;
    }
    let mut sale_id = 0i64;
    app.with_tx(|tx| {
        sale_id = create_sale(app, tx, &input, &user, shift_id)?;
        Ok(())
    })?;
    app.audit(user.id, "create_sale", "sale", sale_id, &jstr(&input, "doc_type"));
    let detail = sale_detail(&app.lock_conn(), sale_id)?;
    created(detail)
}

fn handle_list_sales(app: &App, req: &Req) -> AResult<Out> {
    let from = req.q("from");
    let to = req.q("to");
    let doc_type = req.q("doc_type");
    let status = req.q("status");
    let q = req.q("q");
    let customer = req.q_int("customer_id", 0);
    let limit = req.q_int("limit", 300);
    let mut where_parts: Vec<&str> = vec!["1=1"];
    let mut args: Vec<SqlValue> = Vec::new();
    if !from.is_empty() {
        where_parts.push("s.date >= ?");
        args.push(SqlValue::Text(from));
    }
    if !to.is_empty() {
        where_parts.push("s.date <= ?");
        args.push(SqlValue::Text(to));
    }
    if !doc_type.is_empty() {
        where_parts.push("s.doc_type = ?");
        args.push(SqlValue::Text(doc_type));
    }
    if !status.is_empty() {
        where_parts.push("s.status = ?");
        args.push(SqlValue::Text(status));
    }
    if !q.is_empty() {
        where_parts.push("(s.number LIKE ? OR COALESCE(c.name,'') LIKE ? OR COALESCE(s.note,'') LIKE ?)");
        let like = format!("%{}%", q);
        args.push(SqlValue::Text(like.clone()));
        args.push(SqlValue::Text(like.clone()));
        args.push(SqlValue::Text(like));
    }
    if customer > 0 {
        where_parts.push("s.customer_id = ?");
        args.push(SqlValue::Integer(customer));
    }
    args.push(SqlValue::Integer(limit));
    let sql = format!("{} WHERE {} ORDER BY s.date DESC, s.id DESC LIMIT ?", SALE_SELECT, where_parts.join(" AND "));
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(&sql)?;
    let rows = stmt.query_map(params_from_iter(args.iter()), |r| scan_sale(r))?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn handle_get_sale(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    ok(sale_detail(&app.lock_conn(), id)?)
}

fn handle_void_sale(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let v = req.json().unwrap_or(Value::Null);
    let reason = jstr(&v, "reason").trim().to_string();
    let user = req.user().clone();
    app.with_tx(|tx| {
        let row: Option<(String, String, String, String, Option<i64>, Option<i64>, f64)> = tx
            .query_row(
                "SELECT number, doc_type, date, status, customer_id, warehouse_id, credit FROM sales WHERE id=?",
                params![id],
                |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?, r.get(6)?)),
            )
            .optional()?;
        let Some((number, doc_type, _date, status, customer_id, warehouse_id, credit)) = row else {
            return Err(not_found("فاکتور پیدا نشد"));
        };
        if status == "voided" {
            return Err(bad_req("این سند قبلاً ابطال شده است"));
        }
        if status == "proforma" {
            tx.execute("UPDATE sales SET status='voided', voided_by=?, voided_at=?, void_reason=? WHERE id=?", params![user.id, now_unix(), reason, id])?;
            return Ok(());
        }
        let paid_count: i64 = tx.query_row("SELECT COUNT(*) FROM installments WHERE sale_id=? AND paid_amount>0", params![id], |r| r.get(0)).unwrap_or(0);
        if paid_count > 0 {
            return Err(bad_req("برای این فاکتور قسط پرداخت شده است؛ ابتدا اقساط را اصلاح کنید"));
        }
        let wh_id = warehouse_id.unwrap_or(0);
        let mut stmt = tx.prepare("SELECT COALESCE(product_id,0), description, qty, unit_cost FROM sale_items WHERE sale_id=? ORDER BY id")?;
        let rows = stmt.query_map(params![id], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, String>(1)?, r.get::<_, f64>(2)?, r.get::<_, f64>(3)?)))?;
        let mut items = Vec::new();
        for row in rows {
            items.push(row?);
        }
        drop(stmt);
        let today = today_jalali();
        if doc_type == "invoice" {
            for (pid, _desc, qty, cost) in &items {
                let kind: String = tx.query_row("SELECT kind FROM products WHERE id=?", params![pid], |r| r.get(0)).unwrap_or_default();
                if kind == "goods" {
                    add_stock_move(tx, *pid, wh_id, *qty, *cost, &today, "sale_void", id, &format!("ابطال فاکتور {}", number))?;
                }
            }
            tx.execute("UPDATE serials SET status='in_stock', sale_id=NULL WHERE sale_id=?", params![id])?;
            post_reverse(app, tx, "sale", id, &today, &format!("ابطال فاکتور فروش {}", number), "sale_void", user.id)?;
            if credit > 0.0 {
                if let Some(cid) = customer_id {
                    add_party_ledger(tx, "customer", cid, &today, "sale_void", id, 0.0, credit, &format!("ابطال فاکتور {}", number))?;
                }
            }
            tx.execute("DELETE FROM installments WHERE sale_id=?", params![id])?;
        } else {
            let allow_neg = app.get_setting_tx(tx, "allow_negative_stock") == "1";
            for (pid, desc, qty, cost) in &items {
                let kind: String = tx.query_row("SELECT kind FROM products WHERE id=?", params![pid], |r| r.get(0)).unwrap_or_default();
                if kind == "goods" {
                    if !allow_neg && stock_at(tx, *pid, wh_id) < *qty {
                        return Err(bad_req(format!("ابطال برگشت ممکن نیست چون موجودی کالای «{}» کافی نیست", desc)));
                    }
                    add_stock_move(tx, *pid, wh_id, -*qty, *cost, &today, "sale_return_void", id, &format!("ابطال برگشت از فروش {}", number))?;
                }
            }
            post_reverse(app, tx, "sale", id, &today, &format!("ابطال برگشت از فروش {}", number), "sale_void", user.id)?;
            if credit > 0.0 {
                if let Some(cid) = customer_id {
                    add_party_ledger(tx, "customer", cid, &today, "sale_return_void", id, credit, 0.0, &format!("ابطال برگشت از فروش {}", number))?;
                }
            }
        }
        tx.execute("UPDATE sales SET status='voided', voided_by=?, voided_at=?, void_reason=? WHERE id=?", params![user.id, now_unix(), reason, id])?;
        Ok(())
    })?;
    app.audit(user.id, "void_sale", "sale", id, &reason);
    ok(sale_detail(&app.lock_conn(), id)?)
}

pub fn routes() -> Vec<Route> {
    vec![
        Route::get("/api/sales", handle_list_sales, ALL),
        Route::get("/api/sales/{id}", handle_get_sale, ALL),
        Route::post("/api/sales", handle_create_sale, POS),
        Route::post("/api/sales/{id}/void", handle_void_sale, POS),
    ]
}

