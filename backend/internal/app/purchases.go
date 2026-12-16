package app

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

type PurchaseItemInput struct {
	ProductID int64    `json:"product_id"`
	Qty       float64  `json:"qty"`
	UnitPrice float64  `json:"unit_price"`
	Serials   []string `json:"serials"`
}

type PurchaseInput struct {
	DocType     string               `json:"doc_type"`
	Date        string               `json:"date"`
	SupplierID  int64                `json:"supplier_id"`
	WarehouseID int64                `json:"warehouse_id"`
	Items       []PurchaseItemInput  `json:"items"`
	Discount    float64              `json:"discount"`
	TaxRate     *float64             `json:"tax_rate"`
	PaidCash    float64              `json:"paid_cash"`
	PaidCard    float64              `json:"paid_card"`
	Note        string               `json:"note"`
}

func (a *App) createPurchase(tx *sql.Tx, in PurchaseInput, user *User) (int64, error) {
	docType := in.DocType
	if docType == "" {
		docType = "purchase"
	}
	if docType != "purchase" && docType != "return" {
		return 0, badReq("نوع سند خرید نامعتبر است")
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
		return 0, badReq("حداقل یک قلم کالا اضافه کنید")
	}
	whID := in.WarehouseID
	if whID == 0 {
		whID = a.defaultWarehouse(tx)
	}
	if whID == 0 || !a.warehouseExists(tx, whID) {
		return 0, badReq("انبار انتخاب‌شده معتبر نیست")
	}
	if in.SupplierID > 0 {
		var n int
		_ = tx.QueryRow(`SELECT COUNT(*) FROM suppliers WHERE id=?`, in.SupplierID).Scan(&n)
		if n == 0 {
			return 0, badReq("تأمین‌کننده انتخاب‌شده پیدا نشد")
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

	type pItem struct {
		product    Product
		qty        float64
		price      float64
		lineGross  float64
		lineNet    float64
		netUnit    float64
		serials    []string
	}
	items := make([]pItem, 0, len(in.Items))
	var subtotal float64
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
		p, err := scanProduct(tx.QueryRow(productSelect+` WHERE p.id=?`, it.ProductID))
		if err != nil {
			return 0, badReq("کالای انتخاب‌شده پیدا نشد")
		}
		if p.Kind != "goods" {
			return 0, badReq("فقط کالای فیزیکی قابل خرید است: " + p.Name)
		}
		lineGross := round2(it.Qty * it.UnitPrice)
		items = append(items, pItem{product: p, qty: it.Qty, price: it.UnitPrice, lineGross: lineGross, serials: it.Serials})
		subtotal += lineGross
	}
	subtotal = round2(subtotal)
	if in.Discount > subtotal+0.01 {
		return 0, badReq("تخفیف کل سند بیشتر از جمع اقلام است")
	}
	invoiceDiscount := round2(in.Discount)
	net := round2(subtotal - invoiceDiscount)
	factor := 1.0
	if subtotal > 0 {
		factor = net / subtotal
	}
	// allocate net values
	var allocated float64
	for i := range items {
		if i == len(items)-1 {
			items[i].lineNet = round2(net - allocated)
		} else {
			items[i].lineNet = round2(items[i].lineGross * factor)
			allocated += items[i].lineNet
		}
		if items[i].qty > 0 {
			items[i].netUnit = items[i].lineNet / items[i].qty
		}
	}
	tax := round2(net * taxRate / 100)
	total := round2(net + tax)
	paidCash, paidCard := round2(in.PaidCash), round2(in.PaidCard)
	paid := round2(paidCash + paidCard)
	if paid > total+0.01 {
		return 0, badReq("مبلغ پرداختی بیشتر از مبلغ سند است")
	}
	credit := round2(total - paid)
	if credit > 0 && in.SupplierID == 0 {
		return 0, badReq("برای خرید نسیه، تأمین‌کننده را انتخاب کنید")
	}

	prefixKey := "purchase_prefix"
	if docType == "return" {
		prefixKey = "purchase_return_prefix"
	}
	num, err := a.nextCounter(tx, "purchase:"+docType)
	if err != nil {
		return 0, err
	}
	number := a.getSetting(prefixKey) + padNumber(num, 6)

	res, err := tx.Exec(`INSERT INTO purchases(number,doc_type,date,supplier_id,warehouse_id,subtotal,discount,tax_rate,tax,total,paid_cash,paid_card,credit,status,note,user_id,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,'confirmed',?,?,?)`,
		number, docType, date, nullID(in.SupplierID), whID, subtotal, invoiceDiscount, taxRate, tax, total, paidCash, paidCard, credit, strings.TrimSpace(in.Note), user.ID, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	purchaseID, _ := res.LastInsertId()
	for _, it := range items {
		if _, err := tx.Exec(`INSERT INTO purchase_items(purchase_id,product_id,description,qty,unit_price,total) VALUES(?,?,?,?,?,?)`,
			purchaseID, it.product.ID, it.product.Name, it.qty, it.price, it.lineNet); err != nil {
			return 0, err
		}
	}

	// ---- stock & avg cost ----
	for _, it := range items {
		if docType == "purchase" {
			curQty := stockAt(tx, it.product.ID, 0)
			var newCost float64
			newQty := curQty + it.qty
			if newQty > 0 {
				newCost = (absFloat(curQty)*it.product.Cost + it.qty*it.netUnit) / newQty
			} else {
				newCost = it.netUnit
			}
			if _, err := tx.Exec(`UPDATE products SET cost=? WHERE id=?`, newCost, it.product.ID); err != nil {
				return 0, err
			}
			if err := a.addStockMove(tx, it.product.ID, whID, it.qty, it.netUnit, date, "purchase", purchaseID, "فاکتور خرید "+number); err != nil {
				return 0, err
			}
			for _, s := range it.serials {
				s = strings.TrimSpace(s)
				if s == "" {
					continue
				}
				_, _ = tx.Exec(`INSERT OR IGNORE INTO serials(product_id, serial, status) VALUES(?,?,'in_stock')`, it.product.ID, s)
			}
		} else {
			if !allowNeg && stockAt(tx, it.product.ID, whID) < it.qty {
				return 0, badReq("موجودی کالای «" + it.product.Name + "» برای برگشت به تأمین‌کننده کافی نیست")
			}
			if err := a.addStockMove(tx, it.product.ID, whID, -it.qty, it.product.Cost, date, "purchase_return", purchaseID, "برگشت به تأمین‌کننده "+number); err != nil {
				return 0, err
			}
			for _, s := range it.serials {
				s = strings.TrimSpace(s)
				if s != "" {
					_, _ = tx.Exec(`UPDATE serials SET status='returned' WHERE product_id=? AND serial=? AND status='in_stock'`, it.product.ID, s)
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
	apAcc, err := a.mapAccount(tx, "ap")
	if err != nil {
		return 0, err
	}
	invAcc, err := a.mapAccount(tx, "inventory")
	if err != nil {
		return 0, err
	}
	vatAcc, err := a.mapAccount(tx, "vat")
	if err != nil {
		return 0, err
	}
	var lines []JLine
	var ledgerDesc string
	if docType == "purchase" {
		ledgerDesc = "فاکتور خرید " + number
		lines = []JLine{
			{AccountID: invAcc, Debit: net, Description: "خرید کالا " + number},
			{AccountID: vatAcc, Debit: tax, Description: "مالیات خرید " + number},
			{AccountID: cashAcc, Credit: paidCash, Description: "پرداخت نقدی " + number},
			{AccountID: bankAcc, Credit: paidCard, Description: "پرداخت کارتی " + number},
			{AccountID: apAcc, Credit: credit, Description: "نسیه تأمین‌کننده " + number},
		}
		if credit > 0 && in.SupplierID > 0 {
			if err := a.addPartyLedger(tx, "supplier", in.SupplierID, date, "purchase", purchaseID, 0, credit, ledgerDesc); err != nil {
				return 0, err
			}
		}
	} else {
		ledgerDesc = "برگشت به تأمین‌کننده " + number
		lines = []JLine{
			{AccountID: cashAcc, Debit: paidCash, Description: "دریافت نقدی " + number},
			{AccountID: bankAcc, Debit: paidCard, Description: "دریافت کارتی " + number},
			{AccountID: apAcc, Debit: credit, Description: "کاهش بدهی تأمین‌کننده " + number},
			{AccountID: invAcc, Credit: net, Description: "برگشت کالا " + number},
			{AccountID: vatAcc, Credit: tax, Description: "برگشت مالیات خرید " + number},
		}
		if credit > 0 && in.SupplierID > 0 {
			if err := a.addPartyLedger(tx, "supplier", in.SupplierID, date, "purchase_return", purchaseID, credit, 0, ledgerDesc); err != nil {
				return 0, err
			}
		}
	}
	if _, err := a.postJournal(tx, date, ledgerDesc, "purchase", purchaseID, "purchase", user.ID, lines); err != nil {
		return 0, err
	}
	return purchaseID, nil
}

type PurchaseDetail struct {
	ID         int64              `json:"id"`
	Number     string             `json:"number"`
	DocType    string             `json:"doc_type"`
	Date       string             `json:"date"`
	SupplierID int64              `json:"supplier_id"`
	Supplier   string             `json:"supplier_name"`
	WarehouseID int64             `json:"warehouse_id"`
	Warehouse  string             `json:"warehouse_name"`
	Subtotal   float64            `json:"subtotal"`
	Discount   float64            `json:"discount"`
	TaxRate    float64            `json:"tax_rate"`
	Tax        float64            `json:"tax"`
	Total      float64            `json:"total"`
	PaidCash   float64            `json:"paid_cash"`
	PaidCard   float64            `json:"paid_card"`
	Credit     float64            `json:"credit"`
	Status     string             `json:"status"`
	Note       string             `json:"note"`
	UserName   string             `json:"user_name"`
	CreatedAt  int64              `json:"created_at"`
	Items      []PurchaseItem     `json:"items"`
}

type PurchaseItem struct {
	ID          int64   `json:"id"`
	ProductID   int64   `json:"product_id"`
	Description string  `json:"description"`
	Qty         float64 `json:"qty"`
	UnitPrice   float64 `json:"unit_price"`
	Total       float64 `json:"total"`
}

const purchaseSelect = `SELECT p.id, p.number, p.doc_type, p.date, COALESCE(p.supplier_id,0), COALESCE(s.name,''),
	COALESCE(p.warehouse_id,0), COALESCE(w.name,''), p.subtotal, p.discount, p.tax_rate, p.tax, p.total, p.paid_cash, p.paid_card, p.credit,
	p.status, COALESCE(p.note,''), COALESCE(u.full_name,''), p.created_at
	FROM purchases p LEFT JOIN suppliers s ON s.id=p.supplier_id LEFT JOIN warehouses w ON w.id=p.warehouse_id LEFT JOIN users u ON u.id=p.user_id`

func scanPurchase(sc interface{ Scan(...any) error }) (PurchaseDetail, error) {
	var p PurchaseDetail
	err := sc.Scan(&p.ID, &p.Number, &p.DocType, &p.Date, &p.SupplierID, &p.Supplier,
		&p.WarehouseID, &p.Warehouse, &p.Subtotal, &p.Discount, &p.TaxRate, &p.Tax, &p.Total, &p.PaidCash, &p.PaidCard, &p.Credit,
		&p.Status, &p.Note, &p.UserName, &p.CreatedAt)
	return p, err
}

func (a *App) purchaseDetail(id int64) (PurchaseDetail, error) {
	p, err := scanPurchase(a.db.QueryRow(purchaseSelect+` WHERE p.id=?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return p, notFound("فاکتور خرید پیدا نشد")
		}
		return p, err
	}
	rows, err := a.db.Query(`SELECT id, COALESCE(product_id,0), description, qty, unit_price, total FROM purchase_items WHERE purchase_id=? ORDER BY id`, id)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var it PurchaseItem
			if rows.Scan(&it.ID, &it.ProductID, &it.Description, &it.Qty, &it.UnitPrice, &it.Total) == nil {
				p.Items = append(p.Items, it)
			}
		}
	}
	return p, nil
}

func (a *App) handleCreatePurchase(w http.ResponseWriter, r *http.Request) {
	var in PurchaseInput
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	user := userFromCtx(r)
	var id int64
	err := a.withTx(func(tx *sql.Tx) error {
		pid, err := a.createPurchase(tx, in, user)
		id = pid
		return err
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(user.ID, "create_purchase", "purchase", id, in.DocType)
	p, err := a.purchaseDetail(id)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (a *App) handleListPurchases(w http.ResponseWriter, r *http.Request) {
	from, to := qStr(r, "from"), qStr(r, "to")
	docType, status, q := qStr(r, "doc_type"), qStr(r, "status"), qStr(r, "q")
	supplier := qInt(r, "supplier_id", 0)
	limit := qInt(r, "limit", 300)
	where := []string{"1=1"}
	args := []any{}
	if from != "" {
		where = append(where, "p.date >= ?")
		args = append(args, from)
	}
	if to != "" {
		where = append(where, "p.date <= ?")
		args = append(args, to)
	}
	if docType != "" {
		where = append(where, "p.doc_type = ?")
		args = append(args, docType)
	}
	if status != "" {
		where = append(where, "p.status = ?")
		args = append(args, status)
	}
	if q != "" {
		where = append(where, "(p.number LIKE ? OR COALESCE(s.name,'') LIKE ? OR COALESCE(p.note,'') LIKE ?)")
		args = append(args, "%"+q+"%", "%"+q+"%", "%"+q+"%")
	}
	if supplier > 0 {
		where = append(where, "p.supplier_id = ?")
		args = append(args, supplier)
	}
	rows, err := a.db.Query(purchaseSelect+` WHERE `+strings.Join(where, " AND ")+` ORDER BY p.date DESC, p.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	out := []PurchaseDetail{}
	for rows.Next() {
		p, err := scanPurchase(rows)
		if err != nil {
			writeAppErr(w, err)
			return
		}
		out = append(out, p)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleGetPurchase(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	p, err := a.purchaseDetail(id)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (a *App) handleVoidPurchase(w http.ResponseWriter, r *http.Request) {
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
		var supplierID, warehouseID sql.NullInt64
		var credit float64
		err := tx.QueryRow(`SELECT number, doc_type, date, status, supplier_id, warehouse_id, credit FROM purchases WHERE id=?`, id).
			Scan(&number, &docType, &date, &status, &supplierID, &warehouseID, &credit)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return notFound("فاکتور خرید پیدا نشد")
			}
			return err
		}
		if status == "voided" {
			return badReq("این سند قبلاً ابطال شده است")
		}
		var whID int64
		if warehouseID.Valid {
			whID = warehouseID.Int64
		}
		rows, err := tx.Query(`SELECT COALESCE(product_id,0), description, qty, unit_price FROM purchase_items WHERE purchase_id=? ORDER BY id`, id)
		if err != nil {
			return err
		}
		type it struct {
			productID int64
			desc      string
			qty       float64
			price     float64
		}
		var items []it
		for rows.Next() {
			var x it
			if err := rows.Scan(&x.productID, &x.desc, &x.qty, &x.price); err != nil {
				rows.Close()
				return err
			}
			items = append(items, x)
		}
		rows.Close()
		today := TodayJalali()
		allowNeg := a.getSetting("allow_negative_stock") == "1"
		if docType == "purchase" {
			for _, x := range items {
				if !allowNeg && stockAt(tx, x.productID, whID) < x.qty {
					return badReq("ابطال خرید ممکن نیست چون موجودی کالای «" + x.desc + "» کافی نیست (قسمتی از آن فروخته شده است)")
				}
				var cost float64
				_ = tx.QueryRow(`SELECT cost FROM products WHERE id=?`, x.productID).Scan(&cost)
				if err := a.addStockMove(tx, x.productID, whID, -x.qty, cost, today, "purchase_void", id, "ابطال فاکتور خرید "+number); err != nil {
					return err
				}
			}
			if err := a.postReverse(tx, "purchase", id, today, "ابطال فاکتور خرید "+number, "purchase_void", user.ID); err != nil {
				return err
			}
			if credit > 0 && supplierID.Valid {
				if err := a.addPartyLedger(tx, "supplier", supplierID.Int64, today, "purchase_void", id, credit, 0, "ابطال فاکتور خرید "+number); err != nil {
					return err
				}
			}
		} else {
			for _, x := range items {
				var cost float64
				_ = tx.QueryRow(`SELECT cost FROM products WHERE id=?`, x.productID).Scan(&cost)
				if err := a.addStockMove(tx, x.productID, whID, x.qty, cost, today, "purchase_return_void", id, "ابطال برگشت به تأمین‌کننده "+number); err != nil {
					return err
				}
			}
			if err := a.postReverse(tx, "purchase", id, today, "ابطال برگشت به تأمین‌کننده "+number, "purchase_void", user.ID); err != nil {
				return err
			}
			if credit > 0 && supplierID.Valid {
				if err := a.addPartyLedger(tx, "supplier", supplierID.Int64, today, "purchase_return_void", id, 0, credit, "ابطال برگشت به تأمین‌کننده "+number); err != nil {
					return err
				}
			}
		}
		_, err = tx.Exec(`UPDATE purchases SET status='voided', voided_by=?, voided_at=?, void_reason=? WHERE id=?`, user.ID, time.Now().Unix(), reason, id)
		return err
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(user.ID, "void_purchase", "purchase", id, reason)
	p, err := a.purchaseDetail(id)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}
