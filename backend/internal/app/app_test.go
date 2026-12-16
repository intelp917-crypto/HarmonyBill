package app

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// ---- helpers ----

type testClient struct {
	t     *testing.T
	base  string
	token string
	hc    *http.Client
}

func (c *testClient) req(method, path string, body any) (int, []byte) {
	c.t.Helper()
	var rdr io.Reader = http.NoBody
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func (c *testClient) do(method, path string, body any, want int, out any) {
	c.t.Helper()
	status, data := c.req(method, path, body)
	if status != want {
		c.t.Fatalf("%s %s: expected status %d, got %d: %s", method, path, want, status, string(data))
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			c.t.Fatalf("%s %s: cannot decode response: %v: %s", method, path, err, string(data))
		}
	}
}

func newTestApp(t *testing.T) (*App, *httptest.Server) {
	t.Helper()
	t.Setenv("HARMONY_HW", "board-test,disk-test,mac-test")
	t.Setenv("HARMONY_NO_POWER", "1")
	a, err := New(t.TempDir(), "", "test")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(func() {
		srv.Close()
		a.Close()
	})
	return a, srv
}

func setupAndLogin(t *testing.T, srv *httptest.Server) *testClient {
	t.Helper()
	c := &testClient{t: t, base: srv.URL, hc: srv.Client()}
	c.do("POST", "/api/setup", map[string]any{
		"shop_name": "فروشگاه تست", "fiscal_start": "1404/01/01", "tax_rate": 10,
		"admin_username": "admin", "admin_password": "123456", "admin_name": "مدیر",
	}, 200, nil)
	var login struct {
		Token string `json:"token"`
	}
	c.do("POST", "/api/auth/login", map[string]any{"username": "admin", "password": "123456"}, 200, &login)
	c.token = login.Token
	return c
}

// ---- Jalali tests ----

func TestJalaliConversion(t *testing.T) {
	cases := []struct{ jy, jm, jd, gy, gm, gd int }{
		{1403, 1, 1, 2024, 3, 20},
		{1403, 12, 30, 2025, 3, 20},
		{1404, 1, 1, 2025, 3, 21},
		{1404, 7, 30, 2025, 10, 22},
		{1405, 9, 25, 2026, 12, 16},
	}
	for _, tc := range cases {
		gy, gm, gd, err := JalaliToGregorian(tc.jy, tc.jm, tc.jd)
		if err != nil {
			t.Fatalf("convert %v: %v", tc, err)
		}
		if gy != tc.gy || gm != tc.gm || gd != tc.gd {
			t.Errorf("Jalali %d/%d/%d -> %d-%d-%d, want %d-%d-%d", tc.jy, tc.jm, tc.jd, gy, gm, gd, tc.gy, tc.gm, tc.gd)
		}
		jy, jm, jd := GregorianToJalali(gy, gm, gd)
		if jy != tc.jy || jm != tc.jm || jd != tc.jd {
			t.Errorf("round trip failed for %v: got %d/%d/%d", tc, jy, jm, jd)
		}
	}
	if DaysInJalaliMonth(1403, 12) != 30 {
		t.Errorf("1403/12 should have 30 days")
	}
	if DaysInJalaliMonth(1404, 12) != 29 {
		t.Errorf("1404/12 should have 29 days")
	}
	if _, _, _, err := ParseJalali("1404/12/30"); err == nil {
		t.Errorf("1404/12/30 must be invalid")
	}
	d, err := JalaliAddDays("1404/06/31", 1)
	if err != nil || d != "1404/07/01" {
		t.Errorf("JalaliAddDays got %q, %v", d, err)
	}
	n, err := JalaliDaysBetween("1404/01/01", "1404/01/11")
	if err != nil || n != 10 {
		t.Errorf("JalaliDaysBetween got %d, %v", n, err)
	}
}

// ---- Business flow tests ----

