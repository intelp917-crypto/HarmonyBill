package app

import (
	"database/sql"
	"net/http"
	"strings"
)

func currentMonthRange() (string, string) {
	today := TodayJalali()
	month := JalaliMonth(today)
	return month + "/01", today
}

func (a *App) reportRange(r *http.Request) (string, string) {
	from, to := qStr(r, "from"), qStr(r, "to")
	defFrom, defTo := currentMonthRange()
	if from == "" {
		from = defFrom
	}
	if to == "" {
		to = defTo
	}
	return from, to
}

type tbRow struct {
	AccountID int64   `json:"account_id"`
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	Type      string  `json:"type"`
	Debit     float64 `json:"debit"`
	Credit    float64 `json:"credit"`
	Balance   float64 `json:"balance"`
}

func (a *App) trialBalanceRows(from, to string) ([]tbRow, float64, float64) {
	rows, err := a.db.Query(`SELECT a.id, a.code, a.name, a.type, COALESCE(SUM(l.debit),0), COALESCE(SUM(l.credit),0)
		FROM accounts a JOIN journal_lines l ON l.account_id=a.id JOIN journal_entries e ON e.id=l.entry_id
		WHERE a.is_group=0 AND e.date >= ? AND e.date <= ? GROUP BY a.id ORDER BY a.code`, from, to)
	if err != nil {
		return nil, 0, 0
	}
	defer rows.Close()
	out := []tbRow{}
	var td, tc float64
	for rows.Next() {
		var x tbRow
		if rows.Scan(&x.AccountID, &x.Code, &x.Name, &x.Type, &x.Debit, &x.Credit) == nil {
			x.Debit = round2(x.Debit)
			x.Credit = round2(x.Credit)
			x.Balance = round2(x.Debit - x.Credit)
			td += x.Debit
			tc += x.Credit
			out = append(out, x)
		}
	}
	return out, round2(td), round2(tc)
}

func (a *App) handleTrialBalance(w http.ResponseWriter, r *http.Request) {
	from, to := a.reportRange(r)
	rows, td, tc := a.trialBalanceRows(from, to)
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "rows": rows, "total_debit": td, "total_credit": tc})
}

func (a *App) handleIncomeStatement(w http.ResponseWriter, r *http.Request) {
	from, to := a.reportRange(r)
	rows, _, _ := a.trialBalanceRows(from, to)
	revenues := []tbRow{}
	expenses := []tbRow{}
	var totalRev, totalExp float64
	for _, x := range rows {
		switch x.Type {
		case "revenue":
			// revenue normal balance is credit, but sales_discount behaves as contra-revenue
			val := round2(x.Credit - x.Debit)
			x.Balance = val
			revenues = append(revenues, x)
			totalRev += val
		case "expense":
			val := round2(x.Debit - x.Credit)
			x.Balance = val
			expenses = append(expenses, x)
			totalExp += val
		}
	}
	totalRev, totalExp = round2(totalRev), round2(totalExp)
	writeJSON(w, http.StatusOK, map[string]any{
		"from": from, "to": to, "revenues": revenues, "expenses": expenses,
		"total_revenue": totalRev, "total_expense": totalExp, "net_profit": round2(totalRev - totalExp),
	})
}

