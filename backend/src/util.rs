use serde_json::{Map, Value};
use std::collections::HashMap;
use std::sync::Arc;

use crate::app::App;
use crate::app::User;

#[derive(Debug, Clone)]
pub struct ApiError {
    pub status: u16,
    pub code: String,
    pub msg: String,
}

impl ApiError {
    pub fn new(status: u16, code: &str, msg: impl Into<String>) -> Self {
        ApiError { status, code: code.to_string(), msg: msg.into() }
    }
}

impl std::fmt::Display for ApiError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}", self.msg)
    }
}

impl From<rusqlite::Error> for ApiError {
    fn from(e: rusqlite::Error) -> Self {
        ApiError::new(500, "INTERNAL", format!("خطای داخلی سرور: {}", e))
    }
}

impl From<std::io::Error> for ApiError {
    fn from(e: std::io::Error) -> Self {
        ApiError::new(500, "INTERNAL", format!("خطای داخلی سرور: {}", e))
    }
}

pub fn errf(status: u16, code: &str, msg: impl Into<String>) -> ApiError {
    ApiError::new(status, code, msg)
}

pub fn bad_req(msg: impl Into<String>) -> ApiError {
    ApiError::new(400, "BAD_REQUEST", msg)
}

pub fn not_found(msg: impl Into<String>) -> ApiError {
    ApiError::new(404, "NOT_FOUND", msg)
}

pub type AResult<T> = Result<T, ApiError>;

pub enum Out {
    Json(u16, Value),
    Raw { status: u16, headers: Vec<(String, String)>, body: Vec<u8> },
}

pub fn ok(v: Value) -> AResult<Out> {
    Ok(Out::Json(200, v))
}

pub fn created(v: Value) -> AResult<Out> {
    Ok(Out::Json(201, v))
}

pub fn ok_status(status: u16, v: Value) -> AResult<Out> {
    Ok(Out::Json(status, v))
}

pub fn round2(v: f64) -> f64 {
    (v * 100.0).round() / 100.0
}

pub fn null_id(id: i64) -> Option<i64> {
    if id <= 0 {
        None
    } else {
        Some(id)
    }
}

pub fn null_str(s: &str) -> Option<String> {
    let t = s.trim();
    if t.is_empty() {
        None
    } else {
        Some(t.to_string())
    }
}

pub fn contains_str(list: &[&str], s: &str) -> bool {
    list.iter().any(|x| *x == s)
}

pub fn percent_decode(s: &str) -> String {
    let b = s.as_bytes();
    let mut out: Vec<u8> = Vec::with_capacity(b.len());
    let mut i = 0;
    while i < b.len() {
        match b[i] {
            b'%' if i + 2 < b.len() => {
                let h = (hex_val(b[i + 1]), hex_val(b[i + 2]));
                if let (Some(h1), Some(h2)) = h {
                    out.push(h1 * 16 + h2);
                    i += 3;
                } else {
                    out.push(b[i]);
                    i += 1;
                }
            }
            b'+' => {
                out.push(b' ');
                i += 1;
            }
            c => {
                out.push(c);
                i += 1;
            }
        }
    }
    String::from_utf8_lossy(&out).to_string()
}

fn hex_val(c: u8) -> Option<u8> {
    match c {
        b'0'..=b'9' => Some(c - b'0'),
        b'a'..=b'f' => Some(c - b'a' + 10),
        b'A'..=b'F' => Some(c - b'A' + 10),
        _ => None,
    }
}

pub fn parse_query(q: &str) -> HashMap<String, String> {
    let mut out = HashMap::new();
    for part in q.split('&') {
        if part.is_empty() {
            continue;
        }
        let (k, v) = match part.split_once('=') {
            Some((k, v)) => (k, v),
            None => (part, ""),
        };
        out.insert(percent_decode(k), percent_decode(v));
    }
    out
}

pub struct Req {
    pub method: String,
    pub path: String,
    pub params: HashMap<String, String>,
    pub query: HashMap<String, String>,
    pub headers: HashMap<String, String>,
    pub body: Vec<u8>,
    pub user: Option<User>,
    pub json: Value,
    pub json_err: Option<ApiError>,
}

impl Req {
    pub fn json(&self) -> AResult<Value> {
        if let Some(e) = &self.json_err {
            return Err(e.clone());
        }
        Ok(self.json.clone())
    }

    pub fn param(&self, k: &str) -> String {
        self.params.get(k).cloned().unwrap_or_default()
    }

    pub fn param_i64(&self, k: &str) -> AResult<i64> {
        let v = self.param(k);
        match v.trim().parse::<i64>() {
            Ok(n) if n > 0 => Ok(n),
            _ => Err(bad_req("شناسه نامعتبر است")),
        }
    }

