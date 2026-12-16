package app

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

func (a *App) handleDashboard(w http.ResponseWriter, r *http.Request) {
	today := TodayJalali()
	month := JalaliMonth(today)

	var todayTotal float64
	var todayCount int64
	_ = a.db.QueryRow(`SELECT COALESCE(SUM(total),0), COUNT(*) FROM sales WHERE status='confirmed' AND doc_type='invoice' AND date=?`, today).Scan(&todayTotal, &todayCount)
	monthTotals := a.salesTotals(month+"/01", today)

	var customerDebt float64
	_ = a.db.QueryRow(`SELECT COALESCE(SUM(bal),0) FROM (
		SELECT SUM(l.debit-l.credit) AS bal FROM party_ledger l WHERE l.party_type='customer' GROUP BY l.party_id HAVING bal > 0)`).Scan(&customerDebt)

	var lowStock int64
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM products p WHERE p.active=1 AND p.kind='goods' AND p.min_stock>0
		AND COALESCE((SELECT SUM(m.qty) FROM stock_moves m WHERE m.product_id=p.id),0) <= p.min_stock`).Scan(&lowStock)

	weekAhead, _ := JalaliAddDays(today, 7)
	var chequesDueCount int64
	var chequesDueAmount float64
	_ = a.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(amount),0) FROM cheques WHERE status='pending' AND direction='received' AND due_date>=? AND due_date<=?`, today, weekAhead).Scan(&chequesDueCount, &chequesDueAmount)

	var overdueCount int64
	var overdueAmount float64
	_ = a.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(amount-paid_amount),0) FROM installments WHERE status<>'paid' AND due_date<?`, today).Scan(&overdueCount, &overdueAmount)

	// last 14 days chart
	type chartPoint struct {
		Date  string  `json:"date"`
		Label string  `json:"label"`
		Total float64 `json:"total"`
	}
	chart := []chartPoint{}
	fromDate, _ := JalaliAddDays(today, -13)
	if fromDate == "" {
		fromDate = today
	}
	salesByDate := map[string]float64{}
	rows, err := a.db.Query(`SELECT date, COALESCE(SUM(total),0) FROM sales WHERE status='confirmed' AND doc_type='invoice' AND date>=? AND date<=? GROUP BY date`, fromDate, today)
	if err == nil {
		for rows.Next() {
			var d string
			var t float64
			if rows.Scan(&d, &t) == nil {
				salesByDate[d] = t
			}
		}
		rows.Close()
	}
	for i := 13; i >= 0; i-- {
		d, err := JalaliAddDays(today, -i)
		if err != nil {
			continue
		}
		label := d
		if len(d) >= 10 {
			label = d[8:10]
		}
		chart = append(chart, chartPoint{Date: d, Label: label, Total: round2(salesByDate[d])})
	}

	// top products this month
	type topItem struct {
		Name  string  `json:"name"`
		Qty   float64 `json:"qty"`
		Total float64 `json:"total"`
	}
	top := []topItem{}
	trows, err := a.db.Query(`SELECT si.description, SUM(si.qty), SUM(si.total) FROM sale_items si JOIN sales s ON s.id=si.sale_id
		WHERE s.status='confirmed' AND s.doc_type='invoice' AND s.date>=? AND s.date<=? GROUP BY si.description ORDER BY 3 DESC LIMIT 5`, month+"/01", today)
	if err == nil {
		for trows.Next() {
			var x topItem
			if trows.Scan(&x.Name, &x.Qty, &x.Total) == nil {
				x.Qty = round2(x.Qty)
				x.Total = round2(x.Total)
				top = append(top, x)
			}
		}
		trows.Close()
	}

	// recent sales
	recent := []SaleDetail{}
	rrows, err := a.db.Query(saleSelect+` ORDER BY s.id DESC LIMIT 8`)
	if err == nil {
		for rrows.Next() {
			if s, err := scanSale(rrows); err == nil {
				recent = append(recent, s)
			}
		}
		rrows.Close()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"today": today, "month": month,
		"today_total": round2(todayTotal), "today_count": todayCount,
		"month_totals": monthTotals,
		"customer_debt": round2(customerDebt),
		"low_stock_count": lowStock,
		"cheques_due_count": chequesDueCount, "cheques_due_amount": round2(chequesDueAmount),
		"overdue_installments_count": overdueCount, "overdue_installments_amount": round2(overdueAmount),
		"chart": chart, "top_products": top, "recent_sales": recent,
	})
}

// ---- quick keys ----

func (a *App) handleListQuickKeys(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(`SELECT q.id, q.product_id, COALESCE(q.label,''), q.sort, p.name, COALESCE(p.barcode,''), p.price_retail, p.unit, p.kind, p.active,
		COALESCE((SELECT SUM(m.qty) FROM stock_moves m WHERE m.product_id=p.id),0)
		FROM quick_keys q JOIN products p ON p.id=q.product_id ORDER BY q.sort, q.id`)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		ID          int64   `json:"id"`
		ProductID   int64   `json:"product_id"`
		Label       string  `json:"label"`
		Sort        int64   `json:"sort"`
		Name        string  `json:"name"`
		Barcode     string  `json:"barcode"`
		PriceRetail float64 `json:"price_retail"`
		Unit        string  `json:"unit"`
		Kind        string  `json:"kind"`
		Active      bool    `json:"active"`
		Stock       float64 `json:"stock"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		var act int
		if rows.Scan(&x.ID, &x.ProductID, &x.Label, &x.Sort, &x.Name, &x.Barcode, &x.PriceRetail, &x.Unit, &x.Kind, &act, &x.Stock) == nil {
			x.Active = act == 1
			out = append(out, x)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleCreateQuickKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProductID int64  `json:"product_id"`
		Label     string `json:"label"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	if in.ProductID <= 0 {
		writeAppErr(w, badReq("کالا را انتخاب کنید"))
		return
	}
	var n int
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM quick_keys WHERE product_id=?`, in.ProductID).Scan(&n)
	if n > 0 {
		writeAppErr(w, errf(http.StatusConflict, "DUPLICATE", "این کالا قبلاً در کلیدهای سریع است"))
		return
	}
	var sort int64
	_ = a.db.QueryRow(`SELECT COALESCE(MAX(sort),0)+1 FROM quick_keys`).Scan(&sort)
	res, err := a.db.Exec(`INSERT INTO quick_keys(product_id, label, sort) VALUES(?,?,?)`, in.ProductID, strings.TrimSpace(in.Label), sort)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (a *App) handleDeleteQuickKey(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	_, _ = a.db.Exec(`DELETE FROM quick_keys WHERE id=?`, id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- shifts ----

type ShiftSummary struct {
	ID             int64   `json:"id"`
	UserID         int64   `json:"user_id"`
	UserName       string  `json:"user_name"`
	OpenedAt       int64   `json:"opened_at"`
	ClosedAt       int64   `json:"closed_at"`
	OpeningCash    float64 `json:"opening_cash"`
	ClosingCash    float64 `json:"closing_cash"`
	Status         string  `json:"status"`
	Note           string  `json:"note"`
	SalesCash      float64 `json:"sales_cash"`
	SalesCard      float64 `json:"sales_card"`
	SalesCredit    float64 `json:"sales_credit"`
	ReturnsCash    float64 `json:"returns_cash"`
	ReturnsCard    float64 `json:"returns_card"`
	ReturnsCredit  float64 `json:"returns_credit"`
	ReceiptsCash   float64 `json:"receipts_cash"`
	ReceiptsCard   float64 `json:"receipts_card"`
	ReceiptsCheque float64 `json:"receipts_cheque"`
	SalesCount     int64   `json:"sales_count"`
	ReturnCount    int64   `json:"return_count"`
	ExpectedCash   float64 `json:"expected_cash"`
	CashDifference float64 `json:"cash_difference"`
}

func (a *App) shiftSummary(id int64) (ShiftSummary, error) {
	var s ShiftSummary
	var closedAt sql.NullInt64
	var closingCash sql.NullFloat64
	err := a.db.QueryRow(`SELECT sh.id, sh.user_id, COALESCE(u.full_name,''), sh.opened_at, sh.closed_at, sh.opening_cash, sh.closing_cash, sh.status, COALESCE(sh.note,'')
		FROM shifts sh LEFT JOIN users u ON u.id=sh.user_id WHERE sh.id=?`, id).
		Scan(&s.ID, &s.UserID, &s.UserName, &s.OpenedAt, &closedAt, &s.OpeningCash, &closingCash, &s.Status, &s.Note)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return s, notFound("شیفت پیدا نشد")
		}
		return s, err
	}
	if closedAt.Valid {
		s.ClosedAt = closedAt.Int64
	}
	if closingCash.Valid {
		s.ClosingCash = closingCash.Float64
	}
	_ = a.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN doc_type='invoice' THEN paid_cash ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='invoice' THEN paid_card ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='invoice' THEN credit ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='return' THEN paid_cash ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='return' THEN paid_card ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='return' THEN credit ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='invoice' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='return' THEN 1 ELSE 0 END),0)
		FROM sales WHERE shift_id=? AND status='confirmed'`, id).
		Scan(&s.SalesCash, &s.SalesCard, &s.SalesCredit, &s.ReturnsCash, &s.ReturnsCard, &s.ReturnsCredit, &s.SalesCount, &s.ReturnCount)
	_ = a.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN kind='receipt' AND method='cash' THEN amount ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN kind='receipt' AND method='card' THEN amount ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN kind='receipt' AND method='cheque' THEN amount ELSE 0 END),0)
		FROM payments WHERE shift_id=?`, id).Scan(&s.ReceiptsCash, &s.ReceiptsCard, &s.ReceiptsCheque)
	s.ExpectedCash = round2(s.OpeningCash + s.SalesCash - s.ReturnsCash + s.ReceiptsCash)
	if s.Status == "closed" {
		s.CashDifference = round2(s.ClosingCash - s.ExpectedCash)
	}
	return s, nil
}

