use base64::engine::general_purpose::URL_SAFE_NO_PAD;
use base64::Engine;
use hmac::{Hmac, Mac};
use rusqlite::{params, Connection, OptionalExtension};
use serde_json::json;
use sha2::Sha256;
use std::time::{SystemTime, UNIX_EPOCH};

use crate::app::{now_unix, App, User};
use crate::util::{bad_req, contains_str, errf, jf, ji, jstr, not_found, ok, created, jbool, jopt_bool, AResult, Out, Req, Route};

type HmacSha256 = Hmac<Sha256>;

pub const VALID_ROLES: &[&str] = &["admin", "cashier", "warehouse", "accountant"];

pub fn isValidRole(r: &str) -> bool {
    contains_str(VALID_ROLES, r)
}

pub fn hash_password(pw: &str) -> AResult<String> {
    if pw.chars().count() < 6 {
        return Err(bad_req("رمز عبور باید حداقل ۶ کاراکتر باشد"));
    }
    bcrypt::hash(pw, bcrypt::DEFAULT_COST).map_err(|e| errf(500, "INTERNAL", format!("خطای داخلی سرور: {}", e)))
}

pub fn check_password(hash: &str, pw: &str) -> bool {
    bcrypt::verify(pw, hash).unwrap_or(false)
}

impl App {
    pub fn make_token(&self, u: &User) -> String {
        let exp = now_unix() + 14 * 3600;
        let payload = format!("{}:{}:{}", u.id, exp, u.role);
        let enc = URL_SAFE_NO_PAD.encode(payload.as_bytes());
        let mut mac = HmacSha256::new_from_slice(&self.lock_secret()).expect("hmac key");
        mac.update(enc.as_bytes());
        let sig = URL_SAFE_NO_PAD.encode(mac.finalize().into_bytes());
        format!("{}.{}", enc, sig)
    }

    pub fn parse_token(&self, token: &str) -> Result<User, String> {
        let parts: Vec<&str> = token.split('.').collect();
        if parts.len() != 2 {
            return Err("bad token".into());
        }
        let mut mac = HmacSha256::new_from_slice(&self.lock_secret()).expect("hmac key");
        mac.update(parts[0].as_bytes());
        let got = URL_SAFE_NO_PAD.decode(parts[1]).map_err(|_| "bad signature".to_string())?;
        mac.verify_slice(&got).map_err(|_| "bad signature".to_string())?;
        let raw = URL_SAFE_NO_PAD.decode(parts[0]).map_err(|_| "bad payload".to_string())?;
        let s = String::from_utf8_lossy(&raw);
        let fields: Vec<&str> = s.split(':').collect();
        if fields.len() != 3 {
            return Err("bad payload".into());
        }
        let uid: i64 = fields[0].parse().unwrap_or(0);
        let exp: i64 = fields[1].parse().unwrap_or(0);
        if exp < now_unix() {
            return Err("expired".into());
        }
        let conn = self.lock_conn();
        let row = conn
            .query_row(
                "SELECT id, username, full_name, role, active FROM users WHERE id=?",
                params![uid],
                |r| Ok(User { id: r.get(0)?, username: r.get(1)?, full_name: r.get(2)?, role: r.get(3)?, active: r.get::<_, i64>(4)? == 1 }),
            )
            .optional()
            .map_err(|e| e.to_string())?;
        match row {
            Some(u) if u.active => Ok(u),
            Some(_) => Err("inactive".into()),
            None => Err("not found".into()),
        }
    }
}

fn auth_refresh_secret(conn: &Connection) -> String {
    conn.query_row("SELECT value FROM settings WHERE key='jwt_secret'", [], |r| r.get::<_, String>(0)).unwrap_or_default()
}

fn handle_login(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let username = jstr(&v, "username").trim().to_string();
    let password = jstr(&v, "password");
    let conn = app.lock_conn();
    let row: Option<(i64, String, String, String, i64, String)> = conn
        .query_row(
            "SELECT id, username, full_name, role, active, password_hash FROM users WHERE username=?",
            params![username],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?)),
        )
        .optional()
        .map_err(crate::util::ApiError::from)?;
    drop(conn);
    let Some((id, uname, full_name, role, active, hash)) = row else {
        return Err(errf(401, "BAD_CREDENTIALS", "نام کاربری یا رمز عبور اشتباه است"));
    };
    if !check_password(&hash, &password) {
        return Err(errf(401, "BAD_CREDENTIALS", "نام کاربری یا رمز عبور اشتباه است"));
    }
    if active != 1 {
        return Err(errf(403, "INACTIVE", "این حساب کاربری غیرفعال است"));
    }
    let u = User { id, username: uname, full_name, role, active: true };
    let token = app.make_token(&u);
    app.audit(u.id, "login", "user", u.id, "");
    ok(json!({"token": token, "user": user_json(&u)}))
}

