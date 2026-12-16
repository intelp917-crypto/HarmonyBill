package app

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

type SaleItemInput struct {
	ProductID   int64    `json:"product_id"`
	VariantID   int64    `json:"variant_id"`
	Description string   `json:"description"`
	Qty         float64  `json:"qty"`
	UnitPrice   float64  `json:"unit_price"`
	Discount    float64  `json:"discount"`
	Serials     []string `json:"serials"`
}

type InstallmentInput struct {
	DueDate string  `json:"due_date"`
	Amount  float64 `json:"amount"`
}

type SaleInput struct {
	DocType       string             `json:"doc_type"`
	Series        string             `json:"series"`
	Date          string             `json:"date"`
	CustomerID    int64              `json:"customer_id"`
	WarehouseID   int64              `json:"warehouse_id"`
	Items         []SaleItemInput    `json:"items"`
	Discount      float64            `json:"discount"`
	TaxRate       *float64           `json:"tax_rate"`
	PaidCash      float64            `json:"paid_cash"`
	PaidCard      float64            `json:"paid_card"`
	Note          string             `json:"note"`
	Installments  []InstallmentInput `json:"installments"`
	ManagerUser   string             `json:"manager_username"`
	ManagerPass   string             `json:"manager_password"`
}

func (a *App) defaultWarehouse(tx queryer) int64 {
	var id int64
	_ = tx.QueryRow(`SELECT id FROM warehouses ORDER BY is_default DESC, id ASC LIMIT 1`).Scan(&id)
	return id
}

func (a *App) warehouseExists(tx queryer, id int64) bool {
	var n int
	_ = tx.QueryRow(`SELECT COUNT(*) FROM warehouses WHERE id=?`, id).Scan(&n)
	return n > 0
}

// verifyManager checks an active admin's credentials (used for cashier approvals).
func (a *App) verifyManager(tx queryer, username, password string) bool {
	if username == "" || password == "" {
		return false
	}
	var hash string
	if err := tx.QueryRow(`SELECT password_hash FROM users WHERE username=? AND role='admin' AND active=1`, username).Scan(&hash); err != nil {
		return false
	}
	return checkPassword(hash, password)
}

