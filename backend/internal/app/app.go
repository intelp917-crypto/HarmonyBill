package app

import (
	"context"
	"database/sql"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"harmonybill/internal/web"
)

type App struct {
	db        *sql.DB
	DBPath    string
	DataDir   string
	secret    []byte
	webFS     fs.FS
	webDir    string
	Version   string
	startTime time.Time
}

// New opens the database and prepares the application.
func New(dataDir, webDir, version string) (*App, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(dataDir, "harmonybill.db")
	db, err := openDB(dbPath)
	if err != nil {
		return nil, err
	}
	a := &App{db: db, DBPath: dbPath, DataDir: dataDir, webDir: webDir, Version: version, startTime: time.Now()}
	a.secret = []byte(a.getSetting("jwt_secret"))
	if webDir == "" {
		if sub, err := web.Dist(); err == nil {
			a.webFS = sub
		}
	}
	return a, nil
}

func (a *App) Close() { _ = a.db.Close() }

// DB returns the underlying database (used by tests).
func (a *App) DB() *sql.DB { return a.db }

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	all := []string{"admin", "cashier", "warehouse", "accountant"}
	admin := []string{"admin"}
	acc := []string{"admin", "accountant"}
	wh := []string{"admin", "warehouse"}
	front := []string{"admin", "cashier", "accountant"}
	pos := []string{"admin", "cashier"}
	inv := []string{"admin", "warehouse", "accountant"}

	// ---- public ----
	mux.HandleFunc("POST /api/auth/login", a.handleLogin)
	mux.HandleFunc("GET /api/setup/status", a.handleSetupStatus)
	mux.HandleFunc("POST /api/setup", a.handleSetup)
	mux.HandleFunc("GET /api/license", a.handleLicenseStatus)
	mux.HandleFunc("POST /api/license/activate", a.handleLicenseActivate)
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": a.Version})
	})

	// ---- auth / users ----
	mux.HandleFunc("GET /api/auth/me", a.authAlways(a.handleMe, all))
	mux.HandleFunc("POST /api/auth/verify-password", a.authAlways(a.handleVerifyPassword, all))
	mux.HandleFunc("GET /api/users", a.auth(a.handleListUsers, admin))
	mux.HandleFunc("POST /api/users", a.auth(a.handleCreateUser, admin))
	mux.HandleFunc("PUT /api/users/{id}", a.auth(a.handleUpdateUser, admin))

	// ---- settings / license / system ----
	mux.HandleFunc("GET /api/settings", a.auth(a.handleGetSettings, all))
	mux.HandleFunc("PUT /api/settings", a.auth(a.handleUpdateSettings, admin))
	mux.HandleFunc("DELETE /api/license", a.authAlways(a.handleLicenseRemove, admin))
	mux.HandleFunc("GET /api/system/info", a.auth(a.handleSystemInfo, all))
	mux.HandleFunc("GET /api/system/usb", a.auth(a.handleListUSB, admin))
	mux.HandleFunc("POST /api/system/{action}", a.authAlways(a.handlePower, admin))
	mux.HandleFunc("POST /api/backup/export", a.authAlways(a.handleBackupExport, admin))
	mux.HandleFunc("POST /api/backup/restore/upload", a.authAlways(a.handleBackupRestoreUpload, admin))
	mux.HandleFunc("POST /api/backup/restore/file", a.authAlways(a.handleBackupRestoreFile, admin))
	mux.HandleFunc("POST /api/print/thermal", a.authAlways(a.handlePrintThermal, all))
	mux.HandleFunc("GET /api/keyboard", a.authAlways(a.handleKeyboard, all))
	mux.HandleFunc("POST /api/keyboard/toggle", a.authAlways(a.handleKeyboardToggle, all))

	// ---- dashboard ----
	mux.HandleFunc("GET /api/dashboard", a.auth(a.handleDashboard, all))

	// ---- categories ----
	mux.HandleFunc("GET /api/categories", a.auth(a.handleListCategories, all))
	mux.HandleFunc("POST /api/categories", a.auth(a.handleSaveCategory, wh))
	mux.HandleFunc("PUT /api/categories/{id}", a.auth(a.handleSaveCategory, wh))
	mux.HandleFunc("DELETE /api/categories/{id}", a.auth(a.handleDeleteCategory, wh))

	// ---- products ----
	mux.HandleFunc("GET /api/products", a.auth(a.handleListProducts, all))
	mux.HandleFunc("GET /api/products/{id}", a.auth(a.handleGetProduct, all))
	mux.HandleFunc("POST /api/products", a.auth(a.handleCreateProduct, wh))
	mux.HandleFunc("PUT /api/products/{id}", a.auth(a.handleUpdateProduct, wh))
	mux.HandleFunc("DELETE /api/products/{id}", a.auth(a.handleDeleteProduct, admin))
	mux.HandleFunc("GET /api/products/barcode/{code}", a.auth(a.handleProductByBarcode, all))
	mux.HandleFunc("DELETE /api/variants/{id}", a.auth(a.handleDeleteVariant, wh))
	mux.HandleFunc("GET /api/serials", a.auth(a.handleListSerials, all))
	mux.HandleFunc("POST /api/serials", a.auth(a.handleAddSerials, wh))
	mux.HandleFunc("DELETE /api/serials/{id}", a.auth(a.handleDeleteSerial, wh))
	mux.HandleFunc("POST /api/import/products", a.auth(a.handleImportProducts, wh))
	mux.HandleFunc("POST /api/import/customers", a.auth(a.handleImportCustomers, front))

	// ---- inventory ----
	mux.HandleFunc("GET /api/warehouses", a.auth(a.handleListWarehouses, all))
	mux.HandleFunc("POST /api/warehouses", a.auth(a.handleCreateWarehouse, wh))
	mux.HandleFunc("PUT /api/warehouses/{id}", a.auth(a.handleUpdateWarehouse, wh))
	mux.HandleFunc("DELETE /api/warehouses/{id}", a.auth(a.handleDeleteWarehouse, admin))
	mux.HandleFunc("GET /api/inventory", a.auth(a.handleInventoryList, inv))
	mux.HandleFunc("GET /api/inventory/card", a.auth(a.handleStockCard, inv))
	mux.HandleFunc("POST /api/inventory/adjust", a.auth(a.handleInventoryAdjust, wh))
	mux.HandleFunc("GET /api/transfers", a.auth(a.handleListTransfers, inv))
	mux.HandleFunc("POST /api/transfers", a.auth(a.handleCreateTransfer, wh))
	mux.HandleFunc("DELETE /api/transfers/{id}", a.auth(a.handleDeleteTransfer, wh))

	// ---- sales ----
	mux.HandleFunc("GET /api/sales", a.auth(a.handleListSales, all))
	mux.HandleFunc("GET /api/sales/{id}", a.auth(a.handleGetSale, all))
	mux.HandleFunc("POST /api/sales", a.auth(a.handleCreateSale, pos))
	mux.HandleFunc("POST /api/sales/{id}/void", a.auth(a.handleVoidSale, pos))

	// ---- purchases ----
	mux.HandleFunc("GET /api/purchases", a.auth(a.handleListPurchases, wh))
	mux.HandleFunc("GET /api/purchases/{id}", a.auth(a.handleGetPurchase, wh))
	mux.HandleFunc("POST /api/purchases", a.auth(a.handleCreatePurchase, wh))
	mux.HandleFunc("POST /api/purchases/{id}/void", a.auth(a.handleVoidPurchase, wh))

	// ---- customers & suppliers ----
	mux.HandleFunc("GET /api/customers", a.auth(func(w http.ResponseWriter, r *http.Request) { a.listParties(w, r, "customers") }, all))
	mux.HandleFunc("GET /api/customers/{id}/statement", a.auth(func(w http.ResponseWriter, r *http.Request) { a.handlePartyStatement(w, r, "customers", "customer") }, front))
	mux.HandleFunc("POST /api/customers", a.auth(func(w http.ResponseWriter, r *http.Request) { a.saveParty(w, r, "customers", "customer") }, front))
	mux.HandleFunc("PUT /api/customers/{id}", a.auth(func(w http.ResponseWriter, r *http.Request) { a.saveParty(w, r, "customers", "customer") }, front))
	mux.HandleFunc("DELETE /api/customers/{id}", a.auth(func(w http.ResponseWriter, r *http.Request) { a.handleDeleteParty(w, r, "customers", "customer") }, acc))
	mux.HandleFunc("GET /api/suppliers", a.auth(func(w http.ResponseWriter, r *http.Request) { a.listParties(w, r, "suppliers") }, all))
	mux.HandleFunc("GET /api/suppliers/{id}/statement", a.auth(func(w http.ResponseWriter, r *http.Request) { a.handlePartyStatement(w, r, "suppliers", "supplier") }, wh))
	mux.HandleFunc("POST /api/suppliers", a.auth(func(w http.ResponseWriter, r *http.Request) { a.saveParty(w, r, "suppliers", "supplier") }, wh))
	mux.HandleFunc("PUT /api/suppliers/{id}", a.auth(func(w http.ResponseWriter, r *http.Request) { a.saveParty(w, r, "suppliers", "supplier") }, wh))
	mux.HandleFunc("DELETE /api/suppliers/{id}", a.auth(func(w http.ResponseWriter, r *http.Request) { a.handleDeleteParty(w, r, "suppliers", "supplier") }, admin))

	// ---- payments, cheques, installments ----
	mux.HandleFunc("GET /api/payments", a.auth(a.handleListPayments, front))
	mux.HandleFunc("POST /api/payments", a.auth(a.handleCreatePayment, front))
	mux.HandleFunc("GET /api/cheques", a.auth(a.handleListCheques, front))
	mux.HandleFunc("POST /api/cheques/{id}/{action}", a.auth(a.handleSettleCheque, front))
	mux.HandleFunc("GET /api/installments", a.auth(a.handleListInstallments, front))
	mux.HandleFunc("POST /api/installments/{id}/pay", a.auth(a.handlePayInstallment, front))

	// ---- accounting ----
	mux.HandleFunc("GET /api/accounts", a.auth(a.handleListAccounts, acc))
	mux.HandleFunc("POST /api/accounts", a.auth(a.handleCreateAccount, acc))
	mux.HandleFunc("PUT /api/accounts/{id}", a.auth(a.handleUpdateAccount, acc))
	mux.HandleFunc("DELETE /api/accounts/{id}", a.auth(a.handleDeleteAccount, acc))
	mux.HandleFunc("GET /api/journal", a.auth(a.handleListJournal, acc))
	mux.HandleFunc("GET /api/journal/{id}", a.auth(a.handleGetJournal, acc))
	mux.HandleFunc("POST /api/journal", a.auth(a.handleCreateJournal, acc))
	mux.HandleFunc("DELETE /api/journal/{id}", a.auth(a.handleDeleteJournal, admin))

	// ---- reports ----
	mux.HandleFunc("GET /api/reports/trial-balance", a.auth(a.handleTrialBalance, acc))
	mux.HandleFunc("GET /api/reports/income-statement", a.auth(a.handleIncomeStatement, acc))
	mux.HandleFunc("GET /api/reports/balance-sheet", a.auth(a.handleBalanceSheet, acc))
	mux.HandleFunc("GET /api/reports/vat", a.auth(a.handleVATReport, acc))
	mux.HandleFunc("GET /api/reports/sales", a.auth(a.handleSalesReport, acc))
	mux.HandleFunc("GET /api/reports/purchases", a.auth(a.handlePurchasesReport, acc))
	mux.HandleFunc("GET /api/reports/profit", a.auth(a.handleProfitReport, acc))
	mux.HandleFunc("GET /api/reports/inventory", a.auth(a.handleInventoryReport, acc))
	mux.HandleFunc("GET /api/reports/customer-debts", a.auth(a.handleCustomerDebtsReport, acc))
	mux.HandleFunc("GET /api/reports/cheques", a.auth(a.handleChequesReport, acc))
	mux.HandleFunc("GET /api/reports/payroll", a.auth(a.proOnly(a.handlePayrollReport), acc))
	mux.HandleFunc("GET /api/reports/attendance", a.auth(a.proOnly(a.handleAttendanceReport), acc))

	// ---- employees, attendance, payroll (paid plans only) ----
	mux.HandleFunc("GET /api/employees", a.auth(a.proOnly(a.handleListEmployees), acc))
	mux.HandleFunc("POST /api/employees", a.auth(a.proOnly(a.handleSaveEmployee), admin))
	mux.HandleFunc("PUT /api/employees/{id}", a.auth(a.proOnly(a.handleSaveEmployee), admin))
	mux.HandleFunc("DELETE /api/employees/{id}", a.auth(a.proOnly(a.handleDeleteEmployee), admin))
	mux.HandleFunc("GET /api/attendance", a.auth(a.proOnly(a.handleListAttendance), acc))
	mux.HandleFunc("POST /api/attendance", a.auth(a.proOnly(a.handleSaveAttendance), admin))
	mux.HandleFunc("DELETE /api/attendance/{id}", a.auth(a.proOnly(a.handleDeleteAttendance), admin))
	mux.HandleFunc("GET /api/payroll", a.auth(a.proOnly(a.handleListPayroll), acc))
	mux.HandleFunc("POST /api/payroll", a.auth(a.proOnly(a.handleCreatePayroll), admin))
	mux.HandleFunc("DELETE /api/payroll/{id}", a.auth(a.proOnly(a.handleDeletePayroll), admin))

	// ---- quick keys & shifts ----
	mux.HandleFunc("GET /api/quick-keys", a.auth(a.handleListQuickKeys, all))
	mux.HandleFunc("POST /api/quick-keys", a.auth(a.handleCreateQuickKey, pos))
	mux.HandleFunc("DELETE /api/quick-keys/{id}", a.auth(a.handleDeleteQuickKey, pos))
	mux.HandleFunc("GET /api/shifts/current", a.auth(a.handleCurrentShift, all))
	mux.HandleFunc("POST /api/shifts/open", a.auth(a.handleOpenShift, pos))
	mux.HandleFunc("POST /api/shifts/{id}/close", a.auth(a.handleCloseShift, pos))
	mux.HandleFunc("GET /api/shifts", a.auth(a.handleListShifts, pos))

	// ---- static frontend ----
	mux.HandleFunc("/", a.handleStatic)

	return a.middleware(mux)
}

