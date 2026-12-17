use rusqlite::{params, Connection, OptionalExtension};
use serde_json::json;
use std::collections::HashMap;
use std::panic::AssertUnwindSafe;
use std::path::PathBuf;
use std::sync::{Arc, Mutex, MutexGuard};
use std::time::{SystemTime, UNIX_EPOCH};

use crate::util::{bad_req, errf, parse_query, percent_decode, ApiError, AuthMode, Out, Req, Route, AResult};

mod assets {
    include!(concat!(env!("OUT_DIR"), "/assets.rs"));
}

#[derive(Clone, Debug)]
pub struct User {
    pub id: i64,
    pub username: String,
    pub full_name: String,
    pub role: String,
    pub active: bool,
}

pub struct App {
    pub conn: Mutex<Connection>,
    pub secret: Mutex<Vec<u8>>,
    pub data_dir: PathBuf,
    pub db_path: PathBuf,
    pub web_dir: Option<PathBuf>,
    pub version: String,
    pub started_at: i64,
}

pub fn now_unix() -> i64 {
    SystemTime::now().duration_since(UNIX_EPOCH).map(|d| d.as_secs() as i64).unwrap_or(0)
}

impl App {
    pub fn new(data_dir: &str, web_dir: &str, version: &str) -> AResult<App> {
        let dir = PathBuf::from(data_dir);
        std::fs::create_dir_all(&dir)?;
        let db_path = dir.join("harmonybill.db");
        let conn = crate::db::open_db(&db_path)?;
        let secret: String = conn
            .query_row("SELECT value FROM settings WHERE key='jwt_secret'", [], |r| r.get(0))
            .optional()?
            .unwrap_or_default();
        Ok(App {
            conn: Mutex::new(conn),
            secret: Mutex::new(secret.into_bytes()),
            data_dir: dir,
            db_path,
            web_dir: if web_dir.is_empty() { None } else { Some(PathBuf::from(web_dir)) },
            version: version.to_string(),
            started_at: now_unix(),
        })
    }

    pub fn lock_conn(&self) -> MutexGuard<'_, Connection> {
        self.conn.lock().unwrap_or_else(|e| e.into_inner())
    }

    pub fn lock_secret(&self) -> MutexGuard<'_, Vec<u8>> {
        self.secret.lock().unwrap_or_else(|e| e.into_inner())
    }

    pub fn with_tx<T>(&self, f: impl FnOnce(&rusqlite::Transaction) -> AResult<T>) -> AResult<T> {
        let mut guard = self.lock_conn();
        let tx = guard.transaction().map_err(ApiError::from)?;
        match f(&tx) {
            Ok(v) => {
                tx.commit().map_err(ApiError::from)?;
                Ok(v)
            }
            Err(e) => {
                let _ = tx.rollback();
                Err(e)
            }
        }
    }

    pub fn get_setting_tx(&self, conn: &Connection, key: &str) -> String {
        conn.query_row("SELECT value FROM settings WHERE key=?", params![key], |r| r.get::<_, String>(0))
            .optional()
            .ok()
            .flatten()
            .unwrap_or_default()
    }

    pub fn setting_float_tx(&self, conn: &Connection, key: &str, def: f64) -> f64 {
        let v = self.get_setting_tx(conn, key);
        if v.is_empty() {
            return def;
        }
        v.parse::<f64>().unwrap_or(def)
    }

    pub fn get_setting(&self, key: &str) -> String {
        let conn = self.lock_conn();
        conn.query_row("SELECT value FROM settings WHERE key=?", params![key], |r| r.get::<_, String>(0))
            .optional()
            .ok()
            .flatten()
            .unwrap_or_default()
    }

    pub fn set_setting(&self, key: &str, val: &str) -> AResult<()> {
        let conn = self.lock_conn();
        conn.execute(
            "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value",
            params![key, val],
        )?;
        Ok(())
    }

    pub fn set_setting_tx(&self, tx: &Connection, key: &str, val: &str) -> AResult<()> {
        let _ = self;
        tx.execute(
            "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value",
            params![key, val],
        )?;
        Ok(())
    }

    pub fn settings_map(&self) -> HashMap<String, String> {
        let mut out = HashMap::new();
        let conn = self.lock_conn();
        if let Ok(mut stmt) = conn.prepare("SELECT key, value FROM settings") {
            if let Ok(rows) = stmt.query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?))) {
                for row in rows.flatten() {
                    out.insert(row.0, row.1);
                }
            }
        }
        out
    }

    pub fn setting_float(&self, key: &str, def: f64) -> f64 {
        let v = self.get_setting(key);
        if v.is_empty() {
            return def;
        }
        v.parse::<f64>().unwrap_or(def)
    }

    pub fn setting_int(&self, key: &str, def: i64) -> i64 {
        let v = self.get_setting(key);
        if v.is_empty() {
            return def;
        }
        v.parse::<i64>().unwrap_or(def)
    }

    pub fn is_setup_done(&self) -> bool {
        self.get_setting("setup_done") == "1"
    }

    pub fn next_counter(&self, tx: &Connection, key: &str) -> AResult<i64> {
        let v: i64 = tx.query_row(
            "INSERT INTO counters(key,value) VALUES(?,1) ON CONFLICT(key) DO UPDATE SET value=value+1 RETURNING value",
            params![key],
            |r| r.get(0),
        )?;
        Ok(v)
    }

    pub fn map_account(&self, tx: &Connection, key: &str) -> AResult<i64> {
        let id: Option<i64> = tx
            .query_row("SELECT account_id FROM account_maps WHERE key=?", params![key], |r| r.get(0))
            .optional()?;
        match id {
            Some(v) => Ok(v),
            None => Err(errf(500, "INTERNAL", format!("حساب پیش‌فرض برای کلید «{}» تعریف نشده است", key))),
        }
    }

    pub fn audit(&self, user_id: i64, action: &str, entity: &str, entity_id: i64, detail: &str) {
        let conn = self.lock_conn();
        let _ = conn.execute(
            "INSERT INTO audit_log(user_id,action,entity,entity_id,detail,at) VALUES(?,?,?,?,?,?)",
            params![crate::util::null_id(user_id), action, entity, crate::util::null_id(entity_id), detail, now_unix()],
        );
    }

    pub fn routes(&self) -> Vec<Route> {
        let mut r: Vec<Route> = Vec::new();
        r.extend(crate::auth::routes());
        r.extend(crate::license::routes());
        r.extend(crate::keyboard::routes());
        r.extend(crate::settings::routes());
        r.extend(crate::products::routes());
        r.extend(crate::inventory::routes());
        r.extend(crate::sales::routes());
        r.extend(crate::purchases::routes());
        r.extend(crate::parties::routes());
        r.extend(crate::accounting::routes());
        r.extend(crate::reports::routes());
        r.extend(crate::employees::routes());
        r.extend(crate::printing::routes());
        r.extend(crate::misc::routes());
        r
    }

}

