use aes_gcm::aead::{Aead, Payload};
use aes_gcm::{Aes256Gcm, KeyInit, Nonce};
use chrono::{Datelike, Local, Timelike};
use flate2::read::GzDecoder;
use flate2::write::GzEncoder;
use flate2::Compression;
use rand::RngCore;
use rusqlite::Connection;
use serde_json::{json, Map, Value};
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use crate::app::{now_unix, App};
use crate::jalali::{days_in_jalali_month, gregorian_to_jalali, normalize_jalali, parse_jalali, today_jalali};
use crate::util::{bad_req, errf, jarr, jbool, jf, ji, jstr, not_found, ok, AResult, Out, Req, Route};

const EDITABLE: &[(&str, &str)] = &[
    ("shop_name", "str"),
    ("shop_phone", "str"),
    ("shop_address", "text"),
    ("logo", "logo"),
    ("fiscal_start", "jalali"),
    ("tax_rate", "percent"),
    ("currency", "str"),
    ("invoice_official_prefix", "prefix"),
    ("invoice_unofficial_prefix", "prefix"),
    ("proforma_prefix", "prefix"),
    ("return_prefix", "prefix"),
    ("purchase_prefix", "prefix"),
    ("purchase_return_prefix", "prefix"),
    ("transfer_prefix", "prefix"),
    ("receipt_header", "text"),
    ("receipt_footer", "text"),
    ("printer_thermal_mode", "enum:none,usb,lan"),
    ("printer_usb_path", "str"),
    ("printer_lan_addr", "str"),
    ("printer_a4_mode", "enum:none,network,usb"),
    ("printer_a4_addr", "str"),
    ("discount_limit", "percent"),
    ("lock_minutes", "int"),
    ("require_shift", "bool"),
    ("allow_negative_stock", "bool"),
    ("industry_template", "str"),
    ("printer_codepage", "int"),
    ("printer_qr", "bool"),
];

fn rule_for(k: &str) -> Option<&'static str> {
    EDITABLE.iter().find(|(key, _)| *key == k).map(|(_, r)| *r)
}

fn to_float(v: &Value) -> Option<f64> {
    match v {
        Value::Number(n) => n.as_f64(),
        Value::String(s) => s.trim().parse::<f64>().ok(),
        _ => None,
    }
}

fn value_to_string(v: &Value) -> String {
    match v {
        Value::String(s) => s.clone(),
        Value::Null => String::new(),
        Value::Bool(b) => b.to_string(),
        Value::Number(n) => n.to_string(),
        Value::Array(_) | Value::Object(_) => v.to_string(),
    }
}

fn handle_get_settings(app: &App, _req: &Req) -> AResult<Out> {
    let mut m = app.settings_map();
    m.remove("jwt_secret");
    m.remove("license_key");
    m.remove("license_grace_logged");
    let mut obj = Map::new();
    for (k, v) in m {
        obj.insert(k, Value::String(v));
    }
    ok(Value::Object(obj))
}

