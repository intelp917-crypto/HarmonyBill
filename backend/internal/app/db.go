package app

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	_ "modernc.org/sqlite"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL UNIQUE,
  full_name TEXT NOT NULL DEFAULT '',
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT 'cashier',
  active INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS accounts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  code TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  parent_id INTEGER,
  type TEXT NOT NULL,
  is_group INTEGER NOT NULL DEFAULT 0,
  system INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS account_maps (key TEXT PRIMARY KEY, account_id INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS counters (key TEXT PRIMARY KEY, value INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS audit_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER, action TEXT NOT NULL, entity TEXT, entity_id INTEGER,
  detail TEXT, at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS fiscal_years (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  title TEXT NOT NULL, start_date TEXT NOT NULL, end_date TEXT NOT NULL,
  closed INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS warehouses (
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, is_default INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS categories (
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, parent_id INTEGER
);
CREATE TABLE IF NOT EXISTS products (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  barcode TEXT, name TEXT NOT NULL, category_id INTEGER,
  unit TEXT NOT NULL DEFAULT 'عدد', kind TEXT NOT NULL DEFAULT 'goods',
  price_retail REAL NOT NULL DEFAULT 0, price_wholesale REAL NOT NULL DEFAULT 0,
  cost REAL NOT NULL DEFAULT 0, min_stock REAL NOT NULL DEFAULT 0,
  track_serial INTEGER NOT NULL DEFAULT 0, active INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_products_barcode ON products(barcode) WHERE barcode IS NOT NULL AND barcode <> '';
CREATE TABLE IF NOT EXISTS variants (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  product_id INTEGER NOT NULL,
  name TEXT NOT NULL, barcode TEXT,
  price_retail REAL NOT NULL DEFAULT 0, price_wholesale REAL NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS serials (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  product_id INTEGER NOT NULL, serial TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'in_stock', sale_id INTEGER,
  UNIQUE(product_id, serial)
);
CREATE TABLE IF NOT EXISTS stock_moves (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  product_id INTEGER NOT NULL, warehouse_id INTEGER NOT NULL,
  qty REAL NOT NULL, cost REAL NOT NULL DEFAULT 0,
  date TEXT NOT NULL, ref_type TEXT, ref_id INTEGER, note TEXT,
  created_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_stock_moves_product ON stock_moves(product_id, warehouse_id);
CREATE TABLE IF NOT EXISTS transfers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  number TEXT NOT NULL, date TEXT NOT NULL,
  from_warehouse_id INTEGER NOT NULL, to_warehouse_id INTEGER NOT NULL,
  note TEXT, user_id INTEGER, created_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS transfer_items (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  transfer_id INTEGER NOT NULL, product_id INTEGER NOT NULL, qty REAL NOT NULL
);
CREATE TABLE IF NOT EXISTS customers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL, phone TEXT, address TEXT, note TEXT,
  active INTEGER NOT NULL DEFAULT 1, created_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS suppliers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL, phone TEXT, address TEXT, note TEXT,
  active INTEGER NOT NULL DEFAULT 1, created_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS sales (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  number TEXT NOT NULL, series TEXT NOT NULL DEFAULT 'official',
  doc_type TEXT NOT NULL DEFAULT 'invoice',
  date TEXT NOT NULL, customer_id INTEGER, warehouse_id INTEGER NOT NULL,
  subtotal REAL NOT NULL DEFAULT 0, discount REAL NOT NULL DEFAULT 0,
  tax_rate REAL NOT NULL DEFAULT 0, tax REAL NOT NULL DEFAULT 0,
  total REAL NOT NULL DEFAULT 0, paid_cash REAL NOT NULL DEFAULT 0,
  paid_card REAL NOT NULL DEFAULT 0, credit REAL NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'confirmed', note TEXT,
  user_id INTEGER, shift_id INTEGER, created_at INTEGER NOT NULL DEFAULT 0,
  voided_by INTEGER, voided_at INTEGER, void_reason TEXT
);
CREATE INDEX IF NOT EXISTS idx_sales_date ON sales(date);
CREATE TABLE IF NOT EXISTS sale_items (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  sale_id INTEGER NOT NULL, product_id INTEGER, variant_id INTEGER,
  description TEXT NOT NULL, qty REAL NOT NULL DEFAULT 1,
  unit_price REAL NOT NULL DEFAULT 0, unit_cost REAL NOT NULL DEFAULT 0,
  discount REAL NOT NULL DEFAULT 0, total REAL NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS purchases (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  number TEXT NOT NULL, doc_type TEXT NOT NULL DEFAULT 'purchase',
  date TEXT NOT NULL, supplier_id INTEGER, warehouse_id INTEGER NOT NULL,
  subtotal REAL NOT NULL DEFAULT 0, discount REAL NOT NULL DEFAULT 0,
  tax_rate REAL NOT NULL DEFAULT 0, tax REAL NOT NULL DEFAULT 0,
  total REAL NOT NULL DEFAULT 0, paid_cash REAL NOT NULL DEFAULT 0,
  paid_card REAL NOT NULL DEFAULT 0, credit REAL NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'confirmed', note TEXT,
  user_id INTEGER, created_at INTEGER NOT NULL DEFAULT 0,
  voided_by INTEGER, voided_at INTEGER, void_reason TEXT
);
CREATE TABLE IF NOT EXISTS purchase_items (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  purchase_id INTEGER NOT NULL, product_id INTEGER,
  description TEXT NOT NULL, qty REAL NOT NULL DEFAULT 1,
  unit_price REAL NOT NULL DEFAULT 0, total REAL NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS cheques (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  number TEXT NOT NULL, bank TEXT, due_date TEXT NOT NULL, amount REAL NOT NULL,
  party_type TEXT NOT NULL, party_id INTEGER, direction TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending', note TEXT,
  payment_id INTEGER, created_at INTEGER NOT NULL DEFAULT 0,
  settled_at INTEGER
);
CREATE TABLE IF NOT EXISTS payments (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  date TEXT NOT NULL, kind TEXT NOT NULL, party_type TEXT NOT NULL, party_id INTEGER,
  amount REAL NOT NULL, method TEXT NOT NULL DEFAULT 'cash',
  cheque_id INTEGER, sale_id INTEGER, description TEXT,
  user_id INTEGER, shift_id INTEGER, created_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS installments (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  customer_id INTEGER NOT NULL, sale_id INTEGER,
  due_date TEXT NOT NULL, amount REAL NOT NULL, paid_amount REAL NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'pending', note TEXT, created_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS party_ledger (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  party_type TEXT NOT NULL, party_id INTEGER NOT NULL,
  date TEXT NOT NULL, ref_type TEXT, ref_id INTEGER,
  debit REAL NOT NULL DEFAULT 0, credit REAL NOT NULL DEFAULT 0,
  description TEXT, created_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_party_ledger ON party_ledger(party_type, party_id);
CREATE TABLE IF NOT EXISTS employees (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL, position TEXT, phone TEXT,
  base_salary REAL NOT NULL DEFAULT 0, active INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS attendance (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  employee_id INTEGER NOT NULL, date TEXT NOT NULL,
  check_in TEXT, check_out TEXT, kind TEXT NOT NULL DEFAULT 'work', note TEXT,
  UNIQUE(employee_id, date)
);
CREATE TABLE IF NOT EXISTS payrolls (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  employee_id INTEGER NOT NULL, year_month TEXT NOT NULL,
  base_salary REAL NOT NULL DEFAULT 0, additions REAL NOT NULL DEFAULT 0,
  deductions REAL NOT NULL DEFAULT 0, advance REAL NOT NULL DEFAULT 0,
  net REAL NOT NULL DEFAULT 0, date TEXT NOT NULL, note TEXT,
  created_at INTEGER NOT NULL DEFAULT 0, UNIQUE(employee_id, year_month)
);
CREATE TABLE IF NOT EXISTS journal_entries (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  number INTEGER NOT NULL, date TEXT NOT NULL, description TEXT,
  ref_type TEXT, ref_id INTEGER, source TEXT NOT NULL DEFAULT 'manual',
  created_by INTEGER, created_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS journal_lines (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  entry_id INTEGER NOT NULL, account_id INTEGER NOT NULL,
  debit REAL NOT NULL DEFAULT 0, credit REAL NOT NULL DEFAULT 0, description TEXT
);
CREATE INDEX IF NOT EXISTS idx_journal_lines_entry ON journal_lines(entry_id);
CREATE TABLE IF NOT EXISTS quick_keys (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  product_id INTEGER NOT NULL, label TEXT, sort INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS shifts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL, opened_at INTEGER NOT NULL, closed_at INTEGER,
  opening_cash REAL NOT NULL DEFAULT 0, closing_cash REAL,
  note TEXT, status TEXT NOT NULL DEFAULT 'open'
);
`

type seedAccount struct {
	code, name, parent, typ, mapKey string
	group                           bool
}

var seedAccounts = []seedAccount{
	{"1", "دارایی‌ها", "", "asset", "", true},
	{"11", "دارایی‌های جاری", "1", "asset", "", true},
	{"1101", "صندوق", "11", "asset", "cash", false},
	{"1102", "موجودی بانک‌ها و کارتخوان", "11", "asset", "bank", false},
	{"1103", "چک‌های دریافتنی", "11", "asset", "cheque_receivable", false},
	{"1104", "حساب‌های دریافتنی تجاری", "11", "asset", "ar", false},
	{"1105", "موجودی کالا", "11", "asset", "inventory", false},
	{"1106", "پیش‌پرداخت خرید", "11", "asset", "prepaid", false},
	{"12", "دارایی‌های غیرجاری", "1", "asset", "", true},
	{"1201", "اموال، ماشین‌آلات و تجهیزات", "12", "asset", "fixed_assets", false},
	{"1202", "استهلاک انباشته", "12", "asset", "", false},
	{"2", "بدهی‌ها", "", "liability", "", true},
	{"21", "بدهی‌های جاری", "2", "liability", "", true},
	{"2101", "حساب‌های پرداختنی تجاری", "21", "liability", "ap", false},
	{"2102", "مالیات بر ارزش افزوده", "21", "liability", "vat", false},
	{"2103", "حقوق و دستمزد پرداختنی", "21", "liability", "salary_payable", false},
	{"2104", "چک‌های پرداختنی", "21", "liability", "cheque_payable", false},
	{"2105", "مساعده کارکنان", "21", "liability", "advance_employee", false},
	{"22", "بدهی‌های بلندمدت", "2", "liability", "", true},
	{"2201", "وام‌ها و تسهیلات", "22", "liability", "", false},
	{"3", "حقوق صاحبان سهام", "", "equity", "", true},
	{"31", "سرمایه", "3", "equity", "capital", false},
	{"32", "برداشت مالک", "3", "equity", "", false},
	{"33", "سود و زیان انباشته", "3", "equity", "", false},
	{"4", "درآمدها", "", "revenue", "", true},
	{"41", "فروش کالا و خدمات", "4", "revenue", "", true},
	{"4101", "فروش کالا", "41", "revenue", "sales_goods", false},
	{"4102", "فروش خدمات", "41", "revenue", "sales_services", false},
	{"42", "برگشت از فروش و تخفیفات", "4", "revenue", "sales_discount", false},
	{"43", "درآمدهای متفرقه", "4", "revenue", "other_income", false},
	{"5", "بهای تمام‌شده و هزینه‌ها", "", "expense", "", true},
	{"51", "بهای تمام‌شده کالای فروش‌رفته", "5", "expense", "cogs", false},
	{"52", "هزینه‌های فروش و اداری", "5", "expense", "", true},
	{"5201", "هزینه حقوق و دستمزد", "52", "expense", "payroll_expense", false},
	{"5202", "اجاره", "52", "expense", "", false},
	{"5203", "آب، برق و گاز", "52", "expense", "", false},
	{"5204", "ملزومات مصرفی", "52", "expense", "", false},
	{"5205", "هزینه‌های متفرقه", "52", "expense", "adjust_expense", false},
}

func openDB(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.ToSlash(path) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	if err := seedDB(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("seed: %w", err)
	}
	return db, nil
}

func newRandomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func seedDB(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var accCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM accounts`).Scan(&accCount); err != nil {
		return err
	}
	if accCount == 0 {
		idByCode := map[string]int64{}
		for _, sa := range seedAccounts {
			var parentID any
			if sa.parent != "" {
				parentID = idByCode[sa.parent]
			}
			grp := 0
			if sa.group {
				grp = 1
			}
			res, err := tx.Exec(`INSERT INTO accounts(code,name,parent_id,type,is_group,system) VALUES(?,?,?,?,?,1)`,
				sa.code, sa.name, parentID, sa.typ, grp)
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			idByCode[sa.code] = id
			if sa.mapKey != "" {
				if _, err := tx.Exec(`INSERT OR REPLACE INTO account_maps(key, account_id) VALUES(?,?)`, sa.mapKey, id); err != nil {
					return err
				}
			}
		}
	}
	var whCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM warehouses`).Scan(&whCount); err != nil {
		return err
	}
	if whCount == 0 {
		if _, err := tx.Exec(`INSERT INTO warehouses(name, is_default) VALUES('انبار اصلی', 1)`); err != nil {
			return err
		}
	}
	// default settings
	defaults := map[string]string{
		"shop_name": "", "shop_phone": "", "shop_address": "", "logo": "",
		"setup_done": "0", "tax_rate": "10", "currency": "تومان",
		"invoice_official_prefix": "OF-", "invoice_unofficial_prefix": "IN-",
		"proforma_prefix": "PR-", "return_prefix": "RT-",
		"purchase_prefix": "PU-", "purchase_return_prefix": "PRT-",
		"transfer_prefix": "TR-",
		"receipt_header": "", "receipt_footer": "از خرید شما سپاسگزاریم",
		"printer_thermal_mode": "none", "printer_usb_path": "/dev/usb/lp0", "printer_lan_addr": "",
		"printer_a4_mode": "none", "printer_a4_addr": "",
		"printer_qr": "1", "printer_codepage": "0",
		"discount_limit": "10", "lock_minutes": "5", "require_shift": "0",
		"allow_negative_stock": "0", "industry_template": "general",
		"license_key": "", "license_plan": "", "license_name": "", "license_exp": "", "license_hwid": "",
		"license_grace_logged": "",
	}
	for k, v := range defaults {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO settings(key,value) VALUES(?,?)`, k, v); err != nil {
			return err
		}
	}
	var secret string
	if err := tx.QueryRow(`SELECT value FROM settings WHERE key='jwt_secret'`).Scan(&secret); err != nil {
		secret = newRandomHex(32)
		if _, err := tx.Exec(`INSERT OR REPLACE INTO settings(key,value) VALUES('jwt_secret',?)`, secret); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (a *App) withTx(fn func(tx *sql.Tx) error) error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

type queryer interface {
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
	Exec(query string, args ...any) (sql.Result, error)
}

func (a *App) getSetting(key string) string {
	var v string
	_ = a.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	return v
}

func (a *App) setSetting(key, val string) error {
	_, err := a.db.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, val)
	return err
}

func (a *App) setSettingTx(tx *sql.Tx, key, val string) error {
	_, err := tx.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, val)
	return err
}

func (a *App) settingsMap() map[string]string {
	out := map[string]string{}
	rows, err := a.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) == nil {
			out[k] = v
		}
	}
	return out
}

func (a *App) settingFloat(key string, def float64) float64 {
	v := a.getSetting(key)
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return def
	}
	return f
}

func (a *App) settingInt(key string, def int64) int64 {
	v := a.getSetting(key)
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}

func (a *App) isSetupDone() bool {
	return a.getSetting("setup_done") == "1"
}

func (a *App) nextCounter(tx *sql.Tx, key string) (int64, error) {
	var v int64
	err := tx.QueryRow(`INSERT INTO counters(key,value) VALUES(?,1) ON CONFLICT(key) DO UPDATE SET value=value+1 RETURNING value`, key).Scan(&v)
	return v, err
}

func (a *App) mapAccount(tx *sql.Tx, key string) (int64, error) {
	var id int64
	err := tx.QueryRow(`SELECT account_id FROM account_maps WHERE key=?`, key).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("حساب پیش‌فرض برای کلید «%s» تعریف نشده است", key)
	}
	return id, nil
}

func (a *App) audit(userID int64, action, entity string, entityID int64, detail string) {
	_, _ = a.db.Exec(`INSERT INTO audit_log(user_id,action,entity,entity_id,detail,at) VALUES(?,?,?,?,?,?)`,
		nullID(userID), action, entity, nullID(entityID), detail, time.Now().Unix())
}
