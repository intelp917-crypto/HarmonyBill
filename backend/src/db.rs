use rand::RngCore;
use rusqlite::{params, Connection};
use std::path::Path;

use crate::util::{errf, AResult};

pub const SCHEMA: &str = include_str!("../schema.sql");

struct SeedAccount {
    code: &'static str,
    name: &'static str,
    parent: &'static str,
    typ: &'static str,
    map_key: &'static str,
    group: bool,
}

const SEED_ACCOUNTS: &[SeedAccount] = &[
    SeedAccount { code: "1", name: "دارایی‌ها", parent: "", typ: "asset", map_key: "", group: true },
    SeedAccount { code: "11", name: "دارایی‌های جاری", parent: "1", typ: "asset", map_key: "", group: true },
    SeedAccount { code: "1101", name: "صندوق", parent: "11", typ: "asset", map_key: "cash", group: false },
    SeedAccount { code: "1102", name: "موجودی بانک‌ها و کارتخوان", parent: "11", typ: "asset", map_key: "bank", group: false },
    SeedAccount { code: "1103", name: "چک‌های دریافتنی", parent: "11", typ: "asset", map_key: "cheque_receivable", group: false },
    SeedAccount { code: "1104", name: "حساب‌های دریافتنی تجاری", parent: "11", typ: "asset", map_key: "ar", group: false },
    SeedAccount { code: "1105", name: "موجودی کالا", parent: "11", typ: "asset", map_key: "inventory", group: false },
    SeedAccount { code: "1106", name: "پیش‌پرداخت خرید", parent: "11", typ: "asset", map_key: "prepaid", group: false },
    SeedAccount { code: "12", name: "دارایی‌های غیرجاری", parent: "1", typ: "asset", map_key: "", group: true },
    SeedAccount { code: "1201", name: "اموال، ماشین‌آلات و تجهیزات", parent: "12", typ: "asset", map_key: "fixed_assets", group: false },
    SeedAccount { code: "1202", name: "استهلاک انباشته", parent: "12", typ: "asset", map_key: "", group: false },
    SeedAccount { code: "2", name: "بدهی‌ها", parent: "", typ: "liability", map_key: "", group: true },
    SeedAccount { code: "21", name: "بدهی‌های جاری", parent: "2", typ: "liability", map_key: "", group: true },
    SeedAccount { code: "2101", name: "حساب‌های پرداختنی تجاری", parent: "21", typ: "liability", map_key: "ap", group: false },
    SeedAccount { code: "2102", name: "مالیات بر ارزش افزوده", parent: "21", typ: "liability", map_key: "vat", group: false },
    SeedAccount { code: "2103", name: "حقوق و دستمزد پرداختنی", parent: "21", typ: "liability", map_key: "salary_payable", group: false },
    SeedAccount { code: "2104", name: "چک‌های پرداختنی", parent: "21", typ: "liability", map_key: "cheque_payable", group: false },
    SeedAccount { code: "2105", name: "مساعده کارکنان", parent: "21", typ: "liability", map_key: "advance_employee", group: false },
    SeedAccount { code: "22", name: "بدهی‌های بلندمدت", parent: "2", typ: "liability", map_key: "", group: true },
    SeedAccount { code: "2201", name: "وام‌ها و تسهیلات", parent: "22", typ: "liability", map_key: "", group: false },
    SeedAccount { code: "3", name: "حقوق صاحبان سهام", parent: "", typ: "equity", map_key: "", group: true },
    SeedAccount { code: "31", name: "سرمایه", parent: "3", typ: "equity", map_key: "capital", group: false },
    SeedAccount { code: "32", name: "برداشت مالک", parent: "3", typ: "equity", map_key: "", group: false },
    SeedAccount { code: "33", name: "سود و زیان انباشته", parent: "3", typ: "equity", map_key: "", group: false },
    SeedAccount { code: "4", name: "درآمدها", parent: "", typ: "revenue", map_key: "", group: true },
    SeedAccount { code: "41", name: "فروش کالا و خدمات", parent: "4", typ: "revenue", map_key: "", group: true },
    SeedAccount { code: "4101", name: "فروش کالا", parent: "41", typ: "revenue", map_key: "sales_goods", group: false },
    SeedAccount { code: "4102", name: "فروش خدمات", parent: "41", typ: "revenue", map_key: "sales_services", group: false },
    SeedAccount { code: "42", name: "برگشت از فروش و تخفیفات", parent: "4", typ: "revenue", map_key: "sales_discount", group: false },
    SeedAccount { code: "43", name: "درآمدهای متفرقه", parent: "4", typ: "revenue", map_key: "other_income", group: false },
    SeedAccount { code: "5", name: "بهای تمام‌شده و هزینه‌ها", parent: "", typ: "expense", map_key: "", group: true },
    SeedAccount { code: "51", name: "بهای تمام‌شده کالای فروش‌رفته", parent: "5", typ: "expense", map_key: "cogs", group: false },
    SeedAccount { code: "52", name: "هزینه‌های فروش و اداری", parent: "5", typ: "expense", map_key: "", group: true },
    SeedAccount { code: "5201", name: "هزینه حقوق و دستمزد", parent: "52", typ: "expense", map_key: "payroll_expense", group: false },
    SeedAccount { code: "5202", name: "اجاره", parent: "52", typ: "expense", map_key: "", group: false },
    SeedAccount { code: "5203", name: "آب، برق و گاز", parent: "52", typ: "expense", map_key: "", group: false },
    SeedAccount { code: "5204", name: "ملزومات مصرفی", parent: "52", typ: "expense", map_key: "", group: false },
    SeedAccount { code: "5205", name: "هزینه‌های متفرقه", parent: "52", typ: "expense", map_key: "adjust_expense", group: false },
];

