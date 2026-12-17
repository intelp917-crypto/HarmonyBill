use base64::engine::general_purpose::URL_SAFE_NO_PAD;
use base64::Engine;
use ed25519_dalek::{Signature, VerifyingKey};
use rusqlite::{params, OptionalExtension};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::path::Path;

use crate::app::App;
use crate::util::{errf, jstr, ok, AResult, Out, Req, Route};

const EMBEDDED_PUBLIC_KEY: &str = include_str!("public_key.txt");
pub const FREE_MONTHLY_INVOICE_LIMIT: i64 = 50;

#[derive(Clone)]
pub struct LicensePayload {
    pub v: i64,
    pub plan: String,
    pub name: String,
    pub exp: String,
    pub h: [String; 3],
    pub iat: i64,
}

#[derive(Clone)]
pub struct LicenseStatus {
    pub plan: String,
    pub plan_label: String,
    pub name: String,
    pub exp: String,
    pub device_code: String,
    pub used: i64,
    pub limit: i64,
    pub remaining: i64,
    pub read_only: bool,
    pub reason: String,
    pub reason_code: String,
    pub has_key: bool,
    pub today: String,
}

pub fn plan_label(plan: &str) -> &'static str {
    match plan {
        "pro" => "حرفه‌ای",
        "enterprise" => "فروشگاهی",
        _ => "رایگان",
    }
}

fn base32_encode(data: &[u8]) -> String {
    const ALPHABET: &[u8; 32] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
    let mut out = String::new();
    let mut buffer: u32 = 0;
    let mut bits = 0u32;
    for &b in data {
        buffer = (buffer << 8) | b as u32;
        bits += 8;
        while bits >= 5 {
            bits -= 5;
            out.push(ALPHABET[((buffer >> bits) & 31) as usize] as char);
        }
    }
    if bits > 0 {
        out.push(ALPHABET[((buffer << (5 - bits)) & 31) as usize] as char);
    }
    out
}

pub fn short_hash(v: &str) -> String {
    let mut hasher = Sha256::new();
    hasher.update(format!("hb-hw-v1|{}", v).as_bytes());
    let sum = hasher.finalize();
    base32_encode(&sum[..5])
}

fn read_trimmed(path: &str) -> String {
    std::fs::read_to_string(path).map(|s| s.trim().to_string()).unwrap_or_default()
}

pub fn hardware_components() -> [String; 3] {
    if let Ok(ov) = std::env::var("HARMONY_HW") {
        let ov = ov.trim().to_string();
        if !ov.is_empty() {
            let parts: Vec<&str> = ov.split(',').collect();
            let mut out = [String::new(), String::new(), String::new()];
            for i in 0..3 {
                if i < parts.len() {
                    out[i] = parts[i].to_string();
                }
                if out[i].is_empty() {
                    out[i] = format!("missing-{}", (b'a' + i as u8) as char);
                }
            }
            return out;
        }
    }
    let mut machine_id = read_trimmed("/etc/machine-id");
    if machine_id.is_empty() {
        machine_id = read_trimmed("/var/lib/dbus/machine-id");
    }
    let mut board = read_trimmed("/sys/class/dmi/id/product_uuid");
    if board.is_empty() {
        board = read_trimmed("/sys/class/dmi/id/board_serial");
    }
    if board.is_empty() {
        board = read_trimmed("/sys/firmware/devicetree/base/serial-number");
    }
    if board.is_empty() {
        board = format!("board-fallback-{}", machine_id);
    }
    let mut disk = String::new();
    if let Ok(entries) = std::fs::read_dir("/sys/block") {
        let mut names: Vec<String> = Vec::new();
        for e in entries.flatten() {
            let n = e.file_name().to_string_lossy().to_string();
            if n.starts_with("loop") || n.starts_with("ram") || n.starts_with("zram") || n.starts_with("sr") {
                continue;
            }
            names.push(n);
        }
        names.sort();
        for n in names {
            let mut cands = vec![
                format!("/sys/block/{}/device/serial", n),
                format!("/sys/block/{}/serial", n),
                format!("/sys/block/{}/device/wwid", n),
            ];
            if n == "nvme0n1" {
                cands.push("/sys/class/dmi/id/product_uuid".to_string());
            }
            let mut found = String::new();
            for c in cands {
                let v = read_trimmed(&c);
                if !v.is_empty() {
                    found = format!("{}-{}", n, v);
                    break;
                }
            }
            if !found.is_empty() {
                disk = found;
                break;
            }
        }
    }
    if disk.is_empty() {
        disk = format!("disk-fallback-{}", machine_id);
    }
    let mut mac = String::new();
    if let Ok(entries) = std::fs::read_dir("/sys/class/net") {
        let mut names: Vec<String> = Vec::new();
        for e in entries.flatten() {
            let n = e.file_name().to_string_lossy().to_string();
            if n != "lo" {
                names.push(n);
            }
        }
        names.sort();
        for n in names {
            let v = read_trimmed(&format!("/sys/class/net/{}/address", n));
            if !v.is_empty() && v != "00:00:00:00:00:00" {
                mac = v;
                break;
            }
        }
    }
    if mac.is_empty() {
        mac = format!("mac-fallback-{}", machine_id);
    }
    [board, disk, mac]
}