func TestSalePurchaseInventoryAccountingFlow(t *testing.T) {
	_, srv := newTestApp(t)
	c := setupAndLogin(t, srv)

	// category + product
	var cat struct {
		ID int64 `json:"id"`
	}
	c.do("POST", "/api/categories", map[string]any{"name": "خواربار"}, 201, &cat)
	var prod struct {
		ID   int64   `json:"id"`
		Cost float64 `json:"cost"`
	}
	c.do("POST", "/api/products", map[string]any{
		"name": "برنج", "barcode": "1111", "category_id": cat.ID, "unit": "کیلو",
		"price_retail": 100000, "price_wholesale": 90000, "min_stock": 5,
	}, 201, &prod)
	var barcodeProd struct {
		ID   int64   `json:"id"`
		Stock float64 `json:"stock"`
	}
	c.do("GET", "/api/products/barcode/1111", nil, 200, &barcodeProd)
	if barcodeProd.ID != prod.ID {
		t.Fatalf("barcode lookup mismatch")
	}
	// duplicate barcode rejected
	if st, _ := c.req("POST", "/api/products", map[string]any{"name": "تکراری", "barcode": "1111"}); st != 409 {
		t.Fatalf("duplicate barcode expected 409, got %d", st)
	}

	// supplier + two purchases (avg cost)
	var sup struct {
		ID int64 `json:"id"`
	}
	c.do("POST", "/api/suppliers", map[string]any{"name": "پخش عمده"}, 201, &sup)
	c.do("POST", "/api/purchases", map[string]any{
		"doc_type": "purchase", "date": "1404/01/10", "supplier_id": sup.ID,
		"items":     []map[string]any{{"product_id": prod.ID, "qty": 10, "unit_price": 60000}},
		"tax_rate":  0, "paid_cash": 600000,
	}, 201, nil)
	c.do("POST", "/api/purchases", map[string]any{
		"doc_type": "purchase", "date": "1404/01/11",
		"items":    []map[string]any{{"product_id": prod.ID, "qty": 5, "unit_price": 90000}},
		"tax_rate": 0, "paid_cash": 450000,
	}, 201, nil)

	var p productResp
	c.do("GET", "/api/products/"+itoa(prod.ID), nil, 200, &p)
	if p.Stock != 15 {
		t.Fatalf("stock after purchases = %v, want 15", p.Stock)
	}
	if round2(p.Cost) != 70000 {
		t.Fatalf("avg cost = %v, want 70000", p.Cost)
	}

	// customer
	var cust struct {
		ID int64 `json:"id"`
	}
	c.do("POST", "/api/customers", map[string]any{"name": "علی رضایی", "phone": "0912"}, 201, &cust)

	// credit sale with installment and VAT
	var sale map[string]any
	c.do("POST", "/api/sales", map[string]any{
		"doc_type": "invoice", "series": "official", "date": "1404/01/12",
		"customer_id": cust.ID, "items": []map[string]any{{"product_id": prod.ID, "qty": 3, "unit_price": 100000}},
		"tax_rate": 10, "paid_cash": 100000, "paid_card": 100000,
		"installments": []map[string]any{{"due_date": "1404/02/12", "amount": 130000}},
	}, 201, &sale)
	saleID := int64(sale["id"].(float64))
	if sale["total"].(float64) != 330000 || sale["credit"].(float64) != 130000 || sale["tax"].(float64) != 30000 {
		t.Fatalf("unexpected sale totals: %v", sale)
	}
	if sale["status"].(string) != "confirmed" {
		t.Fatalf("sale status = %v", sale["status"])
	}

	c.do("GET", "/api/products/"+itoa(prod.ID), nil, 200, &p)
	if p.Stock != 12 {
		t.Fatalf("stock after sale = %v, want 12", p.Stock)
	}

	// trial balance must balance
	var tb struct {
		TotalDebit  float64 `json:"total_debit"`
		TotalCredit float64 `json:"total_credit"`
	}
	c.do("GET", "/api/reports/trial-balance?from=1404/01/01&to=1404/12/29", nil, 200, &tb)
	if tb.TotalDebit != tb.TotalCredit || tb.TotalDebit == 0 {
		t.Fatalf("trial balance not balanced: %+v", tb)
	}

	// income statement: revenue 300000, cogs 210000, net 90000
	var inc struct {
		TotalRevenue float64 `json:"total_revenue"`
		TotalExpense float64 `json:"total_expense"`
		NetProfit    float64 `json:"net_profit"`
	}
	c.do("GET", "/api/reports/income-statement?from=1404/01/01&to=1404/12/29", nil, 200, &inc)
	if inc.TotalRevenue != 300000 || inc.TotalExpense != 210000 || inc.NetProfit != 90000 {
		t.Fatalf("unexpected income statement: %+v", inc)
	}

	// customer balance = 130000
	var customers []struct {
		ID      int64   `json:"id"`
		Balance float64 `json:"balance"`
	}
	c.do("GET", "/api/customers", nil, 200, &customers)
	if len(customers) != 1 || customers[0].Balance != 130000 {
		t.Fatalf("customer balance unexpected: %+v", customers)
	}

	// pay installment partially then fully
	c.do("POST", "/api/installments/1/pay", map[string]any{"amount": 30000, "method": "cash", "date": "1404/01/20"}, 200, nil)
	var insts []Installment
	c.do("GET", "/api/installments", nil, 200, &insts)
	if len(insts) != 1 || insts[0].Status != "partial" || insts[0].PaidAmount != 30000 {
		t.Fatalf("installment after partial pay: %+v", insts)
	}
	c.do("POST", "/api/installments/1/pay", map[string]any{"amount": 100000, "method": "card", "date": "1404/01/21"}, 200, nil)
	c.do("GET", "/api/customers", nil, 200, &customers)
	if customers[0].Balance != 0 {
		t.Fatalf("customer balance after payments = %v, want 0", customers[0].Balance)
	}

	// sale return: 1 unit refunded cash
	c.do("POST", "/api/sales", map[string]any{
		"doc_type": "return", "series": "official", "date": "1404/01/22",
		"customer_id": cust.ID, "items": []map[string]any{{"product_id": prod.ID, "qty": 1, "unit_price": 100000}},
		"tax_rate": 10, "paid_cash": 110000,
	}, 201, nil)
	c.do("GET", "/api/products/"+itoa(prod.ID), nil, 200, &p)
	if p.Stock != 13 {
		t.Fatalf("stock after return = %v, want 13", p.Stock)
	}
	c.do("GET", "/api/reports/income-statement?from=1404/01/01&to=1404/12/29", nil, 200, &inc)
	if inc.TotalRevenue != 200000 || inc.TotalExpense != 140000 || inc.NetProfit != 60000 {
		t.Fatalf("income statement after return unexpected: %+v", inc)
	}

	// void the credit sale (installment already paid -> must be blocked)
	if st, _ := c.req("POST", "/api/sales/"+itoa(saleID)+"/void", map[string]any{"reason": "test"}); st != 400 {
		t.Fatalf("voiding sale with paid installment should fail, got %d", st)
	}

	// new cash sale then void it
	var sale2 map[string]any
	c.do("POST", "/api/sales", map[string]any{
		"doc_type": "invoice", "series": "unofficial", "date": "1404/01/23",
		"items":    []map[string]any{{"product_id": prod.ID, "qty": 2, "unit_price": 100000}},
		"tax_rate": 10, "paid_cash": 220000,
	}, 201, &sale2)
	sale2ID := int64(sale2["id"].(float64))
	c.do("GET", "/api/products/"+itoa(prod.ID), nil, 200, &p)
	if p.Stock != 11 {
		t.Fatalf("stock after second sale = %v, want 11", p.Stock)
	}
	c.do("POST", "/api/sales/"+itoa(sale2ID)+"/void", map[string]any{"reason": "اشتباه"}, 200, nil)
	c.do("GET", "/api/products/"+itoa(prod.ID), nil, 200, &p)
	if p.Stock != 13 {
		t.Fatalf("stock after void = %v, want 13", p.Stock)
	}
	c.do("GET", "/api/reports/trial-balance?from=1404/01/01&to=1404/12/29", nil, 200, &tb)
	if tb.TotalDebit != tb.TotalCredit {
		t.Fatalf("trial balance not balanced after void: %+v", tb)
	}

	// inventory adjust: count 10 (diff -3 at cost 70000)
	c.do("POST", "/api/inventory/adjust", map[string]any{"product_id": prod.ID, "warehouse_id": 1, "qty": 10, "note": "شمارش"}, 200, nil)
	c.do("GET", "/api/products/"+itoa(prod.ID), nil, 200, &p)
	if p.Stock != 10 {
		t.Fatalf("stock after adjust = %v, want 10", p.Stock)
	}

	// stock card has moves
	var card struct {
		Balance float64 `json:"balance"`
		Moves   []any   `json:"moves"`
	}
	c.do("GET", "/api/inventory/card?product_id="+itoa(prod.ID), nil, 200, &card)
	if card.Balance != 10 || len(card.Moves) == 0 {
		t.Fatalf("stock card unexpected: %+v", card)
	}

	// reports
	var dash map[string]any
	c.do("GET", "/api/dashboard", nil, 200, &dash)
	c.do("GET", "/api/reports/sales?from=1404/01/01&to=1404/12/29&group=product", nil, 200, nil)
	c.do("GET", "/api/reports/sales?from=1404/01/01&to=1404/12/29&group=day", nil, 200, nil)
	c.do("GET", "/api/reports/balance-sheet?as_of=1404/12/29", nil, 200, nil)
	c.do("GET", "/api/reports/vat?from=1404/01/01&to=1404/12/29", nil, 200, nil)
	c.do("GET", "/api/reports/inventory", nil, 200, nil)
	c.do("GET", "/api/reports/customer-debts", nil, 200, nil)
	c.do("GET", "/api/reports/cheques", nil, 200, nil)

	// backup export + restore roundtrip
	status, backupData := c.req("POST", "/api/backup/export", map[string]any{"password": "secret1"})
	if status != 200 || len(backupData) < 40 {
		t.Fatalf("backup export failed: %d", status)
	}
	// restore with wrong password fails
	req, _ := http.NewRequest("POST", srv.URL+"/api/backup/restore/upload", bytes.NewReader(backupData))
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Backup-Password", "wrong")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("restore with wrong password expected 400, got %d", resp.StatusCode)
	}
	// correct password
	req, _ = http.NewRequest("POST", srv.URL+"/api/backup/restore/upload", bytes.NewReader(backupData))
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Backup-Password", "secret1")
	resp, err = srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("restore failed: %d %s", resp.StatusCode, string(body))
	}
	c.do("GET", "/api/products/"+itoa(prod.ID), nil, 200, &p)
	if p.Stock != 10 {
		t.Fatalf("stock after restore = %v, want 10", p.Stock)
	}
}