func (a *App) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				writeErr(w, http.StatusInternalServerError, "PANIC", "خطای غیرمنتظره داخلی")
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "same-origin")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *App) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "مسیر API پیدا نشد")
		return
	}
	var fsys fs.FS
	if a.webDir != "" {
		fsys = os.DirFS(a.webDir)
	} else if a.webFS != nil {
		fsys = a.webFS
	} else {
		http.Error(w, "frontend not built", http.StatusNotFound)
		return
	}
	clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if clean == "" || clean == "." {
		clean = "index.html"
	}
	if st, err := fs.Stat(fsys, clean); err != nil || st.IsDir() {
		// SPA fallback
		if strings.HasPrefix(clean, "assets/") || strings.Contains(path.Base(clean), ".") {
			http.NotFound(w, r)
			return
		}
		clean = "index.html"
	}
	data, err := fs.ReadFile(fsys, clean)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case strings.HasSuffix(clean, ".html"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
	case strings.HasSuffix(clean, ".js"):
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case strings.HasSuffix(clean, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case strings.HasSuffix(clean, ".svg"):
		w.Header().Set("Content-Type", "image/svg+xml")
	case strings.HasSuffix(clean, ".png"):
		w.Header().Set("Content-Type", "image/png")
	case strings.HasSuffix(clean, ".woff2"):
		w.Header().Set("Content-Type", "font/woff2")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case strings.HasSuffix(clean, ".woff"):
		w.Header().Set("Content-Type", "font/woff")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case strings.HasSuffix(clean, ".json"):
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	_, _ = w.Write(data)
}