fn handle_update_settings(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let Some(obj) = v.as_object() else {
        return Err(bad_req("ساختار داده ارسالی نامعتبر است"));
    };
    let mut updates: Vec<(String, String)> = Vec::new();
    for (k, raw) in obj {
        let Some(rule) = rule_for(k) else { continue };
        let sv: String;
        if rule == "str" || rule == "text" || rule == "prefix" {
            sv = value_to_string(raw).trim().to_string();
        } else if let Some(opts) = rule.strip_prefix("enum:") {
            sv = value_to_string(raw);
            if !opts.split(',').any(|x| x == sv) {
                return Err(bad_req(format!("مقدار «{}» نامعتبر است", k)));
            }
        } else if rule == "percent" {
            let f = to_float(raw);
            match f {
                Some(f) if (0.0..=100.0).contains(&f) => sv = format!("{}", f),
                _ => return Err(bad_req(format!("مقدار «{}» باید عددی بین ۰ تا ۱۰۰ باشد", k))),
            }
        } else if rule == "int" {
            let f = to_float(raw);
            match f {
                Some(f) if (0.0..=100000.0).contains(&f) => sv = format!("{}", f as i64),
                _ => return Err(bad_req(format!("مقدار «{}» نامعتبر است", k))),
            }
        } else if rule == "bool" {
            let b = match raw {
                Value::Bool(b) => *b,
                Value::String(s) => s.trim() == "1" || s.trim() == "true",
                Value::Number(n) => n.as_i64().unwrap_or(0) != 0,
                _ => false,
            };
            sv = if b { "1".into() } else { "0".into() };
        } else if rule == "jalali" {
            sv = normalize_jalali(&value_to_string(raw)).map_err(|_| bad_req("تاریخ شروع سال مالی نامعتبر است"))?;
        } else if rule == "logo" {
            sv = value_to_string(raw);
            if sv.len() > 3_000_000 {
                return Err(bad_req("حجم لوگو بیش از حد مجاز است"));
            }
            if !sv.is_empty() && !sv.starts_with("data:image/") {
                return Err(bad_req("فرمت لوگو نامعتبر است"));
            }
        } else {
            continue;
        }
        updates.push((k.clone(), sv));
    }
    if updates.is_empty() {
        return Err(bad_req("هیچ تنظیم معتبری ارسال نشد"));
    }
    let fiscal_start = updates.iter().find(|(k, _)| k == "fiscal_start").map(|(_, v)| v.clone());
    app.with_tx(|tx| {
        for (k, v) in &updates {
            app.set_setting_tx(tx, k, v)?;
        }
        if let Some(fs) = &fiscal_start {
            if let Ok((jy, _, _)) = parse_jalali(fs) {
                let fe = normalize_jalali(&format!("{:04}/12/{:02}", jy, days_in_jalali_month(jy, 12))).unwrap_or_default();
                let cnt: i64 = tx.query_row("SELECT COUNT(*) FROM fiscal_years WHERE start_date=?", rusqlite::params![fs], |r| r.get(0)).unwrap_or(0);
                if cnt == 0 {
                    tx.execute(
                        "INSERT INTO fiscal_years(title,start_date,end_date,closed) VALUES(?,?,?,0)",
                        rusqlite::params![format!("سال مالی {}", &fs[..4]), fs, fe],
                    )?;
                }
            }
        }
        Ok(())
    })?;
    app.audit(req.user().id, "update_settings", "settings", 0, "");
    ok(json!({"ok": true}))
}

pub fn list_usb_drives(app: &App) -> Vec<Value> {
    let mut out: Vec<Value> = Vec::new();
    let roots: Vec<String> = match std::env::var("HARMONY_USB_DIR") {
        Ok(ov) if !ov.trim().is_empty() => vec![ov.trim().to_string()],
        _ => vec!["/media".into(), "/run/media".into(), "/mnt".into()],
    };
    let mut seen: std::collections::HashSet<String> = std::collections::HashSet::new();
    let _ = app;
    for root in roots {
        let Ok(entries) = std::fs::read_dir(&root) else { continue };
        for e in entries.flatten() {
            let p = e.path();
            if !p.is_dir() {
                continue;
            }
            let name = e.file_name().to_string_lossy().to_string();
            let p_str = p.to_string_lossy().replace('\\', "/");
            let mut has_sub = false;
            if let Ok(sub) = std::fs::read_dir(&p) {
                for s in sub.flatten() {
                    if s.path().is_dir() {
                        has_sub = true;
                        let sp = s.path().to_string_lossy().replace('\\', "/");
                        if seen.insert(sp.clone()) {
                            out.push(describe_usb_dir(&sp, &s.file_name().to_string_lossy()));
                        }
                    }
                }
            }
            if !has_sub && seen.insert(p_str.clone()) {
                out.push(describe_usb_dir(&p_str, &name));
            }
        }
    }
    out
}

