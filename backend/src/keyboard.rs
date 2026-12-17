use serde_json::{json, Value};
use std::process::Command;
use std::sync::{Mutex, OnceLock};

use crate::app::App;
use crate::util::{errf, ok, AResult, Out, Req, Route};

struct KbState {
    active: String,
    option: String,
}

fn kb_state() -> &'static Mutex<KbState> {
    static STATE: OnceLock<Mutex<KbState>> = OnceLock::new();
    STATE.get_or_init(|| Mutex::new(KbState { active: "fa".into(), option: "grp:alt_shift_toggle".into() }))
}

fn kb_display() -> String {
    match std::env::var("DISPLAY") {
        Ok(d) if !d.is_empty() => d,
        _ => ":0".into(),
    }
}

fn find_in_path(name: &str) -> Option<String> {
    let path = std::env::var_os("PATH")?;
    for dir in std::env::split_paths(&path) {
        let full = dir.join(name);
        if full.is_file() {
            return Some(full.to_string_lossy().to_string());
        }
    }
    None
}

fn kb_available() -> bool {
    cfg!(target_os = "linux") && find_in_path("setxkbmap").is_some()
}

fn kb_apply(active: &str) -> AResult<()> {
    let layout = if active == "en" { "us,ir" } else { "ir,us" };
    let option = kb_state().lock().unwrap_or_else(|e| e.into_inner()).option.clone();
    let bin = find_in_path("setxkbmap").unwrap_or_else(|| "setxkbmap".into());
    let out = Command::new(bin)
        .args(["-display", &kb_display(), "-layout", layout, "-option", &option])
        .env("DISPLAY", kb_display())
        .output();
    match out {
        Ok(o) if o.status.success() => Ok(()),
        Ok(o) => {
            let msg = format!("{}{}", String::from_utf8_lossy(&o.stdout), String::from_utf8_lossy(&o.stderr));
            Err(errf(500, "KEYBOARD", format!("تغییر زبان صفحه‌کلید ناموفق بود: {}", msg.trim())))
        }
        Err(_) => Err(errf(500, "KEYBOARD", "تغییر زبان صفحه‌کلید ناموفق بود")),
    }
}

fn kb_toggle() -> AResult<String> {
    let mut st = kb_state().lock().unwrap_or_else(|e| e.into_inner());
    let next = if st.active == "en" { "fa" } else { "en" };
    let using_xdotool = cfg!(target_os = "linux") && find_in_path("xdotool").is_some();
    if using_xdotool {
        let bin = find_in_path("xdotool").unwrap_or_else(|| "xdotool".into());
        let okk = Command::new(bin)
            .args(["key", "--clearmodifiers", "alt+shift"])
            .env("DISPLAY", kb_display())
            .status()
            .map(|s| s.success())
            .unwrap_or(false);
        if !okk {
            drop(st);
            kb_apply(next)?;
            let mut st = kb_state().lock().unwrap_or_else(|e| e.into_inner());
            st.active = next.to_string();
            return Ok(next.to_string());
        }
    } else {
        drop(st);
        kb_apply(next)?;
        let mut st = kb_state().lock().unwrap_or_else(|e| e.into_inner());
        st.active = next.to_string();
        return Ok(next.to_string());
    }
    st.active = next.to_string();
    Ok(next.to_string())
}

fn handle_keyboard(_app: &App, _req: &Req) -> AResult<Out> {
    let layout = kb_state().lock().unwrap_or_else(|e| e.into_inner()).active.clone();
    ok(json!({"available": kb_available(), "layout": layout}))
}

fn handle_keyboard_toggle(_app: &App, _req: &Req) -> AResult<Out> {
    if !kb_available() {
        let layout = kb_state().lock().unwrap_or_else(|e| e.into_inner()).active.clone();
        return ok(json!({"available": false, "layout": layout}));
    }
    let layout = kb_toggle()?;
    let _: Value = json!({});
    ok(json!({"available": true, "layout": layout}))
}

pub fn routes() -> Vec<Route> {
    const ALL: &[&str] = &["admin", "cashier", "warehouse", "accountant"];
    vec![
        Route::always("GET", "/api/keyboard", handle_keyboard, ALL),
        Route::always("POST", "/api/keyboard/toggle", handle_keyboard_toggle, ALL),
    ]
}
