use serde_json::{json, Value};
use std::io::Write;
use std::net::{TcpStream, ToSocketAddrs};
use std::time::Duration;

use crate::app::App;
use crate::sales::sale_detail;
use crate::util::{bad_req, errf, ji, jstr, ok, AResult, Out, Req, Route};

const ALL: &[&str] = &["admin", "cashier", "warehouse", "accountant"];

fn encode_cp1256(s: &str) -> Vec<u8> {
    let (cow, _, _) = encoding_rs::WINDOWS_1256.encode(s);
    cow.into_owned()
}

fn format_money(v: f64) -> String {
    let neg = v < 0.0;
    let v = if neg { -v } else { v };
    let n = crate::util::round2(v) as i64;
    let s = n.abs().to_string();
    let mut parts: Vec<String> = Vec::new();
    let mut cur = s.as_str();
    while cur.len() > 3 {
        parts.insert(0, cur[cur.len() - 3..].to_string());
        cur = &cur[..cur.len() - 3];
    }
    parts.insert(0, cur.to_string());
    let mut res = parts.join(",");
    if neg {
        res = format!("-{}", res);
    }
    res
}

fn format_qty(v: f64) -> String {
    if v == (v as i64) as f64 {
        return (v as i64).to_string();
    }
    let s = format!("{:.3}", v);
    let s = s.trim_end_matches('0').trim_end_matches('.');
    s.to_string()
}

fn append_qr(b: &mut Vec<u8>, data: &str) {
    let d = data.as_bytes();
    b.extend_from_slice(&[0x1D, 0x28, 0x6B, 0x04, 0x00, 0x31, 0x41, 0x32, 0x00]);
    b.extend_from_slice(&[0x1D, 0x28, 0x6B, 0x03, 0x00, 0x31, 0x43, 0x05]);
    b.extend_from_slice(&[0x1D, 0x28, 0x6B, 0x03, 0x00, 0x31, 0x44, 0x31]);
    let l = d.len() + 3;
    b.extend_from_slice(&[0x1D, 0x28, 0x6B, (l & 0xff) as u8, ((l >> 8) & 0xff) as u8, 0x31, 0x50, 0x30]);
    b.extend_from_slice(d);
    b.extend_from_slice(&[0x1D, 0x28, 0x6B, 0x03, 0x00, 0x31, 0x51, 0x30]);
    b.push(b'\n');
}

fn build_receipt(app: &App, s: &Value) -> Vec<u8> {
    let settings = app.settings_map();
    let get = |k: &str| settings.get(k).cloned().unwrap_or_default();
    let mut b: Vec<u8> = Vec::new();
    b.extend_from_slice(&[0x1B, 0x40]);
    let center = |b: &mut Vec<u8>| b.extend_from_slice(&[0x1B, 0x61, 0x01]);
    let left = |b: &mut Vec<u8>| b.extend_from_slice(&[0x1B, 0x61, 0x00]);
    let line = |b: &mut Vec<u8>, t: &str| {
        b.extend_from_slice(&encode_cp1256(t));
        b.push(b'\n');
    };
    let sep = "-".repeat(42);
    let doc_type = s.get("doc_type").and_then(|v| v.as_str()).unwrap_or("");
    let title = match doc_type {
        "proforma" => "پیش‌فاکتور",
        "return" => "برگشت از فروش",
        _ => "فاکتور فروش",
    };
    let number = s.get("number").and_then(|v| v.as_str()).unwrap_or("");
    let date = s.get("date").and_then(|v| v.as_str()).unwrap_or("");
    let customer = s.get("customer_name").and_then(|v| v.as_str()).unwrap_or("");
    let user_name = s.get("user_name").and_then(|v| v.as_str()).unwrap_or("");
    let f = |k: &str| s.get(k).and_then(|v| v.as_f64()).unwrap_or(0.0);

    center(&mut b);
    b.extend_from_slice(&[0x1D, 0x21, 0x11]);
    line(&mut b, get("shop_name").trim());
    b.extend_from_slice(&[0x1D, 0x21, 0x00]);
    let ph = get("shop_phone").trim().to_string();
    if !ph.is_empty() {
        line(&mut b, &format!("تلفن: {}", ph));
    }
    let ad = get("shop_address").trim().to_string();
    if !ad.is_empty() {
        line(&mut b, &ad);
    }
    let hd = get("receipt_header").trim().to_string();
    if !hd.is_empty() {
        line(&mut b, &hd);
    }
    line(&mut b, title);
    left(&mut b);
    line(&mut b, &sep);
    line(&mut b, &format!("شماره: {}", number));
    line(&mut b, &format!("تاریخ: {}", date));
    if !customer.is_empty() {
        line(&mut b, &format!("مشتری: {}", customer));
    }
    if !user_name.is_empty() {
        line(&mut b, &format!("فروشنده: {}", user_name));
    }
    line(&mut b, &sep);
    if let Some(items) = s.get("items").and_then(|v| v.as_array()) {
        for it in items {
            let desc = it.get("description").and_then(|v| v.as_str()).unwrap_or("");
            let qty = it.get("qty").and_then(|v| v.as_f64()).unwrap_or(0.0);
            let price = it.get("unit_price").and_then(|v| v.as_f64()).unwrap_or(0.0);
            let total = it.get("total").and_then(|v| v.as_f64()).unwrap_or(0.0);
            let disc = it.get("discount").and_then(|v| v.as_f64()).unwrap_or(0.0);
            line(&mut b, desc);
            line(&mut b, &format!("  {} × {} = {}", format_qty(qty), format_money(price), format_money(total)));
            if disc > 0.0 {
                line(&mut b, &format!("  تخفیف: {}", format_money(disc)));
            }
        }
    }
    line(&mut b, &sep);
    line(&mut b, &format!("جمع اقلام: {}", format_money(f("subtotal"))));
    if f("discount") > 0.0 {
        line(&mut b, &format!("تخفیف: {}", format_money(f("discount"))));
    }
    if f("tax") > 0.0 {
        line(&mut b, &format!("مالیات ({}%): {}", format_qty(f("tax_rate")), format_money(f("tax"))));
    }
    b.extend_from_slice(&[0x1B, 0x45, 0x01]);
    line(&mut b, &format!("مبلغ کل: {}", format_money(f("total"))));
    b.extend_from_slice(&[0x1B, 0x45, 0x00]);
    if doc_type != "proforma" {
        if f("paid_cash") > 0.0 {
            line(&mut b, &format!("پرداخت نقدی: {}", format_money(f("paid_cash"))));
        }
        if f("paid_card") > 0.0 {
            line(&mut b, &format!("پرداخت کارتی: {}", format_money(f("paid_card"))));
        }
        if f("credit") > 0.0 {
            line(&mut b, &format!("نسیه: {}", format_money(f("credit"))));
        }
    }
    line(&mut b, &sep);
    if doc_type == "invoice" && get("printer_qr") == "1" {
        center(&mut b);
        append_qr(&mut b, &format!("HB|{}|{}|{:.0}", number, date, f("total")));
        left(&mut b);
    }
    center(&mut b);
    let ft = get("receipt_footer").trim().to_string();
    if !ft.is_empty() {
        line(&mut b, &ft);
    }
    line(&mut b, "HarmonyBill");
    b.extend_from_slice(&[0x0A, 0x0A, 0x0A]);
    b.extend_from_slice(&[0x1D, 0x56, 0x42, 0x00]);
    b
}