fn describe_usb_dir(p: &str, name: &str) -> Value {
    let mut files: Vec<String> = Vec::new();
    if let Ok(entries) = std::fs::read_dir(p) {
        for e in entries.flatten() {
            let n = e.file_name().to_string_lossy().to_string();
            if e.path().is_file() && n.to_lowercase().ends_with(".hbb") {
                files.push(n);
            }
        }
    }
    json!({"path": p, "name": name, "free": "", "files": files})
}

fn handle_list_usb(app: &App, _req: &Req) -> AResult<Out> {
    ok(Value::Array(list_usb_drives(app)))
}

fn handle_system_info(app: &App, _req: &Req) -> AResult<Out> {
    let host = std::fs::read_to_string("/proc/sys/kernel/hostname")
        .map(|s| s.trim().to_string())
        .ok()
        .filter(|s| !s.is_empty())
        .or_else(|| std::env::var("COMPUTERNAME").ok())
        .unwrap_or_default();
    let os = std::env::consts::OS;
    let arch = match std::env::consts::ARCH {
        "x86_64" => "amd64",
        "aarch64" => "arm64",
        "x86" => "386",
        other => other,
    };
    ok(json!({
        "version": app.version,
        "hostname": host,
        "os": os,
        "arch": arch,
        "started_at": app.started_at,
        "today": today_jalali(),
        "device_code": app.device_code(),
        "data_dir": app.data_dir.to_string_lossy(),
    }))
}

fn handle_power(app: &App, req: &Req) -> AResult<Out> {
    let action = req.param("action");
    if action != "shutdown" && action != "reboot" {
        return Err(bad_req("عملیات نامعتبر است"));
    }
    app.audit(req.user().id, &format!("system_{}", action), "system", 0, "");
    let act = action.clone();
    std::thread::spawn(move || {
        std::thread::sleep(Duration::from_millis(700));
        if std::env::var("HARMONY_NO_POWER").map(|v| v == "1").unwrap_or(false) || cfg!(target_os = "windows") {
            return;
        }
        let cmd = if act == "reboot" { "reboot" } else { "poweroff" };
        let _ = std::process::Command::new("systemctl").arg(cmd).status();
    });
    ok(json!({"ok": true, "action": action}))
}

const BACKUP_MAGIC: &[u8] = b"HBBACK1\n";
const SQLITE_MAGIC: &[u8] = b"SQLite format 3\0";

pub fn snapshot_db(app: &App) -> AResult<Vec<u8>> {
    let dir = app.db_path.parent().unwrap_or(Path::new("."));
    let tmp = dir.join(format!("hb-snap-{}-{}.db", std::process::id(), now_unix()));
    let tmp_str = tmp.to_string_lossy().to_string();
    {
        let conn = app.lock_conn();
        conn.execute("VACUUM INTO ?1", rusqlite::params![tmp_str]).map_err(|e| errf(500, "INTERNAL", format!("snapshot: {}", e)))?;
    }
    let raw = std::fs::read(&tmp)?;
    let _ = std::fs::remove_file(&tmp);
    let mut enc = GzEncoder::new(Vec::new(), Compression::default());
    enc.write_all(&raw)?;
    Ok(enc.finish()?)
}

fn encrypt_backup(plain: &[u8], password: &str) -> AResult<Vec<u8>> {
    let mut salt = [0u8; 16];
    let mut nonce = [0u8; 12];
    rand::thread_rng().fill_bytes(&mut salt);
    rand::thread_rng().fill_bytes(&mut nonce);
    let mut key = [0u8; 32];
    let params = scrypt::Params::new(15, 8, 1, 32).map_err(|e| errf(500, "INTERNAL", format!("scrypt: {}", e)))?;
    scrypt::scrypt(password.as_bytes(), &salt, &params, &mut key).map_err(|e| errf(500, "INTERNAL", format!("scrypt: {}", e)))?;
    let cipher = Aes256Gcm::new_from_slice(&key).map_err(|_| errf(500, "INTERNAL", "aes key"))?;
    let ciphertext = cipher
        .encrypt(Nonce::from_slice(&nonce), Payload { msg: plain, aad: BACKUP_MAGIC })
        .map_err(|_| errf(500, "INTERNAL", "encrypt error"))?;
    let mut out = Vec::with_capacity(BACKUP_MAGIC.len() + 16 + 12 + ciphertext.len());
    out.extend_from_slice(BACKUP_MAGIC);
    out.extend_from_slice(&salt);
    out.extend_from_slice(&nonce);
    out.extend_from_slice(&ciphertext);
    Ok(out)
}