func (a *App) handleBalanceSheet(w http.ResponseWriter, r *http.Request) {
	asOf := qStr(r, "as_of")
	if asOf == "" {
		asOf = TodayJalali()
	}
	rows, _, _ := a.trialBalanceRows("1300/01/01", asOf)
	assets, liabilities, equity := []tbRow{}, []tbRow{}, []tbRow{}
	var totalA, totalL, totalE, rev, exp float64
	for _, x := range rows {
		switch x.Type {
		case "asset":
			x.Balance = round2(x.Debit - x.Credit)
			assets = append(assets, x)
			totalA += x.Balance
		case "liability":
			x.Balance = round2(x.Credit - x.Debit)
			liabilities = append(liabilities, x)
			totalL += x.Balance
		case "equity":
			x.Balance = round2(x.Credit - x.Debit)
			equity = append(equity, x)
			totalE += x.Balance
		case "revenue":
			rev += x.Credit - x.Debit
		case "expense":
			exp += x.Debit - x.Credit
		}
	}
	netIncome := round2(rev - exp)
	totalA, totalL, totalE = round2(totalA), round2(totalL), round2(totalE)
	writeJSON(w, http.StatusOK, map[string]any{
		"as_of": asOf, "assets": assets, "liabilities": liabilities, "equity": equity,
		"total_assets": totalA, "total_liabilities": totalL, "total_equity": totalE,
		"net_income": netIncome, "total_liabilities_and_equity": round2(totalL + totalE + netIncome),
	})
}

func (a *App) handleVATReport(w http.ResponseWriter, r *http.Request) {
	from, to := a.reportRange(r)
	var salesTax, returnTax, purchaseTax, purchaseReturnTax float64
	_ = a.db.QueryRow(`SELECT COALESCE(SUM(CASE WHEN doc_type='invoice' THEN tax ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN tax ELSE 0 END),0)
		FROM sales WHERE status='confirmed' AND date>=? AND date<=?`, from, to).Scan(&salesTax, &returnTax)
	_ = a.db.QueryRow(`SELECT COALESCE(SUM(CASE WHEN doc_type='purchase' THEN tax ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN tax ELSE 0 END),0)
		FROM purchases WHERE status='confirmed' AND date>=? AND date<=?`, from, to).Scan(&purchaseTax, &purchaseReturnTax)
	type rateRow struct {
		Rate      float64 `json:"rate"`
		SalesTax  float64 `json:"sales_tax"`
		ReturnTax float64 `json:"return_tax"`
		Base      float64 `json:"base"`
	}
	rows, _ := a.db.Query(`SELECT tax_rate, COALESCE(SUM(CASE WHEN doc_type='invoice' THEN tax ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN tax ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='invoice' THEN total-tax ELSE 0 END),0) - COALESCE(SUM(CASE WHEN doc_type='return' THEN total-tax ELSE 0 END),0)
		FROM sales WHERE status='confirmed' AND date>=? AND date<=? GROUP BY tax_rate ORDER BY tax_rate`, from, to)
	byRate := []rateRow{}
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var x rateRow
			if rows.Scan(&x.Rate, &x.SalesTax, &x.ReturnTax, &x.Base) == nil {
				byRate = append(byRate, x)
			}
		}
	}
	outputTax := round2(salesTax - returnTax)
	inputTax := round2(purchaseTax - purchaseReturnTax)
	writeJSON(w, http.StatusOK, map[string]any{
		"from": from, "to": to,
		"sales_tax": round2(salesTax), "return_tax": round2(returnTax), "output_tax": outputTax,
		"purchase_tax": round2(purchaseTax), "purchase_return_tax": round2(purchaseReturnTax), "input_tax": inputTax,
		"net_payable": round2(outputTax - inputTax), "by_rate": byRate,
	})
}

// ---- sales & profit report ----

type reportTotals struct {
	InvoiceCount int64   `json:"invoice_count"`
	ReturnCount  int64   `json:"return_count"`
	GrossSales   float64 `json:"gross_sales"`
	Returns      float64 `json:"returns"`
	Discount     float64 `json:"discount"`
	Tax          float64 `json:"tax"`
	NetSales     float64 `json:"net_sales"`
	Cogs         float64 `json:"cogs"`
	Profit       float64 `json:"profit"`
	Cash         float64 `json:"cash"`
	Card         float64 `json:"card"`
	Credit       float64 `json:"credit"`
}