fn send_thermal(app: &App, data: &[u8]) -> AResult<()> {
    match app.get_setting("printer_thermal_mode").as_str() {
        "usb" => {
            let path = app.get_setting("printer_usb_path").trim().to_string();
            if path.is_empty() {
                return Err(bad_req("مسیر چاپگر USB تنظیم نشده است"));
            }
            let mut f = std::fs::OpenOptions::new()
                .write(true)
                .open(&path)
                .map_err(|e| errf(400, "PRINTER_ERROR", format!("ارتباط با چاپگر USB برقرار نشد: {}", e)))?;
            f.write_all(data)
                .map_err(|e| errf(400, "PRINTER_ERROR", format!("ارسال به چاپگر USB ناموفق بود: {}", e)))?;
            Ok(())
        }
        "lan" => {
            let addr = app.get_setting("printer_lan_addr").trim().to_string();
            if addr.is_empty() {
                return Err(bad_req("نشانی چاپگر شبکه تنظیم نشده است"));
            }
            let sa = addr
                .to_socket_addrs()
                .ok()
                .and_then(|mut it| it.next())
                .ok_or_else(|| errf(400, "PRINTER_ERROR", "اتصال به چاپگر شبکه برقرار نشد: آدرس نامعتبر"))?;
            let mut conn = TcpStream::connect_timeout(&sa, Duration::from_secs(3))
                .map_err(|e| errf(400, "PRINTER_ERROR", format!("اتصال به چاپگر شبکه برقرار نشد: {}", e)))?;
            let _ = conn.set_write_timeout(Some(Duration::from_secs(5)));
            conn.write_all(data)
                .map_err(|e| errf(400, "PRINTER_ERROR", format!("ارسال به چاپگر شبکه ناموفق بود: {}", e)))?;
            Ok(())
        }
        _ => Err(errf(400, "NO_PRINTER", "چاپگر حرارتی در تنظیمات انتخاب نشده است")),
    }
}

fn handle_print_thermal(app: &App, req: &Req) -> AResult<Out> {
    let v = req.json()?;
    let sale_id = ji(&v, "sale_id");
    let _ = jstr(&v, "unused");
    if sale_id <= 0 {
        return Err(bad_req("فاکتور را انتخاب کنید"));
    }
    let detail = sale_detail(&app.lock_conn(), sale_id)?;
    let data = build_receipt(app, &detail);
    send_thermal(app, &data)?;
    app.audit(req.user().id, "print_thermal", "sale", sale_id, "");
    ok(json!({"ok": true}))
}

pub fn routes() -> Vec<Route> {
    vec![Route::always("POST", "/api/print/thermal", handle_print_thermal, ALL)]
}