pub fn user_json(u: &User) -> serde_json::Value {
    json!({"id": u.id, "username": u.username, "full_name": u.full_name, "role": u.role, "active": u.active})
}

fn handle_list_users(app: &App, _req: &Req) -> AResult<Out> {
    let conn = app.lock_conn();
    let mut stmt = conn.prepare("SELECT id, username, full_name, role, active FROM users ORDER BY id")?;
    let rows = stmt.query_map([], |r| {
        Ok(User { id: r.get(0)?, username: r.get(1)?, full_name: r.get(2)?, role: r.get(3)?, active: r.get::<_, i64>(4)? == 1 })
    })?;
    let mut out = Vec::new();
    for row in rows {
        out.push(user_json(&row?));
    }
    ok(serde_json::Value::Array(out))
}

fn handle_create_user(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let username = jstr(&v, "username").trim().to_string();
    let full_name = jstr(&v, "full_name").trim().to_string();
    let password = jstr(&v, "password");
    let role = jstr(&v, "role");
    if username.is_empty() || full_name.is_empty() {
        return Err(bad_req("نام کاربری و نام کامل الزامی است"));
    }
    if !isValidRole(&role) {
        return Err(bad_req("نقش کاربری نامعتبر است"));
    }
    let hash = hash_password(&password)?;
    let conn = app.lock_conn();
    let res = conn.execute(
        "INSERT INTO users(username, full_name, password_hash, role, active, created_at) VALUES(?,?,?,?,1,?)",
        params![username, full_name, hash, role, now_unix()],
    );
    let new_id = conn.last_insert_rowid();
    drop(conn);
    match res {
        Ok(_) => {
            app.audit(req.user().id, "create_user", "user", new_id, &username);
            created(json!({"id": new_id}))
        }
        Err(e) => {
            if e.to_string().to_lowercase().contains("unique") {
                Err(errf(409, "DUPLICATE", "این نام کاربری قبلاً ثبت شده است"))
            } else {
                Err(e.into())
            }
        }
    }
}

fn handle_update_user(app: &App, req: &Req) -> AResult<Out> {
    let id = req.param_i64("id")?;
    let v = req.json()?;
    let mut full_name = jstr(&v, "full_name");
    let mut role = jstr(&v, "role");
    let in_active = jopt_bool(&v, "active");
    let password = jstr(&v, "password");
    let (cur_full_name, cur_role, cur_active): (String, String, i64) = {
        let conn = app.lock_conn();
        conn.query_row("SELECT full_name, role, active FROM users WHERE id=?", params![id], |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)))
            .optional()?
            .ok_or_else(|| not_found("کاربر پیدا نشد"))?
    };
    if full_name.is_empty() {
        full_name = cur_full_name;
    }
    if role.is_empty() {
        role = cur_role.clone();
    }
    if !isValidRole(&role) {
        return Err(bad_req("نقش کاربری نامعتبر است"));
    }
    let mut new_active = cur_active;
    if let Some(a) = in_active {
        new_active = if a { 1 } else { 0 };
    }
    if id == req.user().id && (role != "admin" || new_active == 0) {
        return Err(bad_req("نمی‌توانید نقش یا وضعیت حساب خودتان را تغییر دهید"));
    }
    if cur_role == "admin" && (role != "admin" || new_active == 0) {
        let admins: i64 = app.lock_conn().query_row("SELECT COUNT(*) FROM users WHERE role='admin' AND active=1 AND id<>?", params![id], |r| r.get(0)).unwrap_or(0);
        if admins == 0 {
            return Err(bad_req("حداقل یک مدیر فعال باید باقی بماند"));
        }
    }
    {
        let conn = app.lock_conn();
        conn.execute("UPDATE users SET full_name=?, role=?, active=? WHERE id=?", params![full_name, role, new_active, id])?;
    }
    if !password.is_empty() {
        let hash = hash_password(&password)?;
        let conn = app.lock_conn();
        conn.execute("UPDATE users SET password_hash=? WHERE id=?", params![hash, id])?;
    }
    app.audit(req.user().id, "update_user", "user", id, "");
    ok(json!({"ok": true}))
}

fn handle_verify_password(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let password = jstr(&v, "password");
    let username = jstr(&v, "username");
    let admin = jbool(&v, "admin");
    let u = req.user();
    let conn = app.lock_conn();
    let hash: Option<String> = if admin {
        conn.query_row(
            "SELECT password_hash FROM users WHERE username=? AND role='admin' AND active=1",
            params![username],
            |r| r.get(0),
        )
        .optional()?
    } else {
        conn.query_row("SELECT password_hash FROM users WHERE id=?", params![u.id], |r| r.get(0)).optional()?
    };
    drop(conn);
    match hash {
        Some(h) if check_password(&h, &password) => ok(json!({"ok": true})),
        _ => Err(errf(403, "BAD_PASSWORD", "رمز عبور اشتباه است")),
    }
}