func (a *App) createSale(tx *sql.Tx, in SaleInput, user *User, shiftID int64) (int64, error) {
	// ---- validation ----
	docType := in.DocType
	if docType == "" {
		docType = "invoice"
	}
	if !containsStr([]string{"invoice", "proforma", "return"}, docType) {
		return 0, badReq("نوع سند فروش نامعتبر است")
	}
	series := in.Series
	if series == "" {
		series = "official"
	}
	if !containsStr([]string{"official", "unofficial"}, series) {
		return 0, badReq("سری فاکتور نامعتبر است")
	}
	if docType == "proforma" {
		series = "unofficial"
	}
	date := in.Date
	if date == "" {
		date = TodayJalali()
	}
	date, err := NormalizeJalali(date)
	if err != nil {
		return 0, badReq("تاریخ سند نامعتبر است")
	}
	if len(in.Items) == 0 {
		return 0, badReq("حداقل یک قلم کالا یا خدمت اضافه کنید")
	}
	whID := in.WarehouseID
	if whID == 0 {
		whID = a.defaultWarehouse(tx)
	}
	if whID == 0 || !a.warehouseExists(tx, whID) {
		return 0, badReq("انبار انتخاب‌شده معتبر نیست")
	}
	if in.CustomerID > 0 {
		var n int
		_ = tx.QueryRow(`SELECT COUNT(*) FROM customers WHERE id=?`, in.CustomerID).Scan(&n)
		if n == 0 {
			return 0, badReq("مشتری انتخاب‌شده پیدا نشد")
		}
	}
	if in.PaidCash < 0 || in.PaidCard < 0 || in.Discount < 0 {
		return 0, badReq("مبالغ نمی‌توانند منفی باشند")
	}
	taxRate := a.settingFloat("tax_rate", 10)
	if in.TaxRate != nil {
		taxRate = *in.TaxRate
	}
	if taxRate < 0 || taxRate > 100 {
		return 0, badReq("نرخ مالیات نامعتبر است")
	}
	allowNeg := a.getSetting("allow_negative_stock") == "1"

	type calcItem struct {
		in        SaleItemInput
		product   Product
		productID int64
		lineGross float64
		lineTotal float64
		unitCost  float64
		serials   []string
	}
	items := make([]calcItem, 0, len(in.Items))
	var subtotal, lineDiscounts, goodsGross, servicesGross, cogs float64
	for _, it := range in.Items {
		if it.ProductID <= 0 {
			return 0, badReq("کالای انتخاب‌شده معتبر نیست")
		}
		if it.Qty <= 0 {
			return 0, badReq("تعداد باید بزرگ‌تر از صفر باشد")
		}
		if it.UnitPrice < 0 {
			return 0, badReq("قیمت واحد نمی‌تواند منفی باشد")
		}
		if it.Qty != float64(int64(it.Qty)) && it.Qty*10 != float64(int64(it.Qty*10)) {
			// allow fractional quantities (kg, meter)
		}
		p, err := scanProduct(tx.QueryRow(productSelect+` WHERE p.id=?`, it.ProductID))
		if err != nil {
			return 0, badReq("کالای انتخاب‌شده پیدا نشد")
		}
		if !p.Active && docType != "return" {
			return 0, badReq("کالای «" + p.Name + "» غیرفعال است")
		}
		lineGross := round2(it.Qty * it.UnitPrice)
		if it.Discount < 0 || it.Discount > lineGross+0.01 {
			return 0, badReq("تخفیف ردیف «" + p.Name + "» نامعتبر است")
		}
		lineDisc := round2(it.Discount)
		lineTotal := round2(lineGross - lineDisc)
		unitCost := p.Cost
		ci := calcItem{in: it, product: p, productID: p.ID, lineGross: lineGross, lineTotal: lineTotal, unitCost: unitCost}
		if p.Kind == "goods" {
			if docType == "invoice" && !allowNeg {
				// stock check (final check happens again when applying moves below)
				if stockAt(tx, p.ID, whID) < it.Qty {
					return 0, badReq("موجودی کالای «" + p.Name + "» کافی نیست")
				}
			}
			if p.TrackSerial && docType == "invoice" {
				if len(it.Serials) != int(it.Qty) {
					return 0, badReq("برای کالای «" + p.Name + "» باید " + strconvItoa(int64(it.Qty)) + " شماره سریال انتخاب شود")
				}
				for _, s := range it.Serials {
					s = strings.TrimSpace(s)
					if s == "" {
						return 0, badReq("شماره سریال خالی است")
					}
					var st string
					if err := tx.QueryRow(`SELECT status FROM serials WHERE product_id=? AND serial=?`, p.ID, s).Scan(&st); err != nil {
						return 0, badReq("سریال «" + s + "» برای کالای «" + p.Name + "» ثبت نشده است")
					}
					if st != "in_stock" {
						return 0, badReq("سریال «" + s + "» در انبار موجود نیست")
					}
					ci.serials = append(ci.serials, s)
				}
			}
			if docType == "invoice" {
				cogs += unitCost * it.Qty
				goodsGross += lineGross
			} else if docType == "return" {
				cogs += unitCost * it.Qty
				goodsGross += lineGross
			}
		} else {
			servicesGross += lineGross
		}
		lineDiscounts += lineDisc
		subtotal += lineTotal
		items = append(items, ci)
	}
	subtotal = round2(subtotal)
	lineDiscounts = round2(lineDiscounts)
	if in.Discount > subtotal+0.01 {
		return 0, badReq("تخفیف کل فاکتور بیشتر از جمع اقلام است")
	}
	invoiceDiscount := round2(in.Discount)
	taxable := round2(subtotal - invoiceDiscount)
	tax := 0.0
	if docType != "proforma" {
		tax = round2(taxable * taxRate / 100)
	}
	total := round2(taxable + tax)
	cogs = round2(cogs)

	// discount & price-change approval for cashiers
	totalDiscount := round2(lineDiscounts + invoiceDiscount)
	priceChanged := false
	for _, ci := range items {
		if ci.in.UnitPrice != ci.product.PriceRetail {
			priceChanged = true
			break
		}
	}
	if user.Role == "cashier" && docType != "proforma" {
		limitPct := a.settingFloat("discount_limit", 10)
		grossAll := goodsGross + servicesGross
		discPct := 0.0
		if grossAll > 0 {
			discPct = totalDiscount / grossAll * 100
		}
		if discPct > limitPct+0.0001 || priceChanged {
			if !a.verifyManager(tx, in.ManagerUser, in.ManagerPass) {
				if priceChanged && discPct > limitPct+0.0001 {
					return 0, errf(http.StatusForbidden, "MANAGER_APPROVAL", "تغییر قیمت و تخفیف بیش از سقف نیاز به تأیید مدیر دارد")
				}
				if priceChanged {
					return 0, errf(http.StatusForbidden, "MANAGER_APPROVAL", "تغییر قیمت کالا نیاز به تأیید مدیر دارد")
				}
				return 0, errf(http.StatusForbidden, "MANAGER_APPROVAL", "تخفیف بیش از سقف مجاز فروشنده نیاز به تأیید مدیر دارد")
			}
		}
	}

	paidCash, paidCard := round2(in.PaidCash), round2(in.PaidCard)
	paid := round2(paidCash + paidCard)
	var credit float64
	if docType == "proforma" {
		if paid > 0 {
			return 0, badReq("پیش‌فاکتور پرداخت ندارد")
		}
		paidCash, paidCard = 0, 0
		credit = 0
	} else {
		if paid > total+0.01 {
			return 0, badReq("مبلغ پرداختی بیشتر از مبلغ فاکتور است")
		}
		credit = round2(total - paid)
		if credit > 0 && in.CustomerID == 0 {
			return 0, badReq("برای فروش نسیه یا برگشت وجه نقدی‌نشده، مشتری را انتخاب کنید")
		}
	}
	if len(in.Installments) > 0 {
		if docType != "invoice" || credit <= 0 {
			return 0, badReq("اقساط فقط برای فاکتور فروش نسیه قابل تعریف است")
		}
		var sum float64
		for _, inst := range in.Installments {
			if inst.Amount <= 0 {
				return 0, badReq("مبلغ قسط باید بزرگ‌تر از صفر باشد")
			}
			if _, err := NormalizeJalali(inst.DueDate); err != nil {
				return 0, badReq("تاریخ سررسید قسط نامعتبر است")
			}
			sum += inst.Amount
		}
		if absFloat(round2(sum)-credit) > 0.01 {
			return 0, badReq("جمع اقساط باید برابر مبلغ نسیه فاکتور باشد")
		}
	}

	// ---- numbering ----
	var prefixKey string
	switch docType {
	case "proforma":
		prefixKey = "proforma_prefix"
		prefixKey = "proforma_prefix"
	case "return":
		prefixKey = "return_prefix"
	default:
		if series == "official" {
			prefixKey = "invoice_official_prefix"
		} else {
			prefixKey = "invoice_unofficial_prefix"
		}
	}
	counterKey := "sale:" + docType + ":" + series
	num, err := a.nextCounter(tx, counterKey)
	if err != nil {
		return 0, err
	}
	number := a.getSetting(prefixKey) + padNumber(num, 6)

	status := "confirmed"
	if docType == "proforma" {
		status = "proforma"
	}
	var shiftArg any
	if shiftID > 0 {
		shiftArg = shiftID
	}
	res, err := tx.Exec(`INSERT INTO sales(number,series,doc_type,date,customer_id,warehouse_id,subtotal,discount,tax_rate,tax,total,paid_cash,paid_card,credit,status,note,user_id,shift_id,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		number, series, docType, date, nullID(in.CustomerID), whID, subtotal, invoiceDiscount, taxRate, tax, total, paidCash, paidCard, credit, status, strings.TrimSpace(in.Note), user.ID, shiftArg, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	saleID, _ := res.LastInsertId()

	for _, ci := range items {
		desc := ci.product.Name
		if v := variantName(tx, ci.in.VariantID, ci.productID); v != "" {
			desc += " - " + v
		}
		if _, err := tx.Exec(`INSERT INTO sale_items(sale_id,product_id,variant_id,description,qty,unit_price,unit_cost,discount,total) VALUES(?,?,?,?,?,?,?,?,?)`,
			saleID, ci.productID, nullID(ci.in.VariantID), desc, ci.in.Qty, ci.in.UnitPrice, ci.unitCost, round2(ci.in.Discount), ci.lineTotal); err != nil {
			return 0, err
		}
	}
	if docType == "proforma" {
		return saleID, nil
	}

	// ---- stock & serials ----
	for _, ci := range items {
		if ci.product.Kind != "goods" {
			continue
		}
		if docType == "invoice" {
			if !allowNeg && stockAt(tx, ci.productID, whID) < ci.in.Qty {
				return 0, badReq("موجودی کالای «" + ci.product.Name + "» کافی نیست")
			}
			if err := a.addStockMove(tx, ci.productID, whID, -ci.in.Qty, ci.unitCost, date, "sale", saleID, "فاکتور "+number); err != nil {
				return 0, err
			}
			for _, s := range ci.serials {
				if _, err := tx.Exec(`UPDATE serials SET status='sold', sale_id=? WHERE product_id=? AND serial=?`, saleID, ci.productID, s); err != nil {
					return 0, err
				}
			}
		} else { // return
			if err := a.addStockMove(tx, ci.productID, whID, ci.in.Qty, ci.unitCost, date, "sale_return", saleID, "برگشت از فروش "+number); err != nil {
				return 0, err
			}
			for _, s := range ci.in.Serials {
				s = strings.TrimSpace(s)
				if s != "" {
					_, _ = tx.Exec(`UPDATE serials SET status='in_stock', sale_id=NULL WHERE product_id=? AND serial=?`, ci.productID, s)
				}
			}
		}
	}

	// ---- journal & ledger ----
	cashAcc, err := a.mapAccount(tx, "cash")
	if err != nil {
		return 0, err
	}
	bankAcc, err := a.mapAccount(tx, "bank")
	if err != nil {
		return 0, err
	}
	arAcc, err := a.mapAccount(tx, "ar")
	if err != nil {
		return 0, err
	}
	discAcc, err := a.mapAccount(tx, "sales_discount")
	if err != nil {
		return 0, err
	}
	goodsAcc, err := a.mapAccount(tx, "sales_goods")
	if err != nil {
		return 0, err
	}
	servAcc, err := a.mapAccount(tx, "sales_services")
	if err != nil {
		return 0, err
	}
	vatAcc, err := a.mapAccount(tx, "vat")
	if err != nil {
		return 0, err
	}
	invAcc, err := a.mapAccount(tx, "inventory")
	if err != nil {
		return 0, err
	}
	cogsAcc, err := a.mapAccount(tx, "cogs")
	if err != nil {
		return 0, err
	}
	var lines []JLine
	ledgerDesc := ""
	if docType == "invoice" {
		ledgerDesc = "فاکتور فروش " + number
		lines = append(lines,
			JLine{AccountID: cashAcc, Debit: paidCash, Description: "دریافت نقدی " + number},
			JLine{AccountID: bankAcc, Debit: paidCard, Description: "دریافت کارتی " + number},
			JLine{AccountID: arAcc, Debit: credit, Description: "نسیه " + number},
			JLine{AccountID: discAcc, Debit: totalDiscount, Description: "تخفیف " + number},
			JLine{AccountID: goodsAcc, Credit: round2(goodsGross), Description: "فروش کالا " + number},
			JLine{AccountID: servAcc, Credit: round2(servicesGross), Description: "فروش خدمات " + number},
			JLine{AccountID: vatAcc, Credit: tax, Description: "مالیات " + number},
		)
		if credit > 0 && in.CustomerID > 0 {
			if err := a.addPartyLedger(tx, "customer", in.CustomerID, date, "sale", saleID, credit, 0, ledgerDesc); err != nil {
				return 0, err
			}
		}
	} else { // return
		ledgerDesc = "برگشت از فروش " + number
		lines = append(lines,
			JLine{AccountID: goodsAcc, Debit: round2(goodsGross), Description: "برگشت کالا " + number},
			JLine{AccountID: servAcc, Debit: round2(servicesGross), Description: "برگشت خدمات " + number},
			JLine{AccountID: vatAcc, Debit: tax, Description: "برگشت مالیات " + number},
			JLine{AccountID: cashAcc, Credit: paidCash, Description: "برگشت وجه نقدی " + number},
			JLine{AccountID: bankAcc, Credit: paidCard, Description: "برگشت وجه کارتی " + number},
			JLine{AccountID: arAcc, Credit: credit, Description: "بستانکار مشتری " + number},
			JLine{AccountID: discAcc, Credit: totalDiscount, Description: "برگشت تخفیف " + number},
		)
		if credit > 0 && in.CustomerID > 0 {
			if err := a.addPartyLedger(tx, "customer", in.CustomerID, date, "sale_return", saleID, 0, credit, ledgerDesc); err != nil {
				return 0, err
			}
		}
	}
	if _, err := a.postJournal(tx, date, ledgerDesc, "sale", saleID, "sale", user.ID, lines); err != nil {
		return 0, err
	}
	if cogs > 0 {
		var cl []JLine
		if docType == "invoice" {
			cl = []JLine{{AccountID: cogsAcc, Debit: cogs, Description: "بهای تمام‌شده " + number}, {AccountID: invAcc, Credit: cogs, Description: "کاهش موجودی " + number}}
		} else {
			cl = []JLine{{AccountID: invAcc, Debit: cogs, Description: "افزایش موجودی " + number}, {AccountID: cogsAcc, Credit: cogs, Description: "برگشت بهای تمام‌شده " + number}}
		}
		if _, err := a.postJournal(tx, date, "بهای تمام‌شده "+number, "sale", saleID, "sale", user.ID, cl); err != nil {
			return 0, err
		}
	}

	for _, inst := range in.Installments {
		dd, _ := NormalizeJalali(inst.DueDate)
		if _, err := tx.Exec(`INSERT INTO installments(customer_id, sale_id, due_date, amount, paid_amount, status, created_at) VALUES(?,?,?,?,0,'pending',?)`,
			in.CustomerID, saleID, dd, round2(inst.Amount), time.Now().Unix()); err != nil {
			return 0, err
		}
	}
	return saleID, nil
}

func variantName(q queryer, variantID, productID int64) string {
	if variantID <= 0 {
		return ""
	}
	var name string
	_ = q.QueryRow(`SELECT name FROM variants WHERE id=? AND product_id=?`, variantID, productID).Scan(&name)
	return name
}

func (a *App) handleCreateSale(w http.ResponseWriter, r *http.Request) {
	var in SaleInput
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	user := userFromCtx(r)
	var shiftID int64
	if a.getSetting("require_shift") == "1" {
		var id int64
		err := a.db.QueryRow(`SELECT id FROM shifts WHERE user_id=? AND status='open' ORDER BY id DESC LIMIT 1`, user.ID).Scan(&id)
		if err != nil {
			if in.DocType == "" || in.DocType == "invoice" {
				writeAppErr(w, errf(http.StatusBadRequest, "NO_SHIFT", "برای ثبت فروش ابتدا صندوق (شیفت) را باز کنید"))
				return
			}
		} else {
			shiftID = id
		}
	} else {
		_ = a.db.QueryRow(`SELECT id FROM shifts WHERE user_id=? AND status='open' ORDER BY id DESC LIMIT 1`, user.ID).Scan(&shiftID)
	}
	var saleID int64
	err := a.withTx(func(tx *sql.Tx) error {
		id, err := a.createSale(tx, in, user, shiftID)
		saleID = id
		return err
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(user.ID, "create_sale", "sale", saleID, in.DocType)
	a.writeSaleDetail(w, saleID, http.StatusCreated)
}

func (a *App) writeSaleDetail(w http.ResponseWriter, id int64, status int) {
	detail, err := a.saleDetail(a.db, id)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, status, detail)
}

type SaleDetail struct {
	ID          int64      `json:"id"`
	Number      string     `json:"number"`
	Series      string     `json:"series"`
	DocType     string     `json:"doc_type"`
	Date        string     `json:"date"`
	CustomerID  int64      `json:"customer_id"`
	Customer    string     `json:"customer_name"`
	WarehouseID int64      `json:"warehouse_id"`
	Warehouse   string     `json:"warehouse_name"`
	Subtotal    float64    `json:"subtotal"`
	Discount    float64    `json:"discount"`
	TaxRate     float64    `json:"tax_rate"`
	Tax         float64    `json:"tax"`
	Total       float64    `json:"total"`
	PaidCash    float64    `json:"paid_cash"`
	PaidCard    float64    `json:"paid_card"`
	Credit      float64    `json:"credit"`
	Status      string     `json:"status"`
	Note        string     `json:"note"`
	UserName    string     `json:"user_name"`
	CreatedAt   int64      `json:"created_at"`
	Items       []SaleItem `json:"items"`
	Installments []Installment `json:"installments,omitempty"`
}

type SaleItem struct {
	ID          int64   `json:"id"`
	ProductID   int64   `json:"product_id"`
	VariantID   int64   `json:"variant_id"`
	Description string  `json:"description"`
	Qty         float64 `json:"qty"`
	UnitPrice   float64 `json:"unit_price"`
	UnitCost    float64 `json:"unit_cost"`
	Discount    float64 `json:"discount"`
	Total       float64 `json:"total"`
}

type Installment struct {
	ID         int64   `json:"id"`
	CustomerID int64   `json:"customer_id"`
	SaleID     int64   `json:"sale_id"`
	Number     string  `json:"sale_number"`
	Customer   string  `json:"customer_name"`
	DueDate    string  `json:"due_date"`
	Amount     float64 `json:"amount"`
	PaidAmount float64 `json:"paid_amount"`
	Status     string  `json:"status"`
	Note       string  `json:"note"`
}

const saleSelect = `SELECT s.id, s.number, s.series, s.doc_type, s.date, COALESCE(s.customer_id,0), COALESCE(c.name,''),
	COALESCE(s.warehouse_id,0), COALESCE(w.name,''), s.subtotal, s.discount, s.tax_rate, s.tax, s.total, s.paid_cash, s.paid_card, s.credit,
	s.status, COALESCE(s.note,''), COALESCE(u.full_name,''), s.created_at
	FROM sales s LEFT JOIN customers c ON c.id=s.customer_id LEFT JOIN warehouses w ON w.id=s.warehouse_id LEFT JOIN users u ON u.id=s.user_id`

func scanSale(sc interface{ Scan(...any) error }) (SaleDetail, error) {
	var s SaleDetail
	err := sc.Scan(&s.ID, &s.Number, &s.Series, &s.DocType, &s.Date, &s.CustomerID, &s.Customer,
		&s.WarehouseID, &s.Warehouse, &s.Subtotal, &s.Discount, &s.TaxRate, &s.Tax, &s.Total, &s.PaidCash, &s.PaidCard, &s.Credit,
		&s.Status, &s.Note, &s.UserName, &s.CreatedAt)
	return s, err
}

func (a *App) saleDetail(q *sql.DB, id int64) (SaleDetail, error) {
	s, err := scanSale(q.QueryRow(saleSelect+` WHERE s.id=?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return s, notFound("فاکتور پیدا نشد")
		}
		return s, err
	}
	a.fillSaleDetails(q, &s)
	return s, nil
}