    pub fn q(&self, k: &str) -> String {
        self.query.get(k).map(|s| s.trim().to_string()).unwrap_or_default()
    }

    pub fn q_int(&self, k: &str, def: i64) -> i64 {
        let v = self.query.get(k).map(|s| s.trim()).unwrap_or("");
        if v.is_empty() {
            return def;
        }
        v.parse::<i64>().unwrap_or(def)
    }

    pub fn header(&self, k: &str) -> String {
        self.headers.get(&k.to_lowercase()).cloned().unwrap_or_default()
    }

    pub fn user(&self) -> &User {
        self.user.as_ref().expect("authenticated user required")
    }
}

pub type Handler = fn(&App, &Req) -> AResult<Out>;

#[derive(Clone, Copy, PartialEq, Eq)]
pub enum AuthMode {
    Public,
    Auth,
    Always,
}

#[derive(Clone, Copy)]
pub struct Route {
    pub method: &'static str,
    pub path: &'static str,
    pub handler: Handler,
    pub roles: &'static [&'static str],
    pub auth: AuthMode,
    pub pro: bool,
}

impl Route {
    pub fn public(method: &'static str, path: &'static str, handler: Handler) -> Route {
        Route { method, path, handler, roles: &[], auth: AuthMode::Public, pro: false }
    }

    pub fn get(path: &'static str, handler: Handler, roles: &'static [&'static str]) -> Route {
        Route { method: "GET", path, handler, roles, auth: AuthMode::Auth, pro: false }
    }

    pub fn post(path: &'static str, handler: Handler, roles: &'static [&'static str]) -> Route {
        Route { method: "POST", path, handler, roles, auth: AuthMode::Auth, pro: false }
    }

    pub fn put(path: &'static str, handler: Handler, roles: &'static [&'static str]) -> Route {
        Route { method: "PUT", path, handler, roles, auth: AuthMode::Auth, pro: false }
    }

    pub fn delete(path: &'static str, handler: Handler, roles: &'static [&'static str]) -> Route {
        Route { method: "DELETE", path, handler, roles, auth: AuthMode::Auth, pro: false }
    }

    pub fn always(method: &'static str, path: &'static str, handler: Handler, roles: &'static [&'static str]) -> Route {
        Route { method, path, handler, roles, auth: AuthMode::Always, pro: false }
    }

    pub fn pro(mut self) -> Route {
        self.pro = true;
        self
    }
}

// ---- JSON value helpers (mirror Go struct decoding semantics) ----

pub fn jstr(v: &Value, k: &str) -> String {
    match v.get(k) {
        Some(Value::String(s)) => s.clone(),
        Some(Value::Number(n)) => n.to_string(),
        Some(Value::Bool(b)) => b.to_string(),
        Some(Value::Null) | None => String::new(),
        Some(other) => other.to_string(),
    }
}

pub fn jf(v: &Value, k: &str) -> f64 {
    match v.get(k) {
        Some(Value::Number(n)) => n.as_f64().unwrap_or(0.0),
        Some(Value::String(s)) => s.trim().replace(',', "").parse::<f64>().unwrap_or(0.0),
        Some(Value::Bool(b)) => {
            if *b {
                1.0
            } else {
                0.0
            }
        }
        _ => 0.0,
    }
}

pub fn ji(v: &Value, k: &str) -> i64 {
    match v.get(k) {
        Some(Value::Number(n)) => n.as_i64().or_else(|| n.as_f64().map(|f| f as i64)).unwrap_or(0),
        Some(Value::String(s)) => s.trim().parse::<i64>().unwrap_or(0),
        Some(Value::Bool(b)) => {
            if *b {
                1
            } else {
                0
            }
        }
        _ => 0,
    }
}

pub fn jbool(v: &Value, k: &str) -> bool {
    match v.get(k) {
        Some(Value::Bool(b)) => *b,
        Some(Value::Number(n)) => n.as_i64().unwrap_or(0) != 0,
        Some(Value::String(s)) => {
            let t = s.trim();
            t == "1" || t.eq_ignore_ascii_case("true")
        }
        _ => false,
    }
}

pub fn jopt_bool(v: &Value, k: &str) -> Option<bool> {
    match v.get(k) {
        None | Some(Value::Null) => None,
        Some(_) => Some(jbool(v, k)),
    }
}

pub fn jstr_vec(v: &Value, k: &str) -> Vec<String> {
    match v.get(k) {
        Some(Value::Array(a)) => a.iter().map(|x| x.as_str().unwrap_or("").to_string()).collect(),
        _ => Vec::new(),
    }
}

pub fn jarr<'a>(v: &'a Value, k: &str) -> &'a [Value] {
    match v.get(k) {
        Some(Value::Array(a)) => a.as_slice(),
        _ => &[],
    }
}

pub fn empty_obj() -> Value {
    Value::Object(Map::new())
}