func (a *App) salesTotals(from, to string) reportTotals {
	var t reportTotals
	_ = a.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN doc_type='invoice' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='return' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='invoice' THEN total-tax ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='return' THEN total-tax ELSE 0 END),0),
		COALESCE(SUM(discount),0), COALESCE(SUM(tax),0),
		COALESCE(SUM(CASE WHEN doc_type='invoice' THEN paid_cash ELSE 0 END),0) - COALESCE(SUM(CASE WHEN doc_type='return' THEN paid_cash ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='invoice' THEN paid_card ELSE 0 END),0) - COALESCE(SUM(CASE WHEN doc_type='return' THEN paid_card ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='invoice' THEN credit ELSE 0 END),0) - COALESCE(SUM(CASE WHEN doc_type='return' THEN credit ELSE 0 END),0)
		FROM sales WHERE status='confirmed' AND doc_type IN ('invoice','return') AND date>=? AND date<=?`, from, to).
		Scan(&t.InvoiceCount, &t.ReturnCount, &t.GrossSales, &t.Returns, &t.Discount, &t.Tax, &t.Cash, &t.Card, &t.Credit)
	var cogsIn, cogsOut float64
	_ = a.db.QueryRow(`SELECT COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN si.unit_cost*si.qty ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN s.doc_type='return' THEN si.unit_cost*si.qty ELSE 0 END),0)
		FROM sale_items si JOIN sales s ON s.id=si.sale_id
		WHERE s.status='confirmed' AND s.date>=? AND s.date<=?`, from, to).Scan(&cogsIn, &cogsOut)
	t.GrossSales = round2(t.GrossSales)
	t.Returns = round2(t.Returns)
	t.Discount = round2(t.Discount)
	t.Tax = round2(t.Tax)
	t.NetSales = round2(t.GrossSales - t.Returns)
	t.Cogs = round2(cogsIn - cogsOut)
	t.Profit = round2(t.NetSales - t.Cogs)
	t.Cash, t.Card, t.Credit = round2(t.Cash), round2(t.Card), round2(t.Credit)
	return t
}

func (a *App) handleSalesReport(w http.ResponseWriter, r *http.Request) {
	from, to := a.reportRange(r)
	group := qStr(r, "group")
	if group == "" {
		group = "day"
	}
	totals := a.salesTotals(from, to)
	type gRow struct {
		Key     string  `json:"key"`
		Label   string  `json:"label"`
		Sales   float64 `json:"sales"`
		Returns float64 `json:"returns"`
		Net     float64 `json:"net"`
		Cogs    float64 `json:"cogs"`
		Profit  float64 `json:"profit"`
		Count   int64   `json:"count"`
	}
	rowsOut := []gRow{}
	switch group {
	case "day", "month":
		expr := "s.date"
		if group == "month" {
			expr = "substr(s.date,1,7)"
		}
		rows, err := a.db.Query(`SELECT `+expr+` AS k,
			COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN s.total-s.tax ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN s.doc_type='return' THEN s.total-s.tax ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN 1 ELSE 0 END),0)
			FROM sales s WHERE s.status='confirmed' AND s.doc_type IN ('invoice','return') AND s.date>=? AND s.date<=?
			GROUP BY k ORDER BY k`, from, to)
		if err != nil {
			writeAppErr(w, err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var x gRow
			if rows.Scan(&x.Key, &x.Sales, &x.Returns, &x.Count) == nil {
				x.Label = x.Key
				x.Sales, x.Returns = round2(x.Sales), round2(x.Returns)
				x.Net = round2(x.Sales - x.Returns)
				rowsOut = append(rowsOut, x)
			}
		}
		rows.Close()
		// fill cogs per group
		crows, err := a.db.Query(`SELECT `+strings.ReplaceAll(expr, "s.date", "s.date")+` AS k,
			COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN si.unit_cost*si.qty ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN s.doc_type='return' THEN si.unit_cost*si.qty ELSE 0 END),0)
			FROM sale_items si JOIN sales s ON s.id=si.sale_id WHERE s.status='confirmed' AND s.date>=? AND s.date<=? GROUP BY k`, from, to)
		if err == nil {
			cogsMap := map[string]float64{}
			for crows.Next() {
				var k string
				var ci, co float64
				if crows.Scan(&k, &ci, &co) == nil {
					cogsMap[k] = round2(ci - co)
				}
			}
			crows.Close()
			for i := range rowsOut {
				rowsOut[i].Cogs = cogsMap[rowsOut[i].Key]
				rowsOut[i].Profit = round2(rowsOut[i].Net - rowsOut[i].Cogs)
			}
		}
	case "product", "category", "customer":
		var keyExpr, labelExpr, join string
		switch group {
		case "product":
			keyExpr = "CAST(COALESCE(si.product_id,0) AS TEXT)"
			labelExpr = "si.description"
			join = ""
		case "category":
			keyExpr = "CAST(COALESCE(p.category_id,0) AS TEXT)"
			labelExpr = "COALESCE(cat.name,'بدون گروه')"
			join = "LEFT JOIN products p ON p.id=si.product_id LEFT JOIN categories cat ON cat.id=p.category_id"
		case "customer":
			keyExpr = "CAST(COALESCE(s.customer_id,0) AS TEXT)"
			labelExpr = "COALESCE(c.name,'مشتری متفرقه')"
			join = "LEFT JOIN customers c ON c.id=s.customer_id"
		}
		rows, err := a.db.Query(`SELECT `+keyExpr+`, MAX(`+labelExpr+`),
			COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN si.total ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN s.doc_type='return' THEN si.total ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN si.unit_cost*si.qty ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN s.doc_type='return' THEN si.unit_cost*si.qty ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN s.doc_type='invoice' THEN 1 ELSE 0 END),0)
			FROM sale_items si JOIN sales s ON s.id=si.sale_id `+join+`
			WHERE s.status='confirmed' AND s.date>=? AND s.date<=? GROUP BY 1 ORDER BY 3 DESC LIMIT 500`, from, to)
		if err != nil {
			writeAppErr(w, err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var x gRow
			var cogsIn, cogsOut float64
			if rows.Scan(&x.Key, &x.Label, &x.Sales, &x.Returns, &cogsIn, &cogsOut, &x.Count) == nil {
				x.Sales, x.Returns = round2(x.Sales), round2(x.Returns)
				x.Net = round2(x.Sales - x.Returns)
				x.Cogs = round2(cogsIn - cogsOut)
				x.Profit = round2(x.Net - x.Cogs)
				rowsOut = append(rowsOut, x)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "group": group, "rows": rowsOut, "totals": totals})
}

func (a *App) handlePurchasesReport(w http.ResponseWriter, r *http.Request) {
	from, to := a.reportRange(r)
	var count, retCount int64
	var total, returns, tax float64
	_ = a.db.QueryRow(`SELECT COALESCE(SUM(CASE WHEN doc_type='purchase' THEN 1 ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN doc_type='purchase' THEN total ELSE 0 END),0), COALESCE(SUM(CASE WHEN doc_type='return' THEN total ELSE 0 END),0),
		COALESCE(SUM(tax),0) FROM purchases WHERE status='confirmed' AND date>=? AND date<=?`, from, to).Scan(&count, &retCount, &total, &returns, &tax)
	rows, err := a.db.Query(`SELECT p.date, p.number, p.doc_type, COALESCE(s.name,''), p.total, p.tax, p.status FROM purchases p LEFT JOIN suppliers s ON s.id=p.supplier_id
		WHERE p.date>=? AND p.date<=? ORDER BY p.date DESC, p.id DESC LIMIT 500`, from, to)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		Date     string  `json:"date"`
		Number   string  `json:"number"`
		DocType  string  `json:"doc_type"`
		Supplier string  `json:"supplier_name"`
		Total    float64 `json:"total"`
		Tax      float64 `json:"tax"`
		Status   string  `json:"status"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		if rows.Scan(&x.Date, &x.Number, &x.DocType, &x.Supplier, &x.Total, &x.Tax, &x.Status) == nil {
			out = append(out, x)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "purchase_count": count, "return_count": retCount,
		"total": round2(total), "returns": round2(returns), "net": round2(total - returns), "tax": round2(tax), "rows": out})
}