impl App {
    pub fn device_codes(&self) -> [String; 3] {
        let comp = hardware_components();
        [short_hash(&comp[0]), short_hash(&comp[1]), short_hash(&comp[2])]
    }

    pub fn device_code(&self) -> String {
        let c = self.device_codes();
        format!("{}-{}-{}", c[0], c[1], c[2])
    }

    pub fn evaluate_license(&self) -> LicenseStatus {
        let today = crate::jalali::today_jalali();
        let mut st = LicenseStatus {
            plan: "free".into(),
            plan_label: String::new(),
            name: String::new(),
            exp: String::new(),
            device_code: self.device_code(),
            used: 0,
            limit: FREE_MONTHLY_INVOICE_LIMIT,
            remaining: 0,
            read_only: false,
            reason: String::new(),
            reason_code: String::new(),
            has_key: false,
            today: today.clone(),
        };
        let key = self.get_setting("license_key").trim().to_string();
        let mut reason_code = String::new();
        let mut reason = String::new();
        if !key.is_empty() {
            st.has_key = true;
            match verify_license_key(&key) {
                Err(_) => {
                    reason_code = "BAD_KEY".into();
                    reason = "کلید نصب ذخیره‌شده معتبر نیست. لطفاً کلید را دوباره وارد کنید.".into();
                }
                Ok(p) => {
                    let codes = self.device_codes();
                    let mut matched = 0;
                    for i in 0..3 {
                        if !p.h[i].is_empty() && p.h[i] == codes[i] {
                            matched += 1;
                        }
                    }
                    if matched < 2 {
                        reason_code = "HW_MISMATCH".into();
                        reason = "کلید نصب با این دستگاه هماهنگ نیست (بیش از یک قطعه سخت‌افزار عوض شده است).".into();
                    } else if !p.exp.is_empty() && p.exp < st.today {
                        reason_code = "EXPIRED".into();
                        reason = format!("اعتبار کلید نصب در تاریخ {} پایان یافته است.", p.exp);
                    } else {
                        st.plan = p.plan.clone();
                        st.exp = p.exp.clone();
                        st.name = p.name.clone();
                    }
                }
            }
        }
        let month = crate::jalali::jalali_month(&st.today);
        let used: i64 = self
            .lock_conn()
            .query_row(
                "SELECT COUNT(*) FROM sales WHERE doc_type='invoice' AND status='confirmed' AND substr(date,1,7)=?",
                params![month],
                |r| r.get(0),
            )
            .unwrap_or(0);
        st.used = used;
        st.plan_label = plan_label(&st.plan).to_string();
        if st.plan == "free" {
            if used >= FREE_MONTHLY_INVOICE_LIMIT {
                st.read_only = true;
                if reason_code.is_empty() {
                    reason_code = "FREE_LIMIT".into();
                    reason = "سقف ۵۰ فاکتور در ماه برای پلن رایگان پر شده است. برنامه تا اول ماه بعد فقط‌خواندنی است.".into();
                } else {
                    reason = format!("{} سقف ۵۰ فاکتور ماهانه پلن رایگان هم پر شده و برنامه تا اول ماه بعد فقط‌خواندنی است.", reason);
                }
            }
            st.remaining = if used < FREE_MONTHLY_INVOICE_LIMIT { FREE_MONTHLY_INVOICE_LIMIT - used } else { 0 };
        }
        st.reason_code = reason_code;
        st.reason = reason;
        st
    }