fn decrypt_backup(data: &[u8], password: &str) -> AResult<Vec<u8>> {
    if !data.starts_with(BACKUP_MAGIC) {
        return Err(bad_req("فایل پشتیبان نامعتبر است"));
    }
    let rest = &data[BACKUP_MAGIC.len()..];
    if rest.len() < 16 + 12 + 16 {
        return Err(bad_req("فایل پشتیبان نامعتبر است"));
    }
    let salt = &rest[..16];
    let nonce = &rest[16..28];
    let cipher_text = &rest[28..];
    let mut key = [0u8; 32];
    let params = scrypt::Params::new(15, 8, 1, 32).map_err(|e| errf(500, "INTERNAL", format!("scrypt: {}", e)))?;
    scrypt::scrypt(password.as_bytes(), salt, &params, &mut key).map_err(|e| errf(500, "INTERNAL", format!("scrypt: {}", e)))?;
    let cipher = Aes256Gcm::new_from_slice(&key).map_err(|_| errf(500, "INTERNAL", "aes key"))?;
    let plain = cipher
        .decrypt(Nonce::from_slice(nonce), Payload { msg: cipher_text, aad: BACKUP_MAGIC })
        .map_err(|_| errf(400, "BAD_BACKUP_PASSWORD", "رمز فایل پشتیبان اشتباه است یا فایل خراب است"))?;
    let mut gz = GzDecoder::new(&plain[..]);
    let mut raw = Vec::new();
    gz.take(1 << 30).read_to_end(&mut raw).map_err(|_| bad_req("فایل پشتیبان خراب است"))?;
    if !raw.starts_with(SQLITE_MAGIC) {
        return Err(bad_req("محتوای فایل پشتیبان معتبر نیست"));
    }
    Ok(raw)
}

fn restore_from_bytes(app: &App, raw: &[u8]) -> AResult<()> {
    if !raw.starts_with(SQLITE_MAGIC) {
        return Err(bad_req("فایل پشتیبان معتبر نیست"));
    }
    let dir = app.db_path.parent().unwrap_or(Path::new("."));
    let pre = dir.join("harmonybill.pre-restore.db");
    let _ = std::fs::copy(&app.db_path, &pre);
    let _ = std::fs::remove_file(format!("{}-wal", app.db_path.to_string_lossy()));
    let _ = std::fs::remove_file(format!("{}-shm", app.db_path.to_string_lossy()));
    let mut guard = app.lock_conn();
    // close old connection before replacing the database file
    let placeholder = Connection::open_in_memory()?;
    let old = std::mem::replace(&mut *guard, placeholder);
    drop(old);
    std::fs::write(&app.db_path, raw)?;
    let new_conn = crate::db::open_db(&app.db_path)?;
    let secret: String = new_conn
        .query_row("SELECT value FROM settings WHERE key='jwt_secret'", [], |r| r.get(0))
        .unwrap_or_default();
    *guard = new_conn;
    drop(guard);
    *app.lock_secret() = secret.into_bytes();
    Ok(())
}