func (a *App) handleProfitReport(w http.ResponseWriter, r *http.Request) {
	from, to := a.reportRange(r)
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "totals": a.salesTotals(from, to)})
}

func (a *App) handleInventoryReport(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(`SELECT p.id, p.name, COALESCE(p.barcode,''), p.unit, p.cost, p.min_stock, p.price_retail,
		COALESCE((SELECT SUM(m.qty) FROM stock_moves m WHERE m.product_id=p.id),0) AS stock
		FROM products p WHERE p.active=1 AND p.kind='goods' ORDER BY p.name`)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		ProductID int64   `json:"product_id"`
		Name      string  `json:"name"`
		Barcode   string  `json:"barcode"`
		Unit      string  `json:"unit"`
		Cost      float64 `json:"cost"`
		MinStock  float64 `json:"min_stock"`
		Price     float64 `json:"price_retail"`
		Stock     float64 `json:"stock"`
		Value     float64 `json:"value"`
		Low       bool    `json:"low"`
	}
	out := []row{}
	var totalValue float64
	lowCount := 0
	for rows.Next() {
		var x row
		if rows.Scan(&x.ProductID, &x.Name, &x.Barcode, &x.Unit, &x.Cost, &x.MinStock, &x.Price, &x.Stock) != nil {
			continue
		}
		x.Stock = round2(x.Stock)
		x.Value = round2(x.Stock * x.Cost)
		x.Low = x.MinStock > 0 && x.Stock <= x.MinStock
		if x.Low {
			lowCount++
		}
		totalValue += x.Value
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, map[string]any{"as_of": TodayJalali(), "rows": out, "total_value": round2(totalValue), "low_count": lowCount})
}

