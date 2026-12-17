use std::env;
use std::fs;
use std::path::{Path, PathBuf};

fn walk(base: &Path, dir: &Path, out: &mut Vec<String>) {
    let Ok(rd) = fs::read_dir(dir) else { return };
    for e in rd.flatten() {
        let p = e.path();
        if p.is_dir() {
            walk(base, &p, out);
        } else if p.is_file() {
            if let Ok(rel) = p.strip_prefix(base) {
                let rel = rel.to_string_lossy().replace('\\', "/");
                out.push(rel);
            }
        }
    }
}

fn main() {
    let manifest = env::var("CARGO_MANIFEST_DIR").unwrap();
    let dist = Path::new(&manifest).join("web").join("dist");
    let out = PathBuf::from(env::var("OUT_DIR").unwrap());
    println!("cargo:rerun-if-changed={}", dist.display());
    println!("cargo:rerun-if-changed=build.rs");

    let mut entries = Vec::new();
    if dist.exists() {
        walk(&dist, &dist, &mut entries);
    }
    entries.sort();

    let copy_dir = out.join("web");
    let _ = fs::remove_dir_all(&copy_dir);
    fs::create_dir_all(&copy_dir).unwrap();

    let mut code = String::from("pub static ASSETS: &[(&str, &[u8])] = &[\n");
    for rel in &entries {
        let src = dist.join(rel);
        let dst = copy_dir.join(rel);
        if let Some(parent) = dst.parent() {
            let _ = fs::create_dir_all(parent);
        }
        fs::copy(&src, &dst).unwrap();
        code.push_str(&format!(
            "    ({:?}, include_bytes!(concat!(env!(\"OUT_DIR\"), \"/web/{}\"))),\n",
            rel, rel
        ));
    }
    code.push_str("];\n");
    fs::write(out.join("assets.rs"), code).unwrap();
}
