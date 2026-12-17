use rusqlite::types::Value as SqlValue;
use rusqlite::{params, params_from_iter, Connection, OptionalExtension};
use serde_json::{json, Value};

use crate::app::{now_unix, App};
use crate::util::{bad_req, created, errf, jarr, jf, ji, jopt_bool, jstr, jstr_vec, not_found, null_id, null_str, ok, round2, AResult, Out, Req, Route};

const ALL: &[&str] = &["admin", "cashier", "warehouse", "accountant"];
const ADMIN: &[&str] = &["admin"];
const WH: &[&str] = &["admin", "warehouse"];
const FRONT: &[&str] = &["admin", "cashier", "accountant"];

pub const PRODUCT_SELECT: &str = "SELECT p.id, COALESCE(p.barcode,''), p.name, COALESCE(p.category_id,0), COALESCE(c.name,''), p.unit, p.kind, p.price_retail, p.price_wholesale, p.cost, p.min_stock, p.track_serial, p.active, COALESCE((SELECT SUM(m.qty) FROM stock_moves m WHERE m.product_id=p.id),0) AS stock, (SELECT COUNT(*) FROM variants v WHERE v.product_id=p.id) AS vcount FROM products p LEFT JOIN categories c ON c.id=p.category_id";

pub fn scan_product(row: &rusqlite::Row) -> rusqlite::Result<Value> {
    let id: i64 = row.get(0)?;
    let barcode: String = row.get(1)?;
    let name: String = row.get(2)?;
    let category_id: i64 = row.get(3)?;
    let category_name: String = row.get(4)?;
    let unit: String = row.get(5)?;
    let kind: String = row.get(6)?;
    let price_retail: f64 = row.get(7)?;
    let price_wholesale: f64 = row.get(8)?;
    let cost: f64 = row.get(9)?;
    let min_stock: f64 = row.get(10)?;
    let ts: i64 = row.get(11)?;
    let active: i64 = row.get(12)?;
    let stock: f64 = row.get(13)?;
    let vcount: i64 = row.get(14)?;
    Ok(json!({
        "id": id, "barcode": barcode, "name": name, "category_id": category_id, "category_name": category_name,
        "unit": unit, "kind": kind, "price_retail": price_retail, "price_wholesale": price_wholesale,
        "cost": cost, "min_stock": min_stock, "track_serial": ts == 1, "active": active == 1,
        "stock": round2(stock), "has_variants": vcount > 0
    }))
}

pub fn load_product_details(conn: &Connection, p: &mut Value) {
    let pid = p.get("id").and_then(|x| x.as_i64()).unwrap_or(0);
    let mut variants: Vec<Value> = Vec::new();
    if let Ok(mut stmt) = conn.prepare("SELECT id, product_id, name, COALESCE(barcode,''), price_retail, price_wholesale FROM variants WHERE product_id=? ORDER BY id") {
        if let Ok(rows) = stmt.query_map(params![pid], |r| {
            Ok(json!({"id": r.get::<_, i64>(0)?, "product_id": r.get::<_, i64>(1)?, "name": r.get::<_, String>(2)?, "barcode": r.get::<_, String>(3)?, "price_retail": r.get::<_, f64>(4)?, "price_wholesale": r.get::<_, f64>(5)?}))
        }) {
            for row in rows.flatten() {
                variants.push(row);
            }
        }
    }
    let mut serials: Vec<Value> = Vec::new();
    if let Ok(mut stmt) = conn.prepare("SELECT serial FROM serials WHERE product_id=? ORDER BY id") {
        if let Ok(rows) = stmt.query_map(params![pid], |r| r.get::<_, String>(0)) {
            for row in rows.flatten() {
                serials.push(Value::String(row));
            }
        }
    }
    if !variants.is_empty() {
        p["variants"] = Value::Array(variants);
    }
    if !serials.is_empty() {
        p["serials"] = Value::Array(serials);
    }
}