func (a *App) handleCustomerDebtsReport(w http.ResponseWriter, r *http.Request) {
	today := TodayJalali()
	rows, err := a.db.Query(`SELECT c.id, c.name, COALESCE(c.phone,''),
		COALESCE((SELECT SUM(l.debit-l.credit) FROM party_ledger l WHERE l.party_type='customer' AND l.party_id=c.id),0) AS balance,
		COALESCE((SELECT SUM(x.amount-x.paid_amount) FROM installments x WHERE x.customer_id=c.id AND x.status<>'paid' AND x.due_date<?),0) AS overdue
		FROM customers c ORDER BY balance DESC`, today)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		CustomerID int64   `json:"customer_id"`
		Name       string  `json:"name"`
		Phone      string  `json:"phone"`
		Balance    float64 `json:"balance"`
		Overdue    float64 `json:"overdue"`
	}
	out := []row{}
	var total, totalOverdue float64
	for rows.Next() {
		var x row
		if rows.Scan(&x.CustomerID, &x.Name, &x.Phone, &x.Balance, &x.Overdue) == nil {
			x.Balance = round2(x.Balance)
			x.Overdue = round2(x.Overdue)
			if x.Balance > 0.009 || x.Overdue > 0.009 {
				total += x.Balance
				totalOverdue += x.Overdue
				out = append(out, x)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"as_of": today, "rows": out, "total": round2(total), "total_overdue": round2(totalOverdue)})
}