type productResp struct {
	ID    int64   `json:"id"`
	Stock float64 `json:"stock"`
	Cost  float64 `json:"cost"`
}

func itoa(n int64) string { return strconvItoa(n) }

// ---- Cashier limit / manager approval test ----

func TestCashierDiscountAndPriceApproval(t *testing.T) {
	_, srv := newTestApp(t)
	admin := setupAndLogin(t, srv)

	// cashier user
	admin.do("POST", "/api/users", map[string]any{"username": "seller", "full_name": "فروشنده", "password": "123456", "role": "cashier"}, 201, nil)
	var prod struct {
		ID int64 `json:"id"`
	}
	admin.do("POST", "/api/products", map[string]any{"name": "چای", "price_retail": 100000}, 201, &prod)
	admin.do("POST", "/api/purchases", map[string]any{
		"doc_type": "purchase", "date": "1404/01/10",
		"items":    []map[string]any{{"product_id": prod.ID, "qty": 10, "unit_price": 50000}},
		"tax_rate": 0, "paid_cash": 500000,
	}, 201, nil)

	cashier := &testClient{t: t, base: srv.URL, hc: srv.Client()}
	var login struct{ Token string }
	cashier.do("POST", "/api/auth/login", map[string]any{"username": "seller", "password": "123456"}, 200, &login)
	cashier.token = login.Token

	// 20% discount > limit 10% -> manager approval required
	st, data := cashier.req("POST", "/api/sales", map[string]any{
		"doc_type": "invoice", "date": "1404/01/15",
		"items":    []map[string]any{{"product_id": prod.ID, "qty": 1, "unit_price": 100000}},
		"tax_rate": 0, "discount": 20000, "paid_cash": 80000,
	})
	if st != 403 || !bytes.Contains(data, []byte("MANAGER_APPROVAL")) {
		t.Fatalf("expected MANAGER_APPROVAL, got %d %s", st, string(data))
	}
	// with manager approval it succeeds
	cashier.do("POST", "/api/sales", map[string]any{
		"doc_type": "invoice", "date": "1404/01/15",
		"items":    []map[string]any{{"product_id": prod.ID, "qty": 1, "unit_price": 100000}},
		"tax_rate": 0, "discount": 20000, "paid_cash": 80000,
		"manager_username": "admin", "manager_password": "123456",
	}, 201, nil)

	// price change without manager approval -> blocked
	st, _ = cashier.req("POST", "/api/sales", map[string]any{
		"doc_type": "invoice", "date": "1404/01/15",
		"items":    []map[string]any{{"product_id": prod.ID, "qty": 1, "unit_price": 95000}},
		"tax_rate": 0, "paid_cash": 95000,
	})
	if st != 403 {
		t.Fatalf("price change without approval expected 403, got %d", st)
	}

	// cashier cannot manage users or settings
	if st, _ := cashier.req("POST", "/api/users", map[string]any{"username": "x", "full_name": "x", "password": "123456", "role": "admin"}); st != 403 {
		t.Fatalf("cashier creating user expected 403, got %d", st)
	}
	if st, _ := cashier.req("PUT", "/api/settings", map[string]any{"tax_rate": 0}); st != 403 {
		t.Fatalf("cashier updating settings expected 403, got %d", st)
	}
}