fn handle_backup_export(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let password = jstr(&v, "password");
    let usb = jbool(&v, "usb");
    if password.chars().count() < 4 {
        return Err(bad_req("رمز فایل پشتیبان باید حداقل ۴ کاراکتر باشد"));
    }
    let snap = snapshot_db(app)?;
    let enc = encrypt_backup(&snap, &password)?;
    let now = Local::now();
    let (jy, jm, jd) = gregorian_to_jalali(now.year() as i64, now.month() as i64, now.day() as i64);
    let fname = format!(
        "HarmonyBill-backup-{:04}{:02}{:02}-{:02}{:02}{:02}.hbb",
        jy, jm, jd, now.hour(), now.minute(), now.second()
    );
    if usb {
        let drives = list_usb_drives(app);
        if drives.is_empty() {
            return Err(bad_req("هیچ حافظه USB متصلی پیدا نشد"));
        }
        let dpath = drives[0].get("path").and_then(|x| x.as_str()).unwrap_or("");
        let target = PathBuf::from(dpath).join(&fname);
        std::fs::write(&target, &enc).map_err(|e| errf(500, "USB_WRITE", format!("نوشتن روی USB ناموفق بود: {}", e)))?;
        app.audit(req.user().id, "backup_usb", "backup", 0, &fname);
        return ok(json!({"ok": true, "filename": fname, "size": enc.len(), "usb_path": target.to_string_lossy()}));
    }
    app.audit(req.user().id, "backup_download", "backup", 0, &fname);
    Ok(Out::Raw {
        status: 200,
        headers: vec![
            ("Content-Type".into(), "application/octet-stream".into()),
            ("Content-Disposition".into(), format!("attachment; filename=\"{}\"", fname)),
            ("Content-Length".into(), enc.len().to_string()),
        ],
        body: enc,
    })
}

fn handle_backup_restore_upload(app: &App, req: &Req) -> AResult<Out> {
    let mut password = req.header("X-Backup-Password");
    if password.is_empty() {
        password = req.q("password");
    }
    if password.is_empty() {
        return Err(bad_req("رمز فایل پشتیبان را وارد کنید"));
    }
    let raw = decrypt_backup(&req.body, &password)?;
    restore_from_bytes(app, &raw)?;
    ok(json!({"ok": true}))
}

fn clean_abs(p: &str) -> String {
    let path = Path::new(p);
    match std::fs::canonicalize(path) {
        Ok(c) => c.to_string_lossy().replace('\\', "/"),
        Err(_) => p.replace('\\', "/").trim_end_matches('/').to_string(),
    }
}

fn handle_backup_restore_file(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let password = jstr(&v, "password");
    let path = jstr(&v, "path");
    if password.is_empty() || path.is_empty() {
        return Err(bad_req("رمز و مسیر فایل پشتیبان الزامی است"));
    }
    let clean = clean_abs(&path);
    let mut allowed = false;
    for d in list_usb_drives(app) {
        let dp = d.get("path").and_then(|x| x.as_str()).unwrap_or("");
        for f in jarr(&d, "files") {
            let fp = PathBuf::from(dp).join(f.as_str().unwrap_or(""));
            if clean_abs(&fp.to_string_lossy()) == clean {
                allowed = true;
                break;
            }
        }
    }
    if !allowed {
        return Err(bad_req("فایل انتخاب‌شده در حافظه USB پیدا نشد"));
    }
    let data = std::fs::read(&clean)?;
    let raw = decrypt_backup(&data, &password)?;
    restore_from_bytes(app, &raw)?;
    ok(json!({"ok": true}))
}

pub fn routes() -> Vec<Route> {
    const ALL: &[&str] = &["admin", "cashier", "warehouse", "accountant"];
    const ADMIN: &[&str] = &["admin"];
    vec![
        Route::get("/api/settings", handle_get_settings, ALL),
        Route::put("/api/settings", handle_update_settings, ADMIN),
        Route::get("/api/system/info", handle_system_info, ALL),
        Route::get("/api/system/usb", handle_list_usb, ADMIN),
        Route::always("POST", "/api/system/{action}", handle_power, ADMIN),
        Route::always("POST", "/api/backup/export", handle_backup_export, ADMIN),
        Route::always("POST", "/api/backup/restore/upload", handle_backup_restore_upload, ADMIN),
        Route::always("POST", "/api/backup/restore/file", handle_backup_restore_file, ADMIN),
    ]
}