func (a *App) handleChequesReport(w http.ResponseWriter, r *http.Request) {
	from, to := a.reportRange(r)
	rows, err := a.db.Query(`SELECT ch.id, ch.number, COALESCE(ch.bank,''), ch.due_date, ch.amount, ch.direction, ch.status,
		CASE WHEN ch.party_type='customer' THEN COALESCE(c.name,'') ELSE COALESCE(s.name,'') END
		FROM cheques ch LEFT JOIN customers c ON c.id=ch.party_id AND ch.party_type='customer' LEFT JOIN suppliers s ON s.id=ch.party_id AND ch.party_type='supplier'
		WHERE ch.due_date>=? AND ch.due_date<=? ORDER BY ch.due_date ASC`, from, to)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		ID        int64   `json:"id"`
		Number    string  `json:"number"`
		Bank      string  `json:"bank"`
		DueDate   string  `json:"due_date"`
		Amount    float64 `json:"amount"`
		Direction string  `json:"direction"`
		Status    string  `json:"status"`
		Party     string  `json:"party_name"`
	}
	out := []row{}
	var receivedPending, issuedPending float64
	for rows.Next() {
		var x row
		if rows.Scan(&x.ID, &x.Number, &x.Bank, &x.DueDate, &x.Amount, &x.Direction, &x.Status, &x.Party) == nil {
			if x.Status == "pending" {
				if x.Direction == "received" {
					receivedPending += x.Amount
				} else {
					issuedPending += x.Amount
				}
			}
			out = append(out, x)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "rows": out, "received_pending": round2(receivedPending), "issued_pending": round2(issuedPending)})
}

func (a *App) handlePayrollReport(w http.ResponseWriter, r *http.Request) {
	ym := qStr(r, "year_month")
	if ym == "" {
		ym = JalaliMonth(TodayJalali())
	}
	rows, err := a.db.Query(`SELECT p.id, p.employee_id, e.name, p.year_month, p.base_salary, p.additions, p.deductions, p.advance, p.net, p.date, COALESCE(p.note,'')
		FROM payrolls p JOIN employees e ON e.id=p.employee_id WHERE p.year_month=? ORDER BY e.name`, ym)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	out := []Payroll{}
	var totalNet, totalExpense float64
	for rows.Next() {
		var p Payroll
		if rows.Scan(&p.ID, &p.EmployeeID, &p.Employee, &p.YearMonth, &p.BaseSalary, &p.Additions, &p.Deductions, &p.Advance, &p.Net, &p.Date, &p.Note) == nil {
			totalNet += p.Net
			totalExpense += p.BaseSalary + p.Additions
			out = append(out, p)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"year_month": ym, "rows": out, "total_net": round2(totalNet), "total_expense": round2(totalExpense)})
}

func (a *App) handleAttendanceReport(w http.ResponseWriter, r *http.Request) {
	ym := qStr(r, "year_month")
	if ym == "" {
		ym = JalaliMonth(TodayJalali())
	}
	rows, err := a.db.Query(`SELECT e.id, e.name, COALESCE(e.position,''),
		COALESCE(SUM(CASE WHEN at.kind='work' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN at.kind='leave' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN at.kind='rest' THEN 1 ELSE 0 END),0)
		FROM employees e LEFT JOIN attendance at ON at.employee_id=e.id AND substr(at.date,1,7)=?
		WHERE e.active=1 GROUP BY e.id ORDER BY e.name`, ym)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		EmployeeID int64   `json:"employee_id"`
		Name       string  `json:"name"`
		Position   string  `json:"position"`
		WorkDays   int64   `json:"work_days"`
		LeaveDays  int64   `json:"leave_days"`
		RestDays   int64   `json:"rest_days"`
		Hours      float64 `json:"hours"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		if rows.Scan(&x.EmployeeID, &x.Name, &x.Position, &x.WorkDays, &x.LeaveDays, &x.RestDays) == nil {
			out = append(out, x)
		}
	}
	rows.Close()
	for i := range out {
		hrows, err := a.db.Query(`SELECT COALESCE(check_in,''), COALESCE(check_out,'') FROM attendance WHERE employee_id=? AND substr(date,1,7)=? AND kind='work'`, out[i].EmployeeID, ym)
		if err == nil {
			for hrows.Next() {
				var ci, co string
				if hrows.Scan(&ci, &co) == nil {
					out[i].Hours = round2(out[i].Hours + calcHours(ci, co))
				}
			}
			hrows.Close()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"year_month": ym, "rows": out})
}

var _ = sql.ErrNoRows