// ---- License / free limit tests ----

func TestFreeLimitAndLicense(t *testing.T) {
	a, srv := newTestApp(t)
	c := setupAndLogin(t, srv)

	// simulate 50 invoices in current Jalali month
	month := JalaliMonth(TodayJalali())
	for i := 0; i < freeMonthlyInvoiceLimit; i++ {
		if _, err := a.db.Exec(`INSERT INTO sales(number,series,doc_type,date,warehouse_id,total,status,created_at) VALUES(?,?,?,?,1,1000,'confirmed',0)`,
			"T"+itoa(int64(i)), "official", "invoice", month+"/15"); err != nil {
			t.Fatal(err)
		}
	}
	var st LicenseStatus
	c.do("GET", "/api/license", nil, 200, &st)
	if st.Plan != "free" || !st.ReadOnly || st.ReasonCode != "FREE_LIMIT" || st.Used != 50 || st.Remaining != 0 {
		t.Fatalf("unexpected free license status: %+v", st)
	}
	// app is read-only
	if code, _ := c.req("POST", "/api/products", map[string]any{"name": "تست"}); code != 403 {
		t.Fatalf("expected 403 READ_ONLY, got %d", code)
	}
	// backup export still works in read-only mode
	if code, _ := c.req("POST", "/api/backup/export", map[string]any{"password": "test1234"}); code != 200 {
		t.Fatalf("backup export in read-only expected 200, got %d", code)
	}

	// issue a valid license with a fresh keypair
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	oldPub := embeddedPublicKey
	embeddedPublicKey = hex.EncodeToString(pub)
	defer func() { embeddedPublicKey = oldPub }()

	codes := a.deviceCodes()
	makeKey := func(h [3]string, exp string) string {
		p := licensePayload{V: 1, Plan: "pro", Name: "فروشگاه تست", Exp: exp, H: h}
		raw, _ := json.Marshal(p)
		b64 := base64.RawURLEncoding.EncodeToString(raw)
		sig := ed25519.Sign(priv, []byte(b64))
		return "HB1." + b64 + "." + base64.RawURLEncoding.EncodeToString(sig)
	}

	// wrong hardware (2 of 3 wrong) -> rejected
	bad := codes
	bad[1] = "AAAAAAAA"
	bad[2] = "BBBBBBBB"
	if code, _ := c.req("POST", "/api/license/activate", map[string]any{"key": makeKey(bad, "")}); code != 400 {
		t.Fatalf("license for another device expected 400, got %d", code)
	}
	// expired -> rejected
	if code, _ := c.req("POST", "/api/license/activate", map[string]any{"key": makeKey(codes, "1400/01/01")}); code != 400 {
		t.Fatalf("expired license expected 400, got %d", code)
	}
	// one hardware change tolerated (2 of 3 match) -> accepted
	tolerant := codes
	tolerant[2] = "BBBBBBBB"
	c.do("POST", "/api/license/activate", map[string]any{"key": makeKey(tolerant, "")}, 200, &st)
	if st.Plan != "pro" || st.ReadOnly || st.Exp != "" {
		t.Fatalf("unexpected pro status: %+v", st)
	}
	// pro plan ignores the free limit
	c.do("POST", "/api/products", map[string]any{"name": "بعد از فعال‌سازی"}, 201, nil)

	// status persists
	c.do("GET", "/api/license", nil, 200, &st)
	if st.Plan != "pro" || !st.HasKey {
		t.Fatalf("license not persisted: %+v", st)
	}

	// remove license -> back to free/read-only
	c.do("DELETE", "/api/license", nil, 200, &st)
	if st.Plan != "free" || !st.ReadOnly {
		t.Fatalf("license remove failed: %+v", st)
	}
}