// separate helper used by HTTP layer with Arc<App>
pub fn dispatch_arc(app: &Arc<App>, req: &mut Req, routes: &[Route]) -> Result<ResponseData, ApiError> {
    let mut matched: Option<Route> = None;
    let mut params: HashMap<String, String> = HashMap::new();
    for rt in routes {
        if rt.method != req.method {
            continue;
        }
        if let Some(p) = match_path(rt.path, &req.path) {
            matched = Some(*rt);
            params = p;
            break;
        }
    }
    let Some(rt) = matched else {
        return Err(errf(404, "NOT_FOUND", "مسیر API پیدا نشد"));
    };
    req.params = params;

    match rt.auth {
        AuthMode::Public => {}
        AuthMode::Auth | AuthMode::Always => {
            let auth = req.header("authorization");
            let token = auth.strip_prefix("Bearer ").map(|s| s.trim().to_string()).unwrap_or_default();
            let user = if token.is_empty() { None } else { app.parse_token(&token).ok() };
            let Some(user) = user else {
                return Err(errf(401, "UNAUTHENTICATED", "ابتدا وارد حساب کاربری شوید"));
            };
            if !rt.roles.is_empty() && !rt.roles.iter().any(|r| *r == user.role) {
                return Err(errf(403, "FORBIDDEN", "برای این کار دسترسی ندارید"));
            }
            if rt.auth == AuthMode::Auth && req.method != "GET" && req.method != "HEAD" {
                let (ro, reason) = app.is_read_only();
                if ro {
                    return Err(errf(403, "READ_ONLY", reason));
                }
            }
            if rt.pro {
                let st = app.evaluate_license();
                if st.plan == "free" {
                    return Err(errf(
                        403,
                        "PLAN_REQUIRED",
                        "ماژول حقوق و دستمزد در پلن رایگان فعال نیست. برای فعال‌سازی، کد نصب پولی را از بخش تنظیمات وارد کنید.",
                    ));
                }
            }
            req.user = Some(user);
        }
    }

    let result = std::panic::catch_unwind(AssertUnwindSafe(|| (rt.handler)(app.as_ref(), req)));
    match result {
        Ok(Ok(out)) => Ok(match out {
            Out::Json(status, v) => ResponseData { status, headers: vec![("Content-Type".into(), "application/json; charset=utf-8".into())], body: serde_json::to_vec(&v).unwrap_or_else(|_| b"{}".to_vec()) },
            Out::Raw { status, headers, body } => ResponseData { status, headers, body },
        }),
        Ok(Err(e)) => Ok(error_response(&e)),
        Err(_) => Ok(error_response(&errf(500, "PANIC", "خطای غیرمنتظره داخلی"))),
    }
}