func (a *App) handleCurrentShift(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r)
	var id int64
	err := a.db.QueryRow(`SELECT id FROM shifts WHERE user_id=? AND status='open' ORDER BY id DESC LIMIT 1`, u.ID).Scan(&id)
	if err != nil {
		writeJSON(w, http.StatusOK, nil)
		return
	}
	s, err := a.shiftSummary(id)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

func (a *App) handleOpenShift(w http.ResponseWriter, r *http.Request) {
	var in struct {
		OpeningCash float64 `json:"opening_cash"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	if in.OpeningCash < 0 {
		writeAppErr(w, badReq("موجودی اولیه نمی‌تواند منفی باشد"))
		return
	}
	u := userFromCtx(r)
	var existing int64
	if err := a.db.QueryRow(`SELECT id FROM shifts WHERE user_id=? AND status='open' LIMIT 1`, u.ID).Scan(&existing); err == nil && existing > 0 {
		writeAppErr(w, errf(http.StatusConflict, "SHIFT_OPEN", "شما یک شیفت باز دارید"))
		return
	}
	res, err := a.db.Exec(`INSERT INTO shifts(user_id, opened_at, opening_cash, status) VALUES(?,?,?,'open')`, u.ID, time.Now().Unix(), round2(in.OpeningCash))
	if err != nil {
		writeAppErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	s, _ := a.shiftSummary(id)
	writeJSON(w, http.StatusCreated, s)
}

func (a *App) handleCloseShift(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var in struct {
		ClosingCash float64 `json:"closing_cash"`
		Note        string  `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	if in.ClosingCash < 0 {
		writeAppErr(w, badReq("موجودی پایانی نمی‌تواند منفی باشد"))
		return
	}
	u := userFromCtx(r)
	var owner int64
	var status string
	if err := a.db.QueryRow(`SELECT user_id, status FROM shifts WHERE id=?`, id).Scan(&owner, &status); err != nil {
		writeAppErr(w, notFound("شیفت پیدا نشد"))
		return
	}
	if status != "open" {
		writeAppErr(w, badReq("این شیفت قبلاً بسته شده است"))
		return
	}
	if owner != u.ID && u.Role != "admin" {
		writeAppErr(w, errf(http.StatusForbidden, "FORBIDDEN", "فقط صاحب شیفت یا مدیر می‌تواند آن را ببندد"))
		return
	}
	if _, err := a.db.Exec(`UPDATE shifts SET closed_at=?, closing_cash=?, note=?, status='closed' WHERE id=?`, time.Now().Unix(), round2(in.ClosingCash), strings.TrimSpace(in.Note), id); err != nil {
		writeAppErr(w, err)
		return
	}
	s, _ := a.shiftSummary(id)
	a.audit(u.ID, "close_shift", "shift", id, "")
	writeJSON(w, http.StatusOK, s)
}

func (a *App) handleListShifts(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(`SELECT id FROM shifts ORDER BY id DESC LIMIT 50`)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	ids := []int64{}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []ShiftSummary{}
	for _, id := range ids {
		if s, err := a.shiftSummary(id); err == nil {
			out = append(out, s)
		}
	}
	writeJSON(w, http.StatusOK, out)
}