fn product_values(p: &Value, include_id: bool) -> Vec<SqlValue> {
    let _ = include_id;
    vec![
        match null_str(&jstr(p, "barcode")) { Some(s) => SqlValue::Text(s), None => SqlValue::Null },
        SqlValue::Text(jstr(p, "name")),
        match null_id(ji(p, "category_id")) { Some(i) => SqlValue::Integer(i), None => SqlValue::Null },
        SqlValue::Text(jstr(p, "unit")),
        SqlValue::Text(jstr(p, "kind")),
        SqlValue::Real(jf(p, "price_retail")),
        SqlValue::Real(jf(p, "price_wholesale")),
        SqlValue::Real(jf(p, "min_stock")),
        SqlValue::Integer(if crate::util::jbool(p, "track_serial") { 1 } else { 0 }),
    ]
}

fn handle_list_categories(app: &App, _req: &Req) -> AResult<Out> {
    let conn = app.lock_conn();
    let mut stmt = conn.prepare("SELECT id, name, COALESCE(parent_id,0) FROM categories ORDER BY name")?;
    let rows = stmt.query_map([], |r| Ok(json!({"id": r.get::<_, i64>(0)?, "name": r.get::<_, String>(1)?, "parent_id": r.get::<_, i64>(2)?})))?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn handle_save_category(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let id = ji(&v, "id");
    let name = jstr(&v, "name").trim().to_string();
    let parent_id = ji(&v, "parent_id");
    if name.is_empty() {
        return Err(bad_req("نام گروه الزامی است"));
    }
    if parent_id > 0 && parent_id == id {
        return Err(bad_req("گروه نمی‌تواند والد خودش باشد"));
    }
    let conn = app.lock_conn();
    if id > 0 {
        conn.execute("UPDATE categories SET name=?, parent_id=? WHERE id=?", params![name, null_id(parent_id), id])?;
        return ok(json!({"id": id}));
    }
    conn.execute("INSERT INTO categories(name, parent_id) VALUES(?,?)", params![name, null_id(parent_id)])?;
    let new_id = conn.last_insert_rowid();
    created(json!({"id": new_id}))
}

fn handle_delete_category(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let conn = app.lock_conn();
    let children: i64 = conn.query_row("SELECT COUNT(*) FROM categories WHERE parent_id=?", params![id], |r| r.get(0)).unwrap_or(0);
    let products: i64 = conn.query_row("SELECT COUNT(*) FROM products WHERE category_id=?", params![id], |r| r.get(0)).unwrap_or(0);
    if children > 0 {
        return Err(bad_req("ابتدا زیرگروه‌ها را حذف یا جابه‌جا کنید"));
    }
    if products > 0 {
        return Err(bad_req("این گروه کالا دارد و حذف نمی‌شود"));
    }
    conn.execute("DELETE FROM categories WHERE id=?", params![id])?;
    ok(json!({"ok": true}))
}

fn handle_list_products(app: &App, req: &Req) -> AResult<Out> {
    let q = req.q("q");
    let cat = req.q_int("category", 0);
    let limit = req.q_int("limit", 500);
    let include_inactive = req.q("all") == "1";
    let mut where_parts: Vec<String> = vec!["1=1".into()];
    let mut args: Vec<SqlValue> = Vec::new();
    if !q.is_empty() {
        where_parts.push("(p.name LIKE ? OR COALESCE(p.barcode,'') LIKE ?)".into());
        args.push(SqlValue::Text(format!("%{}%", q)));
        args.push(SqlValue::Text(format!("%{}%", q)));
    }
    if cat > 0 {
        where_parts.push("(p.category_id = ? OR p.category_id IN (SELECT id FROM categories WHERE parent_id=?))".into());
        args.push(SqlValue::Integer(cat));
        args.push(SqlValue::Integer(cat));
    }
    if !include_inactive {
        where_parts.push("p.active=1".into());
    }
    args.push(SqlValue::Integer(limit));
    let sql = format!("{} WHERE {} ORDER BY p.name LIMIT ?", PRODUCT_SELECT, where_parts.join(" AND "));
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(&sql)?;
    let rows = stmt.query_map(params_from_iter(args.iter()), |r| scan_product(r))?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn handle_get_product(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let conn = app.lock_conn();
    let p = conn
        .query_row(&format!("{} WHERE p.id=?", PRODUCT_SELECT), params![id], scan_product)
        .optional()?;
    let Some(mut p) = p else { return Err(not_found("کالا پیدا نشد")) };
    load_product_details(&conn, &mut p);
    ok(p)
}

fn handle_product_by_barcode(app: &App, req: &Req) -> AResult<Out> {
    let code = req.param("code").trim().to_string();
    if code.is_empty() {
        return Err(not_found("بارکد خالی است"));
    }
    let conn = app.lock_conn();
    if let Some(mut p) = conn
        .query_row(&format!("{} WHERE p.barcode=? AND p.active=1", PRODUCT_SELECT), params![code], scan_product)
        .optional()?
    {
        load_product_details(&conn, &mut p);
        return ok(p);
    }
    let vid_pid: Option<(i64, i64)> = conn
        .query_row(
            "SELECT v.id, v.product_id FROM variants v JOIN products p ON p.id=v.product_id WHERE v.barcode=? AND p.active=1",
            params![code],
            |r| Ok((r.get(0)?, r.get(1)?)),
        )
        .optional()?;
    let Some((vid, pid)) = vid_pid else { return Err(not_found("کالایی با این بارکد پیدا نشد")) };
    let mut p = conn
        .query_row(&format!("{} WHERE p.id=?", PRODUCT_SELECT), params![pid], scan_product)
        .optional()?
        .ok_or_else(|| not_found("کالایی با این بارکد پیدا نشد"))?;
    load_product_details(&conn, &mut p);
    ok(json!({"product": p, "variant_id": vid}))
}

#[derive(Clone)]
struct VariantIn {
    id: i64,
    name: String,
    barcode: String,
    price_retail: f64,
    price_wholesale: f64,
}

fn parse_variants(raw: &[Value]) -> AResult<Vec<VariantIn>> {
    let mut out = Vec::new();
    for m in raw {
        if !m.is_object() {
            return Err(bad_req("داده تنوع کالا نامعتبر است"));
        }
        let name = jstr(m, "name").trim().to_string();
        let barcode = jstr(m, "barcode").trim().to_string();
        if name.is_empty() {
            return Err(bad_req("نام تنوع کالا الزامی است"));
        }
        out.push(VariantIn { id: ji(m, "id"), name, barcode, price_retail: jf(m, "price_retail"), price_wholesale: jf(m, "price_wholesale") });
    }
    Ok(out)
}

fn save_variants(tx: &Connection, product_id: i64, variants: &[VariantIn]) -> AResult<()> {
    for v in variants {
        if v.id > 0 {
            tx.execute(
                "UPDATE variants SET name=?, barcode=?, price_retail=?, price_wholesale=? WHERE id=? AND product_id=?",
                params![v.name, null_str(&v.barcode), v.price_retail, v.price_wholesale, v.id, product_id],
            )?;
        } else {
            tx.execute(
                "INSERT INTO variants(product_id,name,barcode,price_retail,price_wholesale) VALUES(?,?,?,?,?)",
                params![product_id, v.name, null_str(&v.barcode), v.price_retail, v.price_wholesale],
            )?;
        }
    }
    Ok(())
}

fn handle_create_product(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let name = jstr(&v, "name").trim().to_string();
    let barcode = jstr(&v, "barcode").trim().to_string();
    let mut unit = jstr(&v, "unit").trim().to_string();
    let mut kind = jstr(&v, "kind");
    if name.is_empty() {
        return Err(bad_req("نام کالا الزامی است"));
    }
    if unit.is_empty() {
        unit = "عدد".into();
    }
    if kind.is_empty() {
        kind = "goods".into();
    }
    if kind != "goods" && kind != "service" {
        return Err(bad_req("نوع کالا نامعتبر است"));
    }
    let price_retail = jf(&v, "price_retail");
    let price_wholesale = jf(&v, "price_wholesale");
    let min_stock = jf(&v, "min_stock");
    if price_retail < 0.0 || price_wholesale < 0.0 || min_stock < 0.0 {
        return Err(bad_req("قیمت‌ها و حداقل موجودی نمی‌توانند منفی باشند"));
    }
    let variants = parse_variants(jarr(&v, "variants"))?;
    let ts = if crate::util::jbool(&v, "track_serial") { 1 } else { 0 };
    let category_id = ji(&v, "category_id");
    let mut new_id = 0i64;
    let result = app.with_tx(|tx| {
        tx.execute(
            "INSERT INTO products(barcode,name,category_id,unit,kind,price_retail,price_wholesale,min_stock,track_serial,active,created_at) VALUES(?,?,?,?,?,?,?,?,?,1,?)",
            params![null_str(&barcode), name, null_id(category_id), unit, kind, price_retail, price_wholesale, min_stock, ts, now_unix()],
        )?;
        new_id = tx.last_insert_rowid();
        save_variants(tx, new_id, &variants)?;
        Ok(())
    });
    if let Err(e) = result {
        if let crate::util::ApiError { status: 500, msg, .. } = &e {
            if msg.to_lowercase().contains("unique") {
                return Err(errf(409, "DUPLICATE", "این بارکد قبلاً برای کالای دیگری ثبت شده است"));
            }
        }
        return Err(e);
    }
    app.audit(req.user().id, "create_product", "product", new_id, &name);
    let conn = app.lock_conn();
    let mut p = conn
        .query_row(&format!("{} WHERE p.id=?", PRODUCT_SELECT), params![new_id], scan_product)
        .optional()?
        .unwrap_or(Value::Null);
    load_product_details(&conn, &mut p);
    created(p)
}

fn handle_update_product(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let v = req.json()?;
    let name = jstr(&v, "name").trim().to_string();
    let barcode = jstr(&v, "barcode").trim().to_string();
    let mut unit = jstr(&v, "unit").trim().to_string();
    let mut kind = jstr(&v, "kind");
    if name.is_empty() {
        return Err(bad_req("نام کالا الزامی است"));
    }
    if unit.is_empty() {
        unit = "عدد".into();
    }
    if kind.is_empty() {
        kind = "goods".into();
    }
    let variants = parse_variants(jarr(&v, "variants"))?;
    let active = match jopt_bool(&v, "active") {
        Some(false) => 0,
        _ => 1,
    };
    let ts = if crate::util::jbool(&v, "track_serial") { 1 } else { 0 };
    let category_id = ji(&v, "category_id");
    let price_retail = jf(&v, "price_retail");
    let price_wholesale = jf(&v, "price_wholesale");
    let min_stock = jf(&v, "min_stock");
    let exists: Option<i64> = {
        let conn = app.lock_conn();
        conn.query_row("SELECT id FROM products WHERE id=?", params![id], |r| r.get(0)).optional()?
    };
    if exists.is_none() {
        return Err(not_found("کالا پیدا نشد"));
    }
    let result = app.with_tx(|tx| {
        tx.execute(
            "UPDATE products SET barcode=?, name=?, category_id=?, unit=?, kind=?, price_retail=?, price_wholesale=?, min_stock=?, track_serial=?, active=? WHERE id=?",
            params![null_str(&barcode), name, null_id(category_id), unit, kind, price_retail, price_wholesale, min_stock, ts, active, id],
        )?;
        save_variants(tx, id, &variants)?;
        Ok(())
    });
    if let Err(e) = result {
        if let crate::util::ApiError { status: 500, msg, .. } = &e {
            if msg.to_lowercase().contains("unique") {
                return Err(errf(409, "DUPLICATE", "این بارکد قبلاً برای کالای دیگری ثبت شده است"));
            }
        }
        return Err(e);
    }
    let conn = app.lock_conn();
    let mut p = conn
        .query_row(&format!("{} WHERE p.id=?", PRODUCT_SELECT), params![id], scan_product)
        .optional()?
        .unwrap_or(Value::Null);
    load_product_details(&conn, &mut p);
    ok(p)
}

fn handle_delete_product(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let conn = app.lock_conn();
    let moves: i64 = conn.query_row("SELECT COUNT(*) FROM stock_moves WHERE product_id=?", params![id], |r| r.get(0)).unwrap_or(0);
    let sale_items: i64 = conn.query_row("SELECT COUNT(*) FROM sale_items WHERE product_id=?", params![id], |r| r.get(0)).unwrap_or(0);
    let purch_items: i64 = conn.query_row("SELECT COUNT(*) FROM purchase_items WHERE product_id=?", params![id], |r| r.get(0)).unwrap_or(0);
    drop(conn);
    if moves > 0 || sale_items > 0 || purch_items > 0 {
        return Err(bad_req("این کالا گردش دارد و حذف نمی‌شود؛ آن را غیرفعال کنید"));
    }
    app.with_tx(|tx| {
        tx.execute("DELETE FROM variants WHERE product_id=?", params![id])?;
        tx.execute("DELETE FROM serials WHERE product_id=?", params![id])?;
        tx.execute("DELETE FROM quick_keys WHERE product_id=?", params![id])?;
        tx.execute("DELETE FROM products WHERE id=?", params![id])?;
        Ok(())
    })?;
    ok(json!({"ok": true}))
}

fn handle_delete_variant(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    app.lock_conn().execute("DELETE FROM variants WHERE id=?", params![id])?;
    ok(json!({"ok": true}))
}

fn handle_add_serials(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let product_id = ji(&v, "product_id");
    if product_id <= 0 {
        return Err(bad_req("کالا را انتخاب کنید"));
    }
    let serials = jstr_vec(&v, "serials");
    let mut added = 0i64;
    let conn = app.lock_conn();
    for s in serials {
        let s = s.trim().to_string();
        if s.is_empty() {
            continue;
        }
        if let Ok(res) = conn.execute("INSERT OR IGNORE INTO serials(product_id, serial, status) VALUES(?,?,'in_stock')", params![product_id, s]) {
            if res > 0 {
                added += 1;
            }
        }
    }
    ok(json!({"added": added}))
}

fn handle_delete_serial(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let conn = app.lock_conn();
    let status: Option<String> = conn.query_row("SELECT status FROM serials WHERE id=?", params![id], |r| r.get(0)).optional()?;
    let Some(status) = status else { return Err(not_found("سریال پیدا نشد")) };
    if status != "in_stock" {
        return Err(bad_req("سریال فروخته‌شده قابل حذف نیست"));
    }
    conn.execute("DELETE FROM serials WHERE id=?", params![id])?;
    ok(json!({"ok": true}))
}

fn handle_list_serials(app: &App, req: &Req) -> AResult<Out> {
    let pid = req.q_int("product_id", 0);
    let status = req.q("status");
    let conn = app.lock_conn();
    let mut stmt = conn.prepare("SELECT s.id, s.product_id, p.name, s.serial, s.status, COALESCE(s.sale_id,0) FROM serials s JOIN products p ON p.id=s.product_id WHERE (?=0 OR s.product_id=?) AND (?='' OR s.status=?) ORDER BY s.id DESC LIMIT 500")?;
    let rows = stmt.query_map(params![pid, pid, status, status], |r| {
        Ok(json!({"id": r.get::<_, i64>(0)?, "product_id": r.get::<_, i64>(1)?, "product_name": r.get::<_, String>(2)?, "serial": r.get::<_, String>(3)?, "status": r.get::<_, String>(4)?, "sale_id": r.get::<_, i64>(5)?}))
    })?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn parse_csv(s: &str) -> Result<Vec<Vec<String>>, ()> {
    let mut records: Vec<Vec<String>> = Vec::new();
    let mut rec: Vec<String> = Vec::new();
    let mut field = String::new();
    let mut in_quotes = false;
    let mut chars = s.chars().peekable();
    let mut any = false;
    while let Some(c) = chars.next() {
        any = true;
        if in_quotes {
            if c == '"' {
                if chars.peek() == Some(&'"') {
                    chars.next();
                    field.push('"');
                } else {
                    in_quotes = false;
                }
            } else {
                field.push(c);
            }
        } else if c == '"' && field.is_empty() {
            in_quotes = true;
        } else if c == ',' {
            rec.push(field.trim().to_string());
            field.clear();
        } else if c == '\n' {
            rec.push(field.trim().to_string());
            field.clear();
            records.push(std::mem::take(&mut rec));
            any = false;
        } else if c == '\r' {
            // ignore
        } else {
            field.push(c);
        }
    }
    if in_quotes {
        return Err(());
    }
    if any || !field.is_empty() || !rec.is_empty() {
        rec.push(field.trim().to_string());
        records.push(rec);
    }
    Ok(records)
}

fn handle_import_products(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let csv = jstr(&v, "csv").trim_start_matches('\u{feff}').to_string();
    let records = parse_csv(&csv).map_err(|_| bad_req("ساختار CSV نامعتبر است"))?;
    let mut imported = 0i64;
    let mut skipped = 0i64;
    let mut warnings: Vec<String> = Vec::new();
    app.with_tx(|tx| {
        for (i, rec) in records.iter().enumerate() {
            if i == 0 && !rec.is_empty() && (rec[0].contains("نام") || rec[0].trim().eq_ignore_ascii_case("name")) {
                continue;
            }
            let get = |j: usize| -> String { rec.get(j).map(|s| s.trim().to_string()).unwrap_or_default() };
            let name = get(0);
            if name.is_empty() {
                continue;
            }
            let price_retail = get(1).replace(',', "").parse::<f64>().unwrap_or(0.0);
            let price_wholesale = get(2).replace(',', "").parse::<f64>().unwrap_or(0.0);
            let mut unit = get(3);
            if unit.is_empty() {
                unit = "عدد".into();
            }
            let barcode = get(4);
            let min_stock = get(5).replace(',', "").parse::<f64>().unwrap_or(0.0);
            let res = tx.execute(
                "INSERT INTO products(barcode,name,unit,kind,price_retail,price_wholesale,min_stock,active,created_at) VALUES(?,?,?,'goods',?,?,?,1,?)",
                params![null_str(&barcode), name, unit, price_retail, price_wholesale, min_stock, now_unix()],
            );
            match res {
                Ok(_) => imported += 1,
                Err(e) => {
                    if e.to_string().to_lowercase().contains("unique") {
                        skipped += 1;
                        if warnings.len() < 10 {
                            warnings.push(format!("ردیف {}: بارکد تکراری ({})", i + 1, barcode));
                        }
                        continue;
                    }
                    return Err(e.into());
                }
            }
        }
        Ok(())
    })?;
    ok(json!({"imported": imported, "skipped": skipped, "warnings": warnings}))
}

fn handle_import_customers(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let csv = jstr(&v, "csv").trim_start_matches('\u{feff}').to_string();
    let records = parse_csv(&csv).map_err(|_| bad_req("ساختار CSV نامعتبر است"))?;
    let mut imported = 0i64;
    app.with_tx(|tx| {
        for (i, rec) in records.iter().enumerate() {
            if i == 0 && !rec.is_empty() && (rec[0].contains("نام") || rec[0].trim().eq_ignore_ascii_case("name")) {
                continue;
            }
            let get = |j: usize| -> String { rec.get(j).map(|s| s.trim().to_string()).unwrap_or_default() };
            let name = get(0);
            if name.is_empty() {
                continue;
            }
            tx.execute(
                "INSERT INTO customers(name, phone, address, active, created_at) VALUES(?,?,?,1,?)",
                params![name, get(1), get(2), now_unix()],
            )?;
            imported += 1;
        }
        Ok(())
    })?;
    ok(json!({"imported": imported}))
}

pub fn routes() -> Vec<Route> {
    vec![
        Route::get("/api/categories", handle_list_categories, ALL),
        Route::post("/api/categories", handle_save_category, WH),
        Route::put("/api/categories/{id}", handle_save_category, WH),
        Route::delete("/api/categories/{id}", handle_delete_category, WH),
        Route::get("/api/products", handle_list_products, ALL),
        Route::get("/api/products/{id}", handle_get_product, ALL),
        Route::post("/api/products", handle_create_product, WH),
        Route::put("/api/products/{id}", handle_update_product, WH),
        Route::delete("/api/products/{id}", handle_delete_product, ADMIN),
        Route::get("/api/products/barcode/{code}", handle_product_by_barcode, ALL),
        Route::delete("/api/variants/{id}", handle_delete_variant, WH),
        Route::get("/api/serials", handle_list_serials, ALL),
        Route::post("/api/serials", handle_add_serials, WH),
        Route::delete("/api/serials/{id}", handle_delete_serial, WH),
        Route::post("/api/import/products", handle_import_products, WH),
        Route::post("/api/import/customers", handle_import_customers, FRONT),
    ]
}

