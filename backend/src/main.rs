use axum::body::Body;
use axum::extract::{DefaultBodyLimit, Request, State};
use axum::response::Response;
use axum::Router;
use harmonybill::app::{build_req, dispatch_arc, error_response, static_asset, App, ResponseData};
use harmonybill::util::Route;
use std::collections::HashMap;
use std::sync::Arc;

const VERSION: &str = "1.0.0";

fn env_or(key: &str, def: &str) -> String {
    match std::env::var(key) {
        Ok(v) if !v.is_empty() => v,
        _ => def.to_string(),
    }
}

fn parse_args() -> (String, String, String, bool) {
    let mut data_dir = env_or("HARMONY_DATA", "./data");
    let mut addr = env_or("HARMONY_ADDR", "127.0.0.1:8080");
    let mut web_dir = std::env::var("HARMONY_WEB_DIR").unwrap_or_default();
    let mut show_version = false;
    let args: Vec<String> = std::env::args().skip(1).collect();
    let mut i = 0;
    while i < args.len() {
        let a = &args[i];
        if a == "--version" {
            show_version = true;
        } else if a == "--data-dir" && i + 1 < args.len() {
            i += 1;
            data_dir = args[i].clone();
        } else if let Some(v) = a.strip_prefix("--data-dir=") {
            data_dir = v.to_string();
        } else if a == "--addr" && i + 1 < args.len() {
            i += 1;
            addr = args[i].clone();
        } else if let Some(v) = a.strip_prefix("--addr=") {
            addr = v.to_string();
        } else if a == "--web-dir" && i + 1 < args.len() {
            i += 1;
            web_dir = args[i].clone();
        } else if let Some(v) = a.strip_prefix("--web-dir=") {
            web_dir = v.to_string();
        }
        i += 1;
    }
    (data_dir, addr, web_dir, show_version)
}

fn to_axum(resp: ResponseData) -> Response {
    let mut builder = Response::builder().status(resp.status);
    let mut has_ct = false;
    for (k, v) in &resp.headers {
        if k.eq_ignore_ascii_case("content-type") {
            has_ct = true;
        }
        builder = builder.header(k, v);
    }
    let _ = has_ct;
    builder.body(Body::from(resp.body)).unwrap_or_else(|_| Response::new(Body::empty()))
}

fn with_common_headers(mut resp: Response, path: &str) -> Response {
    let h = resp.headers_mut();
    h.insert("X-Content-Type-Options", "nosniff".parse().unwrap());
    h.insert("X-Frame-Options", "SAMEORIGIN".parse().unwrap());
    h.insert("Referrer-Policy", "same-origin".parse().unwrap());
    if path.starts_with("/api/") {
        h.insert("Cache-Control", "no-store".parse().unwrap());
    }
    resp
}

async fn handle(State((app, routes)): State<(Arc<App>, Arc<Vec<Route>>)>, request: Request) -> Response {
    let (parts, body) = request.into_parts();
    let path = parts.uri.path().to_string();
    let query = parts.uri.query().unwrap_or("").to_string();
    let bytes = axum::body::to_bytes(body, 700 * 1024 * 1024).await.unwrap_or_default();
    let mut headers: HashMap<String, String> = HashMap::new();
    for (k, v) in parts.headers.iter() {
        if let Ok(s) = v.to_str() {
            headers.insert(k.as_str().to_lowercase(), s.to_string());
        }
    }
    let method = parts.method.as_str().to_uppercase();

    if path.starts_with("/api/") {
        let mut req = build_req(&method, &path, &query, &headers, &bytes);
        let result = dispatch_arc(&app, &mut req, &routes);
        let resp = match result {
            Ok(r) => to_axum(r),
            Err(e) => to_axum(error_response(&e)),
        };
        return with_common_headers(resp, &path);
    }

    if method == "GET" || method == "HEAD" {
        if let Some((data, ct, cache)) = static_asset(&app, &path) {
            let body = if method == "HEAD" { Vec::new() } else { data };
            let resp = Response::builder()
                .status(200)
                .header("Content-Type", ct)
                .header("Cache-Control", cache)
                .body(Body::from(body))
                .unwrap();
            return with_common_headers(resp, &path);
        }
        let resp = Response::builder()
            .status(404)
            .header("Content-Type", "text/plain; charset=utf-8")
            .body(Body::from("404 page not found\n"))
            .unwrap();
        return with_common_headers(resp, &path);
    }

    let resp = Response::builder().status(404).body(Body::from("404 page not found\n")).unwrap();
    with_common_headers(resp, "/")
}

#[tokio::main]
async fn main() {
    let (data_dir, addr, web_dir, show_version) = parse_args();
    if show_version {
        println!("HarmonyBill {}", VERSION);
        return;
    }
    let app = match App::new(&data_dir, &web_dir, VERSION) {
        Ok(a) => Arc::new(a),
        Err(e) => {
            eprintln!("cannot start HarmonyBill: {}", e);
            std::process::exit(1);
        }
    };
    let routes = Arc::new(app.routes());
    let router = Router::new()
        .fallback(handle)
        .with_state((app.clone(), routes))
        .layer(DefaultBodyLimit::max(700 * 1024 * 1024));
    let listener = match tokio::net::TcpListener::bind(&addr).await {
        Ok(l) => l,
        Err(e) => {
            eprintln!("server error: {}", e);
            std::process::exit(1);
        }
    };
    println!("HarmonyBill {} listening on http://{}", VERSION, addr);
    if let Err(e) = axum::serve(listener, router).await {
        eprintln!("server error: {}", e);
        std::process::exit(1);
    }
}