    pub fn is_read_only(&self) -> (bool, String) {
        let st = self.evaluate_license();
        (st.read_only, st.reason)
    }
}

pub fn status_json(st: &LicenseStatus) -> Value {
    json!({
        "plan": st.plan,
        "plan_label": st.plan_label,
        "name": st.name,
        "exp": st.exp,
        "device_code": st.device_code,
        "used": st.used,
        "limit": st.limit,
        "remaining": st.remaining,
        "read_only": st.read_only,
        "reason": st.reason,
        "reason_code": st.reason_code,
        "has_key": st.has_key,
        "today": st.today,
    })
}

fn public_key() -> Result<[u8; 32], crate::util::ApiError> {
    let raw = hex_decode(EMBEDDED_PUBLIC_KEY.trim())
        .ok_or_else(|| errf(500, "NO_PUBLIC_KEY", "کلید عمومی برنامه تنظیم نشده است"))?;
    if raw.len() != 32 {
        return Err(errf(500, "NO_PUBLIC_KEY", "کلید عمومی برنامه تنظیم نشده است"));
    }
    let mut out = [0u8; 32];
    out.copy_from_slice(&raw);
    Ok(out)
}

fn hex_decode(s: &str) -> Option<Vec<u8>> {
    if s.len() % 2 != 0 {
        return None;
    }
    let mut out = Vec::with_capacity(s.len() / 2);
    let b = s.as_bytes();
    for i in (0..b.len()).step_by(2) {
        let hi = (b[i] as char).to_digit(16)? as u8;
        let lo = (b[i + 1] as char).to_digit(16)? as u8;
        out.push(hi * 16 + lo);
    }
    Some(out)
}

