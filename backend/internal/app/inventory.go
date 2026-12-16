package app

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

// addStockMove inserts one stock movement (qty positive = in, negative = out).
func (a *App) addStockMove(tx *sql.Tx, productID, warehouseID int64, qty, cost float64, date, refType string, refID int64, note string) error {
	_, err := tx.Exec(`INSERT INTO stock_moves(product_id, warehouse_id, qty, cost, date, ref_type, ref_id, note, created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		productID, warehouseID, qty, cost, date, nullStr(refType), nullID(refID), note, time.Now().Unix())
	return err
}

// stockAt returns stock quantity of a product in a warehouse (warehouseID 0 = all warehouses).
func stockAt(q queryer, productID, warehouseID int64) float64 {
	var s float64
	if warehouseID > 0 {
		_ = q.QueryRow(`SELECT COALESCE(SUM(qty),0) FROM stock_moves WHERE product_id=? AND warehouse_id=?`, productID, warehouseID).Scan(&s)
	} else {
		_ = q.QueryRow(`SELECT COALESCE(SUM(qty),0) FROM stock_moves WHERE product_id=?`, productID).Scan(&s)
	}
	return round2(s)
}

func (a *App) handleListWarehouses(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(`SELECT id, name, is_default FROM warehouses ORDER BY id`)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type wh struct {
		ID        int64  `json:"id"`
		Name      string `json:"name"`
		IsDefault bool   `json:"is_default"`
	}
	out := []wh{}
	for rows.Next() {
		var x wh
		var d int
		if err := rows.Scan(&x.ID, &x.Name, &d); err != nil {
			writeAppErr(w, err)
			return
		}
		x.IsDefault = d == 1
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleCreateWarehouse(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		writeAppErr(w, badReq("نام انبار الزامی است"))
		return
	}
	res, err := a.db.Exec(`INSERT INTO warehouses(name, is_default) VALUES(?,0)`, in.Name)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (a *App) handleUpdateWarehouse(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		writeAppErr(w, badReq("نام انبار الزامی است"))
		return
	}
	_, err = a.db.Exec(`UPDATE warehouses SET name=? WHERE id=?`, in.Name, id)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleDeleteWarehouse(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var isDefault int
	if err := a.db.QueryRow(`SELECT is_default FROM warehouses WHERE id=?`, id).Scan(&isDefault); err != nil {
		writeAppErr(w, notFound("انبار پیدا نشد"))
		return
	}
	if isDefault == 1 {
		writeAppErr(w, badReq("انبار پیش‌فرض قابل حذف نیست"))
		return
	}
	var moves, transfers int
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM stock_moves WHERE warehouse_id=?`, id).Scan(&moves)
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM transfers WHERE from_warehouse_id=? OR to_warehouse_id=?`, id, id).Scan(&transfers)
	if moves > 0 || transfers > 0 {
		writeAppErr(w, badReq("این انبار گردش دارد و حذف نمی‌شود"))
		return
	}
	_, _ = a.db.Exec(`DELETE FROM warehouses WHERE id=?`, id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleInventoryList(w http.ResponseWriter, r *http.Request) {
	whID := qInt(r, "warehouse_id", 0)
	q := qStr(r, "q")
	where := []string{"p.active=1", "p.kind='goods'"}
	args := []any{whID, whID}
	if q != "" {
		where = append(where, "(p.name LIKE ? OR COALESCE(p.barcode,'') LIKE ?)")
		args = append(args, "%"+q+"%", "%"+q+"%")
	}
	rows, err := a.db.Query(`SELECT p.id, p.name, COALESCE(p.barcode,''), COALESCE(c.name,''), p.unit, p.cost, p.min_stock, p.price_retail,
		COALESCE(SUM(CASE WHEN (?=0 OR m.warehouse_id=?) THEN m.qty ELSE 0 END),0) AS stock
		FROM products p LEFT JOIN categories c ON c.id=p.category_id LEFT JOIN stock_moves m ON m.product_id=p.id
		WHERE `+strings.Join(where, " AND ")+` GROUP BY p.id ORDER BY p.name`, args...)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		ProductID int64   `json:"product_id"`
		Name      string  `json:"name"`
		Barcode   string  `json:"barcode"`
		Category  string  `json:"category_name"`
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
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.ProductID, &x.Name, &x.Barcode, &x.Category, &x.Unit, &x.Cost, &x.MinStock, &x.Price, &x.Stock); err != nil {
			writeAppErr(w, err)
			return
		}
		x.Stock = round2(x.Stock)
		x.Value = round2(x.Stock * x.Cost)
		x.Low = x.MinStock > 0 && x.Stock <= x.MinStock
		totalValue += x.Value
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "total_value": round2(totalValue)})
}

func (a *App) handleStockCard(w http.ResponseWriter, r *http.Request) {
	pid := qInt(r, "product_id", 0)
	whID := qInt(r, "warehouse_id", 0)
	if pid == 0 {
		writeAppErr(w, badReq("کالا را انتخاب کنید"))
		return
	}
	p, err := scanProduct(a.db.QueryRow(productSelect+` WHERE p.id=?`, pid))
	if err != nil {
		writeAppErr(w, notFound("کالا پیدا نشد"))
		return
	}
	rows, err := a.db.Query(`SELECT m.id, m.date, m.qty, m.cost, COALESCE(m.ref_type,''), COALESCE(m.ref_id,0), COALESCE(m.note,''), COALESCE(w.name,'')
		FROM stock_moves m LEFT JOIN warehouses w ON w.id=m.warehouse_id
		WHERE m.product_id=? AND (?=0 OR m.warehouse_id=?) ORDER BY m.date ASC, m.id ASC`, pid, whID, whID)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type move struct {
		ID        int64   `json:"id"`
		Date      string  `json:"date"`
		Qty       float64 `json:"qty"`
		Cost      float64 `json:"cost"`
		RefType   string  `json:"ref_type"`
		RefID     int64   `json:"ref_id"`
		Note      string  `json:"note"`
		Warehouse string  `json:"warehouse"`
		Balance   float64 `json:"balance"`
	}
	moves := []move{}
	var bal float64
	for rows.Next() {
		var m move
		if err := rows.Scan(&m.ID, &m.Date, &m.Qty, &m.Cost, &m.RefType, &m.RefID, &m.Note, &m.Warehouse); err != nil {
			writeAppErr(w, err)
			return
		}
		bal = round2(bal + m.Qty)
		m.Balance = bal
		m.Cost = round2(m.Cost)
		moves = append(moves, m)
	}
	writeJSON(w, http.StatusOK, map[string]any{"product": p, "moves": moves, "balance": bal})
}

func (a *App) handleInventoryAdjust(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProductID   int64   `json:"product_id"`
		WarehouseID int64   `json:"warehouse_id"`
		Qty         float64 `json:"qty"` // new counted quantity
		Date        string  `json:"date"`
		Note        string  `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	if in.ProductID <= 0 || in.WarehouseID <= 0 {
		writeAppErr(w, badReq("کالا و انبار را انتخاب کنید"))
		return
	}
	if in.Qty < 0 {
		writeAppErr(w, badReq("موجودی شمارش‌شده نمی‌تواند منفی باشد"))
		return
	}
	date := in.Date
	if date == "" {
		date = TodayJalali()
	}
	date, err := NormalizeJalali(date)
	if err != nil {
		writeAppErr(w, badReq("تاریخ نامعتبر است"))
		return
	}
	user := userFromCtx(r)
	err = a.withTx(func(tx *sql.Tx) error {
		p, err := scanProduct(tx.QueryRow(productSelect+` WHERE p.id=?`, in.ProductID))
		if err != nil {
			return notFound("کالا پیدا نشد")
		}
		if p.Kind != "goods" {
			return badReq("اصلاح موجودی فقط برای کالای فیزیکی است")
		}
		cur := stockAt(tx, in.ProductID, in.WarehouseID)
		diff := round2(in.Qty - cur)
		if diff == 0 {
			return badReq("موجودی واردشده با موجودی فعلی برابر است")
		}
		note := strings.TrimSpace(in.Note)
		if note == "" {
			note = "اصلاح موجودی"
		}
		if err := a.addStockMove(tx, in.ProductID, in.WarehouseID, diff, p.Cost, date, "adjust", 0, note); err != nil {
			return err
		}
		val := round2(absFloat(diff) * p.Cost)
		if val > 0 {
			invAcc, err := a.mapAccount(tx, "inventory")
			if err != nil {
				return err
			}
			if diff > 0 {
				incAcc, err := a.mapAccount(tx, "other_income")
				if err != nil {
					return err
				}
				_, err = a.postJournal(tx, date, "مازاد شمارش موجودی: "+p.Name+" — "+note, "adjust", in.ProductID, "inventory", user.ID, []JLine{
					{AccountID: invAcc, Debit: val, Description: p.Name},
					{AccountID: incAcc, Credit: val, Description: note},
				})
				return err
			}
			expAcc, err := a.mapAccount(tx, "adjust_expense")
			if err != nil {
				return err
			}
			_, err = a.postJournal(tx, date, "کسری شمارش موجودی: "+p.Name+" — "+note, "adjust", in.ProductID, "inventory", user.ID, []JLine{
				{AccountID: expAcc, Debit: val, Description: note},
				{AccountID: invAcc, Credit: val, Description: p.Name},
			})
			return err
		}
		return nil
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stock": stockAt(a.db, in.ProductID, in.WarehouseID)})
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func (a *App) handleListTransfers(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(`SELECT t.id, t.number, t.date, t.from_warehouse_id, fw.name, t.to_warehouse_id, tw.name, COALESCE(t.note,'')
		FROM transfers t JOIN warehouses fw ON fw.id=t.from_warehouse_id JOIN warehouses tw ON tw.id=t.to_warehouse_id
		ORDER BY t.date DESC, t.id DESC LIMIT 200`)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type item struct {
		ProductID int64   `json:"product_id"`
		Name      string  `json:"name"`
		Unit      string  `json:"unit"`
		Qty       float64 `json:"qty"`
	}
	type tr struct {
		ID         int64  `json:"id"`
		Number     string `json:"number"`
		Date       string `json:"date"`
		FromID     int64  `json:"from_warehouse_id"`
		FromName   string `json:"from_name"`
		ToID       int64  `json:"to_warehouse_id"`
		ToName     string `json:"to_name"`
		Note       string `json:"note"`
		Items      []item `json:"items"`
	}
	out := []tr{}
	idx := map[int64]int{}
	for rows.Next() {
		var x tr
		if err := rows.Scan(&x.ID, &x.Number, &x.Date, &x.FromID, &x.FromName, &x.ToID, &x.ToName, &x.Note); err != nil {
			writeAppErr(w, err)
			return
		}
		idx[x.ID] = len(out)
		out = append(out, x)
	}
	rows.Close()
	irows, err := a.db.Query(`SELECT ti.transfer_id, ti.product_id, p.name, p.unit, ti.qty FROM transfer_items ti JOIN products p ON p.id=ti.product_id ORDER BY ti.id`)
	if err == nil {
		defer irows.Close()
		for irows.Next() {
			var tid int64
			var it item
			if irows.Scan(&tid, &it.ProductID, &it.Name, &it.Unit, &it.Qty) == nil {
				if i, ok := idx[tid]; ok {
					out[i].Items = append(out[i].Items, it)
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleCreateTransfer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Date            string `json:"date"`
		FromWarehouseID int64  `json:"from_warehouse_id"`
		ToWarehouseID   int64  `json:"to_warehouse_id"`
		Note            string `json:"note"`
		Items           []struct {
			ProductID int64   `json:"product_id"`
			Qty       float64 `json:"qty"`
		} `json:"items"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	if in.FromWarehouseID <= 0 || in.ToWarehouseID <= 0 || in.FromWarehouseID == in.ToWarehouseID {
		writeAppErr(w, badReq("انبار مبدأ و مقصد باید متفاوت و انتخاب‌شده باشند"))
		return
	}
	if len(in.Items) == 0 {
		writeAppErr(w, badReq("حداقل یک کالا اضافه کنید"))
		return
	}
	date := in.Date
	if date == "" {
		date = TodayJalali()
	}
	date, err := NormalizeJalali(date)
	if err != nil {
		writeAppErr(w, badReq("تاریخ نامعتبر است"))
		return
	}
	allowNeg := a.getSetting("allow_negative_stock") == "1"
	user := userFromCtx(r)
	var tid int64
	err = a.withTx(func(tx *sql.Tx) error {
		num, err := a.nextCounter(tx, "transfer")
		if err != nil {
			return err
		}
		number := a.getSetting("transfer_prefix") + padNumber(num, 6)
		res, err := tx.Exec(`INSERT INTO transfers(number,date,from_warehouse_id,to_warehouse_id,note,user_id,created_at) VALUES(?,?,?,?,?,?,?)`,
			number, date, in.FromWarehouseID, in.ToWarehouseID, strings.TrimSpace(in.Note), user.ID, time.Now().Unix())
		if err != nil {
			return err
		}
		tid, _ = res.LastInsertId()
		seen := map[int64]bool{}
		for _, it := range in.Items {
			if it.ProductID <= 0 || it.Qty <= 0 {
				return badReq("کالا و تعداد باید معتبر باشند")
			}
			if seen[it.ProductID] {
				return badReq("هر کالا را فقط یک بار در انتقال وارد کنید")
			}
			seen[it.ProductID] = true
			p, err := scanProduct(tx.QueryRow(productSelect+` WHERE p.id=?`, it.ProductID))
			if err != nil {
				return notFound("کالا پیدا نشد")
			}
			if p.Kind != "goods" {
				return badReq("فقط کالای فیزیکی قابل انتقال است: " + p.Name)
			}
			if !allowNeg && stockAt(tx, it.ProductID, in.FromWarehouseID) < it.Qty {
				return badReq("موجودی انبار مبدأ برای «" + p.Name + "» کافی نیست")
			}
			if _, err := tx.Exec(`INSERT INTO transfer_items(transfer_id, product_id, qty) VALUES(?,?,?)`, tid, it.ProductID, it.Qty); err != nil {
				return err
			}
			if err := a.addStockMove(tx, it.ProductID, in.FromWarehouseID, -it.Qty, p.Cost, date, "transfer", tid, "انتقال "+number); err != nil {
				return err
			}
			if err := a.addStockMove(tx, it.ProductID, in.ToWarehouseID, it.Qty, p.Cost, date, "transfer", tid, "انتقال "+number); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(user.ID, "create_transfer", "transfer", tid, "")
	writeJSON(w, http.StatusCreated, map[string]any{"id": tid})
}

func (a *App) handleDeleteTransfer(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	user := userFromCtx(r)
	err = a.withTx(func(tx *sql.Tx) error {
		var number, date string
		var from, to int64
		if err := tx.QueryRow(`SELECT number, date, from_warehouse_id, to_warehouse_id FROM transfers WHERE id=?`, id).Scan(&number, &date, &from, &to); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return notFound("انتقال پیدا نشد")
			}
			return err
		}
		rows, err := tx.Query(`SELECT product_id, qty FROM transfer_items WHERE transfer_id=?`, id)
		if err != nil {
			return err
		}
		type it struct {
			pid int64
			qty float64
		}
		var items []it
		for rows.Next() {
			var x it
			if err := rows.Scan(&x.pid, &x.qty); err != nil {
				rows.Close()
				return err
			}
			items = append(items, x)
		}
		rows.Close()
		for _, it := range items {
			var cost float64
			_ = tx.QueryRow(`SELECT cost FROM products WHERE id=?`, it.pid).Scan(&cost)
			if err := a.addStockMove(tx, it.pid, to, -it.qty, cost, date, "transfer_void", id, "برگشت انتقال "+number); err != nil {
				return err
			}
			if err := a.addStockMove(tx, it.pid, from, it.qty, cost, date, "transfer_void", id, "برگشت انتقال "+number); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM transfer_items WHERE transfer_id=?`, id); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM transfers WHERE id=?`, id)
		return err
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(user.ID, "delete_transfer", "transfer", id, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func padNumber(n int64, width int) string {
	s := strconvItoa(n)
	for len(s) < width {
		s = "0" + s
	}
	return s
}

func strconvItoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