func (a *App) fillSaleDetails(q *sql.DB, s *SaleDetail) {
	irows, err := q.Query(`SELECT id, COALESCE(product_id,0), COALESCE(variant_id,0), description, qty, unit_price, unit_cost, discount, total FROM sale_items WHERE sale_id=? ORDER BY id`, s.ID)
	if err == nil {
		defer irows.Close()
		for irows.Next() {
			var it SaleItem
			if irows.Scan(&it.ID, &it.ProductID, &it.VariantID, &it.Description, &it.Qty, &it.UnitPrice, &it.UnitCost, &it.Discount, &it.Total) == nil {
				s.Items = append(s.Items, it)
			}
		}
	}
	if s.DocType == "invoice" && s.Credit > 0 {
		xrows, err := q.Query(`SELECT id, customer_id, COALESCE(sale_id,0), due_date, amount, paid_amount, status, COALESCE(note,'') FROM installments WHERE sale_id=? ORDER BY due_date, id`, s.ID)
		if err == nil {
			defer xrows.Close()
			for xrows.Next() {
				var x Installment
				if xrows.Scan(&x.ID, &x.CustomerID, &x.SaleID, &x.DueDate, &x.Amount, &x.PaidAmount, &x.Status, &x.Note) == nil {
					s.Installments = append(s.Installments, x)
				}
			}
		}
	}
}