fn handle_setup_status(app: &App, _req: &Req) -> AResult<Out> {
    ok(json!({"setup_done": app.is_setup_done(), "shop_name": app.get_setting("shop_name")}))
}

fn handle_setup(app: &App, req: &Req) -> AResult<Out> {
    if app.is_setup_done() {
        return Err(errf(409, "ALREADY_SETUP", "برنامه قبلاً راه‌اندازی شده است"));
    }
    let v = req.json()?;
    let shop_name = jstr(&v, "shop_name").trim().to_string();
    let shop_phone = jstr(&v, "shop_phone");
    let shop_address = jstr(&v, "shop_address");
    let tax_rate = jf(&v, "tax_rate");
    let admin_username = jstr(&v, "admin_username").trim().to_string();
    let admin_password = jstr(&v, "admin_password");
    let admin_name = jstr(&v, "admin_name").trim().to_string();
    let industry = jstr(&v, "industry");
    let warehouse_name = jstr(&v, "warehouse_name");
    let mut fiscal_start = jstr(&v, "fiscal_start");
    if shop_name.is_empty() {
        return Err(bad_req("نام فروشگاه را وارد کنید"));
    }
    if admin_username.is_empty() || admin_name.is_empty() {
        return Err(bad_req("نام و نام کاربری مدیر را وارد کنید"));
    }
    if fiscal_start.is_empty() {
        let t = crate::jalali::today_jalali();
        fiscal_start = format!("{}/01/01", &t[..4]);
    }
    let fs = crate::jalali::normalize_jalali(&fiscal_start).map_err(|_| bad_req("تاریخ شروع سال مالی نامعتبر است"))?;
    let (jy, _, _) = crate::jalali::parse_jalali(&fs).map_err(|_| bad_req("تاریخ شروع سال مالی نامعتبر است"))?;
    let fe = crate::jalali::normalize_jalali(&format!("{:04}/12/{:02}", jy, crate::jalali::days_in_jalali_month(jy, 12))).unwrap_or_default();
    let hash = hash_password(&admin_password)?;
    let jwt = app.get_setting("jwt_secret");
    app.with_tx(|tx| {
        tx.execute("UPDATE settings SET value=? WHERE key='setup_done'", params!["1"])?;
        tx.execute("UPDATE settings SET value=? WHERE key='shop_name'", params![shop_name])?;
        app.set_setting_tx(tx, "jwt_secret", &jwt)?;
        let pairs: [(&str, String); 5] = [
            ("shop_phone", shop_phone.clone()),
            ("shop_address", shop_address.clone()),
            ("tax_rate", format!("{}", tax_rate)),
            ("fiscal_start", fs.clone()),
            ("industry_template", industry.clone()),
        ];
        for (k, val) in pairs {
            app.set_setting_tx(tx, k, &val)?;
        }
        tx.execute(
            "INSERT INTO fiscal_years(title,start_date,end_date,closed) VALUES(?,?,?,0)",
            params![format!("سال مالی {}", &fs[..4]), fs, fe],
        )?;
        tx.execute(
            "INSERT INTO users(username,full_name,password_hash,role,active,created_at) VALUES(?,?,?,?,1,?)",
            params![admin_username, admin_name, hash, "admin", now_unix()],
        )?;
        if !warehouse_name.trim().is_empty() {
            let _ = tx.execute("UPDATE warehouses SET name=? WHERE is_default=1", params![warehouse_name.trim()]);
        }
        Ok(())
    })?;
    app.audit(0, "setup", "settings", 0, &shop_name);
    ok(json!({"ok": true}))
}

fn handle_me(_app: &App, req: &Req) -> AResult<Out> {
    ok(user_json(req.user()))
}

pub fn routes() -> Vec<Route> {
    const ALL: &[&str] = &["admin", "cashier", "warehouse", "accountant"];
    const ADMIN: &[&str] = &["admin"];
    vec![
        Route::public("POST", "/api/auth/login", handle_login),
        Route::public("GET", "/api/setup/status", handle_setup_status),
        Route::public("POST", "/api/setup", handle_setup),
        Route::get("/api/auth/me", handle_me, ALL),
        Route::always("POST", "/api/auth/verify-password", handle_verify_password, ALL),
        Route::get("/api/users", handle_list_users, ADMIN),
        Route::post("/api/users", handle_create_user, ADMIN),
        Route::put("/api/users/{id}", handle_update_user, ADMIN),
    ]
}

// unused import guards for Utils used by shared code