pub struct ResponseData {
    pub status: u16,
    pub headers: Vec<(String, String)>,
    pub body: Vec<u8>,
}

pub fn error_response(e: &ApiError) -> ResponseData {
    let v = json!({"error": e.msg, "code": e.code});
    ResponseData {
        status: e.status,
        headers: vec![("Content-Type".into(), "application/json; charset=utf-8".into())],
        body: serde_json::to_vec(&v).unwrap_or_else(|_| b"{}".to_vec()),
    }
}

pub fn match_path(pattern: &str, path: &str) -> Option<HashMap<String, String>> {
    if pattern == "/" {
        return if path == "/" { Some(HashMap::new()) } else { None };
    }
    let ps: Vec<&str> = pattern.trim_matches('/').split('/').collect();
    let xs: Vec<&str> = path.trim_matches('/').split('/').collect();
    if ps.len() != xs.len() {
        return None;
    }
    let mut params = HashMap::new();
    for (p, x) in ps.iter().zip(xs.iter()) {
        if p.starts_with('{') && p.ends_with('}') {
            params.insert(p[1..p.len() - 1].to_string(), percent_decode(x));
        } else if p != x {
            return None;
        }
    }
    Some(params)
}

pub fn static_asset(app: &App, path: &str) -> Option<(Vec<u8>, &'static str, &'static str)> {
    let mut clean = path.trim_start_matches('/').to_string();
    if clean.is_empty() {
        clean = "index.html".to_string();
    }
    if clean.contains("..") {
        return None;
    }
    let read = |name: &str| -> Option<Vec<u8>> {
        if let Some(dir) = &app.web_dir {
            std::fs::read(dir.join(name)).ok()
        } else {
            assets::ASSETS.iter().find(|(k, _)| *k == name).map(|(_, v)| v.to_vec())
        }
    };
    let mut name = clean.clone();
    let mut data = read(&name);
    if data.is_none() || name.ends_with('/') {
        let last = name.rsplit('/').next().unwrap_or("");
        if !name.starts_with("assets/") && !last.contains('.') {
            name = "index.html".to_string();
            data = read(&name);
        }
    }
    let data = data?;
    let (ct, cache) = if name.ends_with(".html") {
        ("text/html; charset=utf-8", "no-cache")
    } else if name.ends_with(".js") {
        ("application/javascript; charset=utf-8", "public, max-age=31536000, immutable")
    } else if name.ends_with(".css") {
        ("text/css; charset=utf-8", "public, max-age=31536000, immutable")
    } else if name.ends_with(".svg") {
        ("image/svg+xml", "no-cache")
    } else if name.ends_with(".png") {
        ("image/png", "no-cache")
    } else if name.ends_with(".woff2") {
        ("font/woff2", "public, max-age=31536000, immutable")
    } else if name.ends_with(".woff") {
        ("font/woff", "public, max-age=31536000, immutable")
    } else if name.ends_with(".json") {
        ("application/json; charset=utf-8", "no-cache")
    } else {
        ("application/octet-stream", "no-cache")
    };
    Some((data, ct, cache))
}

pub fn parse_body_json(body: &[u8]) -> (serde_json::Value, Option<ApiError>) {
    if body.is_empty() {
        return (serde_json::Value::Null, None);
    }
    let s = String::from_utf8_lossy(body);
    if s.trim().is_empty() {
        return (serde_json::Value::Null, None);
    }
    match serde_json::from_str::<serde_json::Value>(&s) {
        Ok(v) => (v, None),
        Err(_) => (serde_json::Value::Null, Some(bad_req("ساختار داده ارسالی نامعتبر است"))),
    }
}

pub fn build_req(method: &str, path: &str, query: &str, headers: &HashMap<String, String>, body: &[u8]) -> Req {
    let (json, json_err) = parse_body_json(body);
    Req {
        method: method.to_string(),
        path: path.to_string(),
        params: HashMap::new(),
        query: parse_query(query),
        headers: headers.clone(),
        body: body.to_vec(),
        user: None,
        json,
        json_err,
    }
}