pub fn new_random_hex(n: usize) -> String {
    let mut b = vec![0u8; n];
    rand::thread_rng().fill_bytes(&mut b);
    b.iter().map(|x| format!("{:02x}", x)).collect()
}

pub fn open_db(path: &Path) -> AResult<Connection> {
    if let Some(dir) = path.parent() {
        std::fs::create_dir_all(dir)?;
    }
    let conn = Connection::open(path)?;
    conn.busy_timeout(std::time::Duration::from_millis(5000))?;
    conn.execute_batch("PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA synchronous=NORMAL;")?;
    conn.execute_batch(SCHEMA).map_err(|e| errf(500, "INTERNAL", format!("schema: {}", e)))?;
    seed_db(&conn).map_err(|e| errf(500, "INTERNAL", format!("seed: {}", e)))?;
    Ok(conn)
}

fn seed_db(conn: &Connection) -> rusqlite::Result<()> {
    let tx = conn.unchecked_transaction()?;
    let acc_count: i64 = tx.query_row("SELECT COUNT(*) FROM accounts", [], |r| r.get(0))?;
    if acc_count == 0 {
        let mut id_by_code: std::collections::HashMap<&str, i64> = std::collections::HashMap::new();
        for sa in SEED_ACCOUNTS {
            let parent_id: Option<i64> = if sa.parent.is_empty() { None } else { id_by_code.get(sa.parent).copied() };
            let grp = if sa.group { 1 } else { 0 };
            tx.execute(
                "INSERT INTO accounts(code,name,parent_id,type,is_group,system) VALUES(?,?,?,?,?,1)",
                params![sa.code, sa.name, parent_id, sa.typ, grp],
            )?;
            let id = tx.last_insert_rowid();
            id_by_code.insert(sa.code, id);
            if !sa.map_key.is_empty() {
                tx.execute(
                    "INSERT OR REPLACE INTO account_maps(key, account_id) VALUES(?,?)",
                    params![sa.map_key, id],
                )?;
            }
        }
    }
    let wh_count: i64 = tx.query_row("SELECT COUNT(*) FROM warehouses", [], |r| r.get(0))?;
    if wh_count == 0 {
        tx.execute("INSERT INTO warehouses(name, is_default) VALUES('انبار اصلی', 1)", [])?;
    }
    let defaults: &[(&str, &str)] = &[
        ("shop_name", ""),
        ("shop_phone", ""),
        ("shop_address", ""),
        ("logo", ""),
        ("setup_done", "0"),
        ("tax_rate", "10"),
        ("currency", "تومان"),
        ("invoice_official_prefix", "OF-"),
        ("invoice_unofficial_prefix", "IN-"),
        ("proforma_prefix", "PR-"),
        ("return_prefix", "RT-"),
        ("purchase_prefix", "PU-"),
        ("purchase_return_prefix", "PRT-"),
        ("transfer_prefix", "TR-"),
        ("receipt_header", ""),
        ("receipt_footer", "از خرید شما سپاسگزاریم"),
        ("printer_thermal_mode", "none"),
        ("printer_usb_path", "/dev/usb/lp0"),
        ("printer_lan_addr", ""),
        ("printer_a4_mode", "none"),
        ("printer_a4_addr", ""),
        ("printer_qr", "1"),
        ("printer_codepage", "0"),
        ("discount_limit", "10"),
        ("lock_minutes", "5"),
        ("require_shift", "0"),
        ("allow_negative_stock", "0"),
        ("industry_template", "general"),
        ("license_key", ""),
        ("license_plan", ""),
        ("license_name", ""),
        ("license_exp", ""),
        ("license_hwid", ""),
        ("license_grace_logged", ""),
    ];
    for (k, v) in defaults {
        tx.execute("INSERT OR IGNORE INTO settings(key,value) VALUES(?,?)", params![k, v])?;
    }
    let secret: Option<String> = tx.query_row("SELECT value FROM settings WHERE key='jwt_secret'", [], |r| r.get(0)).ok();
    if secret.is_none() {
        let s = new_random_hex(32);
        tx.execute("INSERT OR REPLACE INTO settings(key,value) VALUES('jwt_secret',?)", params![s])?;
    }
    tx.commit()?;
    Ok(())
}