func TestSetupAndAuthGuards(t *testing.T) {
	_, srv := newTestApp(t)
	c := &testClient{t: t, base: srv.URL, hc: srv.Client()}
	var setupStatus map[string]any
	c.do("GET", "/api/setup/status", nil, 200, &setupStatus)
	if setupStatus["setup_done"].(bool) {
		t.Fatal("fresh app must not be set up")
	}
	// API requires auth before setup (except setup/license)
	if code, _ := c.req("GET", "/api/products", nil); code != 401 {
		t.Fatalf("expected 401 before login, got %d", code)
	}
	c = setupAndLogin(t, srv)
	// second setup blocked
	if code, _ := c.req("POST", "/api/setup", map[string]any{"shop_name": "x", "admin_username": "a", "admin_password": "123456", "admin_name": "b"}); code != 409 {
		t.Fatalf("second setup expected 409, got %d", code)
	}
	// weak password for new user rejected
	if code, _ := c.req("POST", "/api/users", map[string]any{"username": "u1", "full_name": "U", "password": "123", "role": "cashier"}); code != 400 {
		t.Fatalf("short password expected 400, got %d", code)
	}
	// can't deactivate last admin
	if code, _ := c.req("PUT", "/api/users/1", map[string]any{"active": false}); code != 400 {
		t.Fatalf("deactivating last admin expected 400, got %d", code)
	}
}