func (a *App) handleListSales(w http.ResponseWriter, r *http.Request) {
	from, to := qStr(r, "from"), qStr(r, "to")
	docType, status, q := qStr(r, "doc_type"), qStr(r, "status"), qStr(r, "q")
	customer := qInt(r, "customer_id", 0)
	limit := qInt(r, "limit", 300)
	where := []string{"1=1"}
	args := []any{}
	if from != "" {
		where = append(where, "s.date >= ?")
		args = append(args, from)
	}
	if to != "" {
		where = append(where, "s.date <= ?")
		args = append(args, to)
	}
	if docType != "" {
		where = append(where, "s.doc_type = ?")
		args = append(args, docType)
	}
	if status != "" {
		where = append(where, "s.status = ?")
		args = append(args, status)
	}
	if q != "" {
		where = append(where, "(s.number LIKE ? OR COALESCE(c.name,'') LIKE ? OR COALESCE(s.note,'') LIKE ?)")
		args = append(args, "%"+q+"%", "%"+q+"%", "%"+q+"%")
	}
	if customer > 0 {
		where = append(where, "s.customer_id = ?")
		args = append(args, customer)
	}
	rows, err := a.db.Query(saleSelect+` WHERE `+strings.Join(where, " AND ")+` ORDER BY s.date DESC, s.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	out := []SaleDetail{}
	for rows.Next() {
		s, err := scanSale(rows)
		if err != nil {
			writeAppErr(w, err)
			return
		}
		out = append(out, s)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleGetSale(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.writeSaleDetail(w, id, http.StatusOK)
}

func (a *App) handleVoidSale(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	_ = readJSON(r, &in)
	user := userFromCtx(r)
	reason := strings.TrimSpace(in.Reason)
	err = a.withTx(func(tx *sql.Tx) error {
		var number, docType, date, status string
		var customerID, warehouseID sql.NullInt64
		var credit float64
		err := tx.QueryRow(`SELECT number, doc_type, date, status, customer_id, warehouse_id, credit FROM sales WHERE id=?`, id).
			Scan(&number, &docType, &date, &status, &customerID, &warehouseID, &credit)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return notFound("فاکتور پیدا نشد")
			}
			return err
		}
		if status == "voided" {
			return badReq("این سند قبلاً ابطال شده است")
		}
		if status == "proforma" {
			_, err := tx.Exec(`UPDATE sales SET status='voided', voided_by=?, voided_at=?, void_reason=? WHERE id=?`, user.ID, time.Now().Unix(), reason, id)
			return err
		}
		// prevent voiding if installments have payments
		var paidCount int
		_ = tx.QueryRow(`SELECT COUNT(*) FROM installments WHERE sale_id=? AND paid_amount>0`, id).Scan(&paidCount)
		if paidCount > 0 {
			return badReq("برای این فاکتور قسط پرداخت شده است؛ ابتدا اقساط را اصلاح کنید")
		}
		var whID int64
		if warehouseID.Valid {
			whID = warehouseID.Int64
		}
		rows, err := tx.Query(`SELECT COALESCE(product_id,0), description, qty, unit_cost FROM sale_items WHERE sale_id=? ORDER BY id`, id)
		if err != nil {
			return err
		}
		type it struct {
			pid, desc string
			productID int64
			qty, cost float64
		}
		var items []it
		for rows.Next() {
			var x it
			if err := rows.Scan(&x.productID, &x.desc, &x.qty, &x.cost); err != nil {
				rows.Close()
				return err
			}
			items = append(items, x)
		}
		rows.Close()
		today := TodayJalali()
		if docType == "invoice" {
			for _, x := range items {
				var kind string
				_ = tx.QueryRow(`SELECT kind FROM products WHERE id=?`, x.productID).Scan(&kind)
				if kind == "goods" {
					if err := a.addStockMove(tx, x.productID, whID, x.qty, x.cost, today, "sale_void", id, "ابطال فاکتور "+number); err != nil {
						return err
					}
				}
			}
			if _, err := tx.Exec(`UPDATE serials SET status='in_stock', sale_id=NULL WHERE sale_id=?`, id); err != nil {
				return err
			}
			if err := a.postReverse(tx, "sale", id, today, "ابطال فاکتور فروش "+number, "sale_void", user.ID); err != nil {
				return err
			}
			if credit > 0 && customerID.Valid {
				if err := a.addPartyLedger(tx, "customer", customerID.Int64, today, "sale_void", id, 0, credit, "ابطال فاکتور "+number); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(`DELETE FROM installments WHERE sale_id=?`, id); err != nil {
				return err
			}
		} else { // return
			allowNeg := a.getSetting("allow_negative_stock") == "1"
			for _, x := range items {
				var kind string
				_ = tx.QueryRow(`SELECT kind FROM products WHERE id=?`, x.productID).Scan(&kind)
				if kind == "goods" {
					if !allowNeg && stockAt(tx, x.productID, whID) < x.qty {
						return badReq("ابطال برگشت ممکن نیست چون موجودی کالای «" + x.desc + "» کافی نیست")
					}
					if err := a.addStockMove(tx, x.productID, whID, -x.qty, x.cost, today, "sale_return_void", id, "ابطال برگشت از فروش "+number); err != nil {
						return err
					}
				}
			}
			if err := a.postReverse(tx, "sale", id, today, "ابطال برگشت از فروش "+number, "sale_void", user.ID); err != nil {
				return err
			}
			if credit > 0 && customerID.Valid {
				if err := a.addPartyLedger(tx, "customer", customerID.Int64, today, "sale_return_void", id, credit, 0, "ابطال برگشت از فروش "+number); err != nil {
					return err
				}
			}
		}
		_, err = tx.Exec(`UPDATE sales SET status='voided', voided_by=?, voided_at=?, void_reason=? WHERE id=?`, user.ID, time.Now().Unix(), reason, id)
		return err
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(user.ID, "void_sale", "sale", id, reason)
	a.writeSaleDetail(w, id, http.StatusOK)
}

// addPartyLedger inserts a party ledger row. For customers debit increases their debt; for suppliers credit increases our payable.
func (a *App) addPartyLedger(tx *sql.Tx, partyType string, partyID int64, date, refType string, refID int64, debit, credit float64, desc string) error {
	_, err := tx.Exec(`INSERT INTO party_ledger(party_type,party_id,date,ref_type,ref_id,debit,credit,description,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		partyType, partyID, date, refType, nullID(refID), round2(debit), round2(credit), desc, time.Now().Unix())
	return err
}