pub fn verify_license_key(key: &str) -> Result<LicensePayload, crate::util::ApiError> {
    let key: String = key
        .trim()
        .chars()
        .filter(|c| *c != '\n' && *c != '\r' && *c != ' ')
        .collect();
    if !key.starts_with("HB1.") {
        return Err(errf(400, "BAD_KEY", "کلید نصب نامعتبر است"));
    }
    let parts: Vec<&str> = key.split('.').collect();
    if parts.len() != 3 {
        return Err(errf(400, "BAD_KEY", "کلید نصب نامعتبر است"));
    }
    let payload_raw = URL_SAFE_NO_PAD.decode(parts[1]).map_err(|_| errf(400, "BAD_KEY", "کلید نصب نامعتبر است"))?;
    let sig_raw = URL_SAFE_NO_PAD.decode(parts[2]).map_err(|_| errf(400, "BAD_KEY", "کلید نصب نامعتبر است"))?;
    if sig_raw.len() != 64 {
        return Err(errf(400, "BAD_KEY", "کلید نصب نامعتبر است"));
    }
    let pub_bytes = public_key()?;
    let vk = VerifyingKey::from_bytes(&pub_bytes).map_err(|_| errf(500, "NO_PUBLIC_KEY", "کلید عمومی برنامه تنظیم نشده است"))?;
    let mut sig_arr = [0u8; 64];
    sig_arr.copy_from_slice(&sig_raw);
    let sig = Signature::from_bytes(&sig_arr);
    if vk.verify_strict(parts[1].as_bytes(), &sig).is_err() {
        return Err(errf(400, "BAD_SIGNATURE", "امضای کلید نصب معتبر نیست"));
    }
    let v: Value = serde_json::from_slice(&payload_raw).map_err(|_| errf(400, "BAD_KEY", "کلید نصب نامعتبر است"))?;
    let pv = v.get("v").and_then(|x| x.as_i64()).unwrap_or(0);
    let plan = jstr(&v, "plan");
    let name = jstr(&v, "name");
    let exp = jstr(&v, "exp");
    let iat = v.get("iat").and_then(|x| x.as_i64()).unwrap_or(0);
    let mut h = [String::new(), String::new(), String::new()];
    if let Some(arr) = v.get("h").and_then(|x| x.as_array()) {
        for (i, item) in arr.iter().take(3).enumerate() {
            h[i] = item.as_str().unwrap_or("").to_string();
        }
    }
    if pv != 1 {
        return Err(errf(400, "BAD_KEY", "کلید نصب نامعتبر است"));
    }
    if plan != "pro" && plan != "enterprise" {
        return Err(errf(400, "BAD_KEY", "پلن کلید نصب نامعتبر است"));
    }
    if !exp.is_empty() && crate::jalali::normalize_jalali(&exp).is_err() {
        return Err(errf(400, "BAD_KEY", "تاریخ انقضای کلید نامعتبر است"));
    }
    Ok(LicensePayload { v: pv, plan, name, exp, h, iat })
}

fn handle_license_status(app: &App, _req: &Req) -> AResult<Out> {
    ok(status_json(&app.evaluate_license()))
}

fn handle_license_activate(app: &App, req: &Req) -> AResult<Out> {
    if !app.is_setup_done() {
        return Err(errf(409, "NOT_SETUP", "ابتدا برنامه را راه‌اندازی کنید"));
    }
    let v = req.json()?;
    let key = jstr(&v, "key");
    let p = verify_license_key(&key)?;
    let codes = app.device_codes();
    let mut matched = 0;
    for i in 0..3 {
        if !p.h[i].is_empty() && p.h[i] == codes[i] {
            matched += 1;
        }
    }
    if matched < 2 {
        return Err(errf(400, "HW_MISMATCH", format!("این کلید برای دستگاه دیگری صادر شده است. کد دستگاه: {}", app.device_code())));
    }
    if !p.exp.is_empty() && p.exp < crate::jalali::today_jalali() {
        return Err(errf(400, "EXPIRED", "اعتبار این کلید به پایان رسیده است"));
    }
    let clean: String = key
        .trim()
        .chars()
        .filter(|c| *c != '\n' && *c != '\r' && *c != ' ')
        .collect();
    app.set_setting("license_key", &clean)?;
    let _ = app.set_setting("license_plan", &p.plan);
    let _ = app.set_setting("license_exp", &p.exp);
    let _ = app.set_setting("license_name", &p.name);
    let _ = app.set_setting("license_hwid", &app.device_code());
    app.audit(0, "license_activate", "license", 0, &format!("{} / {}", p.plan, p.name));
    ok(status_json(&app.evaluate_license()))
}

fn handle_license_remove(app: &App, req: &Req) -> AResult<Out> {
    let uid = req.user().id;
    app.with_tx(|tx| {
        app.set_setting_tx(tx, "license_key", "")?;
        Ok(())
    })?;
    app.audit(uid, "license_remove", "license", 0, "");
    ok(status_json(&app.evaluate_license()))
}

pub fn routes() -> Vec<Route> {
    vec![
        Route::public("GET", "/api/license", handle_license_status),
        Route::public("POST", "/api/license/activate", handle_license_activate),
        Route::always("DELETE", "/api/license", handle_license_remove, &["admin"]),
    ]
}

