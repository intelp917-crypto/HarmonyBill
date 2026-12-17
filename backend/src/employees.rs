use rusqlite::{params, OptionalExtension};
use serde_json::{json, Value};

use crate::app::{now_unix, App};
use crate::jalali::{normalize_jalali, today_jalali};
use crate::ledger::{post_journal, post_reverse, JLine};
use crate::util::{bad_req, contains_str, created, errf, jbool, jf, ji, jopt_bool, jstr, not_found, null_str, ok, round2, AResult, Out, Req, Route};

const ACC: &[&str] = &["admin", "accountant"];
const ADMIN: &[&str] = &["admin"];

fn handle_list_employees(app: &App, _req: &Req) -> AResult<Out> {
    let conn = app.lock_conn();
    let mut stmt = conn.prepare("SELECT id, name, COALESCE(position,''), COALESCE(phone,''), base_salary, active FROM employees ORDER BY name")?;
    let rows = stmt.query_map([], |r| {
        Ok(json!({
            "id": r.get::<_, i64>(0)?, "name": r.get::<_, String>(1)?, "position": r.get::<_, String>(2)?,
            "phone": r.get::<_, String>(3)?, "base_salary": r.get::<_, f64>(4)?, "active": r.get::<_, i64>(5)? == 1
        }))
    })?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn handle_save_employee(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let id = ji(&v, "id");
    let name = jstr(&v, "name").trim().to_string();
    let position = jstr(&v, "position");
    let phone = jstr(&v, "phone");
    let base_salary = jf(&v, "base_salary");
    if name.is_empty() {
        return Err(bad_req("نام کارمند الزامی است"));
    }
    if base_salary < 0.0 {
        return Err(bad_req("حقوق پایه نمی‌تواند منفی باشد"));
    }
    let active = match jopt_bool(&v, "active") {
        Some(false) => 0,
        _ => 1,
    };
    let conn = app.lock_conn();
    if id > 0 {
        conn.execute(
            "UPDATE employees SET name=?, position=?, phone=?, base_salary=?, active=? WHERE id=?",
            params![name, position, phone, base_salary, active, id],
        )?;
        return ok(json!({"id": id}));
    }
    conn.execute(
        "INSERT INTO employees(name,position,phone,base_salary,active,created_at) VALUES(?,?,?,?,1,?)",
        params![name, position, phone, base_salary, now_unix()],
    )?;
    let new_id = conn.last_insert_rowid();
    drop(conn);
    app.audit(req.user().id, "create_employee", "employee", new_id, &name);
    created(json!({"id": new_id}))
}

fn handle_delete_employee(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let conn = app.lock_conn();
    let n: i64 = conn
        .query_row(
            "SELECT (SELECT COUNT(*) FROM attendance WHERE employee_id=?) + (SELECT COUNT(*) FROM payrolls WHERE employee_id=?)",
            params![id, id],
            |r| r.get(0),
        )
        .unwrap_or(0);
    if n > 0 {
        return Err(bad_req("این کارمند سابقه حضور یا حقوق دارد و حذف نمی‌شود؛ او را غیرفعال کنید"));
    }
    conn.execute("DELETE FROM employees WHERE id=?", params![id])?;
    ok(json!({"ok": true}))
}

fn valid_year_month(s: &str) -> bool {
    let parts: Vec<&str> = s.split('/').collect();
    if parts.len() != 2 {
        return false;
    }
    let (Ok(y), Ok(m)) = (parts[0].parse::<i64>(), parts[1].parse::<i64>()) else { return false };
    !(y < 1300 || y > 1500 || !(1..=12).contains(&m))
}

fn parse_clock(s: &str) -> Option<i64> {
    let parts: Vec<&str> = s.trim().split(':').collect();
    if parts.len() != 2 {
        return None;
    }
    let h = parts[0].parse::<i64>().ok()?;
    let m = parts[1].parse::<i64>().ok()?;
    if !(0..=23).contains(&h) || !(0..=59).contains(&m) {
        return None;
    }
    Some(h * 60 + m)
}

pub fn calc_hours(inp: &str, outp: &str) -> f64 {
    let (Some(a), Some(b)) = (parse_clock(inp), parse_clock(outp)) else { return 0.0 };
    let mut diff = b - a;
    if diff < 0 {
        diff += 24 * 60;
    }
    round2(diff as f64 / 60.0)
}

fn handle_list_attendance(app: &App, req: &Req) -> AResult<Out> {
    let employee_id = req.q_int("employee_id", 0);
    let ym = req.q("year_month");
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(
        "SELECT at.id, at.employee_id, e.name, at.date, COALESCE(at.check_in,''), COALESCE(at.check_out,''), at.kind, COALESCE(at.note,'') FROM attendance at JOIN employees e ON e.id=at.employee_id WHERE (?=0 OR at.employee_id=?) AND (?='' OR substr(at.date,1,7)=?) ORDER BY at.date DESC, at.id DESC LIMIT 1000",
    )?;
    let rows = stmt.query_map(params![employee_id, employee_id, ym, ym], |r| {
        let check_in: String = r.get(4)?;
        let check_out: String = r.get(5)?;
        Ok(json!({
            "id": r.get::<_, i64>(0)?, "employee_id": r.get::<_, i64>(1)?, "employee_name": r.get::<_, String>(2)?,
            "date": r.get::<_, String>(3)?, "check_in": check_in, "check_out": check_out, "kind": r.get::<_, String>(6)?,
            "note": r.get::<_, String>(7)?, "hours": 0.0
        }))
    })?;
    let mut out = Vec::new();
    for row in rows {
        let mut x = row?;
        let h = calc_hours(x["check_in"].as_str().unwrap_or(""), x["check_out"].as_str().unwrap_or(""));
        x["hours"] = json!(h);
        out.push(x);
    }
    ok(Value::Array(out))
}

fn handle_save_attendance(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let id = ji(&v, "id");
    let employee_id = ji(&v, "employee_id");
    let check_in = jstr(&v, "check_in").trim().to_string();
    let check_out = jstr(&v, "check_out").trim().to_string();
    let mut kind = jstr(&v, "kind");
    let note = jstr(&v, "note").trim().to_string();
    if employee_id <= 0 {
        return Err(bad_req("کارمند را انتخاب کنید"));
    }
    {
        let conn = app.lock_conn();
        let n: i64 = conn.query_row("SELECT COUNT(*) FROM employees WHERE id=?", params![employee_id], |r| r.get(0)).unwrap_or(0);
        if n == 0 {
            return Err(bad_req("کارمند پیدا نشد"));
        }
    }
    let date = normalize_jalali(&jstr(&v, "date")).map_err(|_| bad_req("تاریخ نامعتبر است"))?;
    if kind.is_empty() {
        kind = "work".into();
    }
    if !contains_str(&["work", "leave", "rest"], &kind) {
        return Err(bad_req("نوع حضور نامعتبر است"));
    }
    if kind == "work" {
        if parse_clock(&check_in).is_none() {
            return Err(bad_req("ساعت ورود را به شکل HH:MM وارد کنید"));
        }
        if parse_clock(&check_out).is_none() {
            return Err(bad_req("ساعت خروج را به شکل HH:MM وارد کنید"));
        }
    }
    let conn = app.lock_conn();
    if id > 0 {
        conn.execute(
            "UPDATE attendance SET employee_id=?, date=?, check_in=?, check_out=?, kind=?, note=? WHERE id=?",
            params![employee_id, date, null_str(&check_in), null_str(&check_out), kind, note, id],
        )?;
    } else {
        conn.execute(
            "INSERT INTO attendance(employee_id, date, check_in, check_out, kind, note) VALUES(?,?,?,?,?,?) ON CONFLICT(employee_id, date) DO UPDATE SET check_in=excluded.check_in, check_out=excluded.check_out, kind=excluded.kind, note=excluded.note",
            params![employee_id, date, null_str(&check_in), null_str(&check_out), kind, note],
        )?;
    }
    ok(json!({"ok": true}))
}

fn handle_delete_attendance(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    app.lock_conn().execute("DELETE FROM attendance WHERE id=?", params![id])?;
    ok(json!({"ok": true}))
}

fn handle_list_payroll(app: &App, req: &Req) -> AResult<Out> {
    let ym = req.q("year_month");
    let employee_id = req.q_int("employee_id", 0);
    let conn = app.lock_conn();
    let mut stmt = conn.prepare(
        "SELECT p.id, p.employee_id, e.name, p.year_month, p.base_salary, p.additions, p.deductions, p.advance, p.net, p.date, COALESCE(p.note,'') FROM payrolls p JOIN employees e ON e.id=p.employee_id WHERE (?='' OR p.year_month=?) AND (?=0 OR p.employee_id=?) ORDER BY p.year_month DESC, e.name",
    )?;
    let rows = stmt.query_map(params![ym, ym, employee_id, employee_id], |r| {
        Ok(json!({
            "id": r.get::<_, i64>(0)?, "employee_id": r.get::<_, i64>(1)?, "employee_name": r.get::<_, String>(2)?,
            "year_month": r.get::<_, String>(3)?, "base_salary": r.get::<_, f64>(4)?, "additions": r.get::<_, f64>(5)?,
            "deductions": r.get::<_, f64>(6)?, "advance": r.get::<_, f64>(7)?, "net": r.get::<_, f64>(8)?,
            "date": r.get::<_, String>(9)?, "note": r.get::<_, String>(10)?
        }))
    })?;
    let mut out = Vec::new();
    for row in rows {
        out.push(row?);
    }
    ok(Value::Array(out))
}

fn handle_create_payroll(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let employee_id = ji(&v, "employee_id");
    let year_month = jstr(&v, "year_month");
    let base_salary = jf(&v, "base_salary");
    let additions = jf(&v, "additions");
    let deductions = jf(&v, "deductions");
    let advance = jf(&v, "advance");
    let note = jstr(&v, "note").trim().to_string();
    if !valid_year_month(&year_month) {
        return Err(bad_req("ماه حقوق را به شکل ۱۴۰۴/۰۹ وارد کنید"));
    }
    if base_salary < 0.0 || additions < 0.0 || deductions < 0.0 || advance < 0.0 {
        return Err(bad_req("مبالغ نمی‌توانند منفی باشند"));
    }
    let date_in = jstr(&v, "date");
    let date = if date_in.is_empty() { today_jalali() } else { date_in };
    let date = normalize_jalali(&date).map_err(|_| bad_req("تاریخ پرداخت نامعتبر است"))?;
    let net = round2(base_salary + additions - deductions - advance);
    if net < 0.0 {
        return Err(bad_req("جمع کسورات و مساعده بیشتر از حقوق است"));
    }
    let user = req.user().clone();
    let mut pid = 0i64;
    let res = app.with_tx(|tx| {
        let ename: Option<String> = tx.query_row("SELECT name FROM employees WHERE id=?", params![employee_id], |r| r.get(0)).optional()?;
        let Some(ename) = ename else { return Err(bad_req("کارمند را انتخاب کنید")) };
        let ins = tx.execute(
            "INSERT INTO payrolls(employee_id, year_month, base_salary, additions, deductions, advance, net, date, note, created_at) VALUES(?,?,?,?,?,?,?,?,?,?)",
            params![employee_id, year_month, base_salary, additions, deductions, advance, net, date, note, now_unix()],
        );
        if let Err(e) = ins {
            if e.to_string().to_lowercase().contains("unique") {
                return Err(errf(409, "DUPLICATE", "برای این کارمند در این ماه قبلاً حقوق ثبت شده است"));
            }
            return Err(e.into());
        }
        pid = tx.last_insert_rowid();
        let exp_acc = app.map_account(tx, "payroll_expense")?;
        let cash_acc = app.map_account(tx, "cash")?;
        let sal_pay = app.map_account(tx, "salary_payable")?;
        let adv_acc = app.map_account(tx, "advance_employee")?;
        let total_exp = round2(base_salary + additions);
        post_journal(
            app, tx, &date, &format!("حقوق ماه {} — {}", year_month, ename), "payroll", pid, "payroll", user.id,
            &[
                JLine::new(exp_acc, total_exp, 0.0, format!("هزینه حقوق {}", ename)),
                JLine::new(cash_acc, 0.0, net, format!("پرداخت حقوق {}", ename)),
                JLine::new(sal_pay, 0.0, round2(deductions), format!("کسورات حقوق {}", ename)),
                JLine::new(adv_acc, 0.0, round2(advance), format!("تسویه مساعده {}", ename)),
            ],
        )?;
        Ok(())
    });
    if let Err(e) = res {
        return Err(e);
    }
    app.audit(user.id, "create_payroll", "payroll", pid, &year_month);
    created(json!({"id": pid}))
}

fn handle_delete_payroll(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let user = req.user().clone();
    app.with_tx(|tx| {
        let ym: Option<String> = tx.query_row("SELECT year_month FROM payrolls WHERE id=?", params![id], |r| r.get(0)).optional()?;
        let Some(ym) = ym else { return Err(not_found("رکورد حقوق پیدا نشد")) };
        post_reverse(app, tx, "payroll", id, &today_jalali(), &format!("ابطال حقوق ماه {}", ym), "payroll_void", user.id)?;
        tx.execute("DELETE FROM payrolls WHERE id=?", params![id])?;
        Ok(())
    })?;
    ok(json!({"ok": true}))
}

pub fn routes() -> Vec<Route> {
    vec![
        Route::pro(Route::get("/api/employees", handle_list_employees, ACC)),
        Route::pro(Route::post("/api/employees", handle_save_employee, ADMIN)),
        Route::pro(Route::put("/api/employees/{id}", handle_save_employee, ADMIN)),
        Route::pro(Route::delete("/api/employees/{id}", handle_delete_employee, ADMIN)),
        Route::pro(Route::get("/api/attendance", handle_list_attendance, ACC)),
        Route::pro(Route::post("/api/attendance", handle_save_attendance, ADMIN)),
        Route::pro(Route::delete("/api/attendance/{id}", handle_delete_attendance, ADMIN)),
        Route::pro(Route::get("/api/payroll", handle_list_payroll, ACC)),
        Route::pro(Route::post("/api/payroll", handle_create_payroll, ADMIN)),
        Route::pro(Route::delete("/api/payroll/{id}", handle_delete_payroll, ADMIN)),
    ]
}

