package app

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Category struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	ParentID int64  `json:"parent_id"`
}

func (a *App) handleListCategories(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(`SELECT id, name, COALESCE(parent_id,0) FROM categories ORDER BY name`)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.ParentID); err != nil {
			writeAppErr(w, err)
			return
		}
		out = append(out, c)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleSaveCategory(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		ParentID int64  `json:"parent_id"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		writeAppErr(w, badReq("نام گروه الزامی است"))
		return
	}
	if in.ParentID > 0 && in.ParentID == in.ID {
		writeAppErr(w, badReq("گروه نمی‌تواند والد خودش باشد"))
		return
	}
	if in.ID > 0 {
		if _, err := a.db.Exec(`UPDATE categories SET name=?, parent_id=? WHERE id=?`, in.Name, nullID(in.ParentID), in.ID); err != nil {
			writeAppErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": in.ID})
		return
	}
	res, err := a.db.Exec(`INSERT INTO categories(name, parent_id) VALUES(?,?)`, in.Name, nullID(in.ParentID))
	if err != nil {
		writeAppErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (a *App) handleDeleteCategory(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var children, products int
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM categories WHERE parent_id=?`, id).Scan(&children)
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM products WHERE category_id=?`, id).Scan(&products)
	if children > 0 {
		writeAppErr(w, badReq("ابتدا زیرگروه‌ها را حذف یا جابه‌جا کنید"))
		return
	}
	if products > 0 {
		writeAppErr(w, badReq("این گروه کالا دارد و حذف نمی‌شود"))
		return
	}
	_, _ = a.db.Exec(`DELETE FROM categories WHERE id=?`, id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type Product struct {
	ID             int64          `json:"id"`
	Barcode        string         `json:"barcode"`
	Name           string         `json:"name"`
	CategoryID     int64          `json:"category_id"`
	CategoryName   string         `json:"category_name"`
	Unit           string         `json:"unit"`
	Kind           string         `json:"kind"`
	PriceRetail    float64        `json:"price_retail"`
	PriceWholesale float64        `json:"price_wholesale"`
	Cost           float64        `json:"cost"`
	MinStock       float64        `json:"min_stock"`
	TrackSerial    bool           `json:"track_serial"`
	Active         bool           `json:"active"`
	Stock          float64        `json:"stock"`
	HasVariants    bool           `json:"has_variants"`
	Variants       []Variant      `json:"variants,omitempty"`
	Serials        []string       `json:"serials,omitempty"`
}

type Variant struct {
	ID             int64   `json:"id"`
	ProductID      int64   `json:"product_id"`
	Name           string  `json:"name"`
	Barcode        string  `json:"barcode"`
	PriceRetail    float64 `json:"price_retail"`
	PriceWholesale float64 `json:"price_wholesale"`
}

const productSelect = `SELECT p.id, COALESCE(p.barcode,''), p.name, COALESCE(p.category_id,0), COALESCE(c.name,''), p.unit, p.kind,
	p.price_retail, p.price_wholesale, p.cost, p.min_stock, p.track_serial, p.active,
	COALESCE((SELECT SUM(m.qty) FROM stock_moves m WHERE m.product_id=p.id),0) AS stock,
	(SELECT COUNT(*) FROM variants v WHERE v.product_id=p.id) AS vcount
	FROM products p LEFT JOIN categories c ON c.id=p.category_id`

func scanProduct(sc interface{ Scan(...any) error }) (Product, error) {
	var p Product
	var ts, active int
	var vcount int
	err := sc.Scan(&p.ID, &p.Barcode, &p.Name, &p.CategoryID, &p.CategoryName, &p.Unit, &p.Kind,
		&p.PriceRetail, &p.PriceWholesale, &p.Cost, &p.MinStock, &ts, &active, &p.Stock, &vcount)
	p.TrackSerial = ts == 1
	p.Active = active == 1
	p.HasVariants = vcount > 0
	p.Stock = round2(p.Stock)
	return p, err
}

func (a *App) handleListProducts(w http.ResponseWriter, r *http.Request) {
	q := qStr(r, "q")
	cat := qInt(r, "category", 0)
	limit := qInt(r, "limit", 500)
	includeInactive := qStr(r, "all") == "1"
	where := []string{"1=1"}
	args := []any{}
	if q != "" {
		where = append(where, "(p.name LIKE ? OR COALESCE(p.barcode,'') LIKE ?)")
		args = append(args, "%"+q+"%", "%"+q+"%")
	}
	if cat > 0 {
		where = append(where, "(p.category_id = ? OR p.category_id IN (SELECT id FROM categories WHERE parent_id=?))")
		args = append(args, cat, cat)
	}
	if !includeInactive {
		where = append(where, "p.active=1")
	}
	rows, err := a.db.Query(productSelect+` WHERE `+strings.Join(where, " AND ")+` ORDER BY p.name LIMIT ?`, append(args, limit)...)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	out := []Product{}
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			writeAppErr(w, err)
			return
		}
		out = append(out, p)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) loadProductDetails(p *Product) {
	vrows, err := a.db.Query(`SELECT id, product_id, name, COALESCE(barcode,''), price_retail, price_wholesale FROM variants WHERE product_id=? ORDER BY id`, p.ID)
	if err == nil {
		defer vrows.Close()
		for vrows.Next() {
			var v Variant
			if vrows.Scan(&v.ID, &v.ProductID, &v.Name, &v.Barcode, &v.PriceRetail, &v.PriceWholesale) == nil {
				p.Variants = append(p.Variants, v)
			}
		}
	}
	srows, err := a.db.Query(`SELECT serial FROM serials WHERE product_id=? ORDER BY id`, p.ID)
	if err == nil {
		defer srows.Close()
		for srows.Next() {
			var s string
			if srows.Scan(&s) == nil {
				p.Serials = append(p.Serials, s)
			}
		}
	}
}

func (a *App) handleGetProduct(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	p, err := scanProduct(a.db.QueryRow(productSelect+` WHERE p.id=?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAppErr(w, notFound("کالا پیدا نشد"))
			return
		}
		writeAppErr(w, err)
		return
	}
	a.loadProductDetails(&p)
	writeJSON(w, http.StatusOK, p)
}

// handleProductByBarcode finds an active product or variant by exact barcode.
func (a *App) handleProductByBarcode(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(r.PathValue("code"))
	if code == "" {
		writeAppErr(w, notFound("بارکد خالی است"))
		return
	}
	p, err := scanProduct(a.db.QueryRow(productSelect+` WHERE p.barcode=? AND p.active=1`, code))
	if err == nil {
		a.loadProductDetails(&p)
		writeJSON(w, http.StatusOK, p)
		return
	}
	var vid, pid int64
	if err := a.db.QueryRow(`SELECT v.id, v.product_id FROM variants v JOIN products p ON p.id=v.product_id WHERE v.barcode=? AND p.active=1`, code).Scan(&vid, &pid); err != nil {
		writeAppErr(w, notFound("کالایی با این بارکد پیدا نشد"))
		return
	}
	p, err = scanProduct(a.db.QueryRow(productSelect+` WHERE p.id=?`, pid))
	if err != nil {
		writeAppErr(w, notFound("کالایی با این بارکد پیدا نشد"))
		return
	}
	a.loadProductDetails(&p)
	writeJSON(w, http.StatusOK, map[string]any{"product": p, "variant_id": vid})
}

type productInput struct {
	Barcode        string              `json:"barcode"`
	Name           string              `json:"name"`
	CategoryID     int64               `json:"category_id"`
	Unit           string              `json:"unit"`
	Kind           string              `json:"kind"`
	PriceRetail    float64             `json:"price_retail"`
	PriceWholesale float64             `json:"price_wholesale"`
	MinStock       float64             `json:"min_stock"`
	TrackSerial    bool                `json:"track_serial"`
	Active         *bool               `json:"active"`
	Variants       []json.RawMessage   `json:"variants"`
}

func parseVariants(raw []json.RawMessage) ([]Variant, error) {
	var out []Variant
	for _, m := range raw {
		var v Variant
		if err := json.Unmarshal(m, &v); err != nil {
			return nil, badReq("داده تنوع کالا نامعتبر است")
		}
		v.Name = strings.TrimSpace(v.Name)
		v.Barcode = strings.TrimSpace(v.Barcode)
		if v.Name == "" {
			return nil, badReq("نام تنوع کالا الزامی است")
		}
		out = append(out, v)
	}
	return out, nil
}

func (a *App) saveVariants(tx *sql.Tx, productID int64, variants []Variant) error {
	for _, v := range variants {
		if v.ID > 0 {
			_, err := tx.Exec(`UPDATE variants SET name=?, barcode=?, price_retail=?, price_wholesale=? WHERE id=? AND product_id=?`,
				v.Name, nullStr(v.Barcode), v.PriceRetail, v.PriceWholesale, v.ID, productID)
			if err != nil {
				return err
			}
		} else {
			_, err := tx.Exec(`INSERT INTO variants(product_id,name,barcode,price_retail,price_wholesale) VALUES(?,?,?,?,?)`,
				productID, v.Name, nullStr(v.Barcode), v.PriceRetail, v.PriceWholesale)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *App) handleCreateProduct(w http.ResponseWriter, r *http.Request) {
	var in productInput
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Barcode = strings.TrimSpace(in.Barcode)
	in.Unit = strings.TrimSpace(in.Unit)
	if in.Name == "" {
		writeAppErr(w, badReq("نام کالا الزامی است"))
		return
	}
	if in.Unit == "" {
		in.Unit = "عدد"
	}
	if in.Kind == "" {
		in.Kind = "goods"
	}
	if in.Kind != "goods" && in.Kind != "service" {
		writeAppErr(w, badReq("نوع کالا نامعتبر است"))
		return
	}
	if in.PriceRetail < 0 || in.PriceWholesale < 0 || in.MinStock < 0 {
		writeAppErr(w, badReq("قیمت‌ها و حداقل موجودی نمی‌توانند منفی باشند"))
		return
	}
	variants, err := parseVariants(in.Variants)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	ts := 0
	if in.TrackSerial {
		ts = 1
	}
	var id int64
	err = a.withTx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO products(barcode,name,category_id,unit,kind,price_retail,price_wholesale,min_stock,track_serial,active,created_at) VALUES(?,?,?,?,?,?,?,?,?,1,?)`,
			nullStr(in.Barcode), in.Name, nullID(in.CategoryID), in.Unit, in.Kind, in.PriceRetail, in.PriceWholesale, in.MinStock, ts, time.Now().Unix())
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		return a.saveVariants(tx, id, variants)
	})
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeAppErr(w, errf(http.StatusConflict, "DUPLICATE", "این بارکد قبلاً برای کالای دیگری ثبت شده است"))
			return
		}
		writeAppErr(w, err)
		return
	}
	a.audit(userFromCtx(r).ID, "create_product", "product", id, in.Name)
	p, _ := scanProduct(a.db.QueryRow(productSelect+` WHERE p.id=?`, id))
	a.loadProductDetails(&p)
	writeJSON(w, http.StatusCreated, p)
}

func (a *App) handleUpdateProduct(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var in productInput
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Barcode = strings.TrimSpace(in.Barcode)
	in.Unit = strings.TrimSpace(in.Unit)
	if in.Name == "" {
		writeAppErr(w, badReq("نام کالا الزامی است"))
		return
	}
	if in.Unit == "" {
		in.Unit = "عدد"
	}
	if in.Kind == "" {
		in.Kind = "goods"
	}
	variants, err := parseVariants(in.Variants)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	active := 1
	if in.Active != nil && !*in.Active {
		active = 0
	}
	ts := 0
	if in.TrackSerial {
		ts = 1
	}
	var existing int
	if err := a.db.QueryRow(`SELECT COUNT(*) FROM products WHERE id=?`, id).Scan(&existing); err != nil || existing == 0 {
		writeAppErr(w, notFound("کالا پیدا نشد"))
		return
	}
	err = a.withTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE products SET barcode=?, name=?, category_id=?, unit=?, kind=?, price_retail=?, price_wholesale=?, min_stock=?, track_serial=?, active=? WHERE id=?`,
			nullStr(in.Barcode), in.Name, nullID(in.CategoryID), in.Unit, in.Kind, in.PriceRetail, in.PriceWholesale, in.MinStock, ts, active, id); err != nil {
			return err
		}
		return a.saveVariants(tx, id, variants)
	})
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeAppErr(w, errf(http.StatusConflict, "DUPLICATE", "این بارکد قبلاً برای کالای دیگری ثبت شده است"))
			return
		}
		writeAppErr(w, err)
		return
	}
	p, _ := scanProduct(a.db.QueryRow(productSelect+` WHERE p.id=?`, id))
	a.loadProductDetails(&p)
	writeJSON(w, http.StatusOK, p)
}

func (a *App) handleDeleteProduct(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var moves, saleItems, purchItems int
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM stock_moves WHERE product_id=?`, id).Scan(&moves)
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM sale_items WHERE product_id=?`, id).Scan(&saleItems)
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM purchase_items WHERE product_id=?`, id).Scan(&purchItems)
	if moves > 0 || saleItems > 0 || purchItems > 0 {
		writeAppErr(w, badReq("این کالا گردش دارد و حذف نمی‌شود؛ آن را غیرفعال کنید"))
		return
	}
	err = a.withTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM variants WHERE product_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM serials WHERE product_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM quick_keys WHERE product_id=?`, id); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM products WHERE id=?`, id)
		return err
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleDeleteVariant(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	_, _ = a.db.Exec(`DELETE FROM variants WHERE id=?`, id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleAddSerials adds serial numbers to a product (for goods received outside purchases).
func (a *App) handleAddSerials(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProductID int64    `json:"product_id"`
		Serials   []string `json:"serials"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	if in.ProductID <= 0 {
		writeAppErr(w, badReq("کالا را انتخاب کنید"))
		return
	}
	added := 0
	for _, s := range in.Serials {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		res, err := a.db.Exec(`INSERT OR IGNORE INTO serials(product_id, serial, status) VALUES(?,?,'in_stock')`, in.ProductID, s)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				added++
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added})
}

func (a *App) handleDeleteSerial(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var status string
	if err := a.db.QueryRow(`SELECT status FROM serials WHERE id=?`, id).Scan(&status); err != nil {
		writeAppErr(w, notFound("سریال پیدا نشد"))
		return
	}
	if status != "in_stock" {
		writeAppErr(w, badReq("سریال فروخته‌شده قابل حذف نیست"))
		return
	}
	_, _ = a.db.Exec(`DELETE FROM serials WHERE id=?`, id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleListSerials(w http.ResponseWriter, r *http.Request) {
	pid := qInt(r, "product_id", 0)
	status := qStr(r, "status")
	rows, err := a.db.Query(`SELECT s.id, s.product_id, p.name, s.serial, s.status, COALESCE(s.sale_id,0) FROM serials s JOIN products p ON p.id=s.product_id
		WHERE (?=0 OR s.product_id=?) AND (?='' OR s.status=?) ORDER BY s.id DESC LIMIT 500`, pid, pid, status, status)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		ID        int64  `json:"id"`
		ProductID int64  `json:"product_id"`
		Product   string `json:"product_name"`
		Serial    string `json:"serial"`
		Status    string `json:"status"`
		SaleID    int64  `json:"sale_id"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.ID, &x.ProductID, &x.Product, &x.Serial, &x.Status, &x.SaleID); err != nil {
			writeAppErr(w, err)
			return
		}
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, out)
}

// handleImportProducts imports products from CSV: name,price_retail,price_wholesale,unit,barcode,min_stock
func (a *App) handleImportProducts(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CSV string `json:"csv"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.CSV = strings.TrimPrefix(in.CSV, "\ufeff")
	rd := csv.NewReader(strings.NewReader(in.CSV))
	rd.FieldsPerRecord = -1
	rd.TrimLeadingSpace = true
	records, err := rd.ReadAll()
	if err != nil {
		writeAppErr(w, badReq("ساختار CSV نامعتبر است"))
		return
	}
	imported, skipped := 0, 0
	errs := []string{}
	err = a.withTx(func(tx *sql.Tx) error {
		for i, rec := range records {
			if i == 0 && len(rec) > 0 && (strings.Contains(rec[0], "نام") || strings.EqualFold(strings.TrimSpace(rec[0]), "name")) {
				continue
			}
			get := func(j int) string {
				if j < len(rec) {
					return strings.TrimSpace(rec[j])
				}
				return ""
			}
			name := get(0)
			if name == "" {
				continue
			}
			priceRetail, _ := strconv.ParseFloat(strings.ReplaceAll(get(1), ",", ""), 64)
			priceWholesale, _ := strconv.ParseFloat(strings.ReplaceAll(get(2), ",", ""), 64)
			unit := get(3)
			if unit == "" {
				unit = "عدد"
			}
			barcode := get(4)
			minStock, _ := strconv.ParseFloat(strings.ReplaceAll(get(5), ",", ""), 64)
			_, err := tx.Exec(`INSERT INTO products(barcode,name,unit,kind,price_retail,price_wholesale,min_stock,active,created_at) VALUES(?,?,?,'goods',?,?,?,1,?)`,
				nullStr(barcode), name, unit, priceRetail, priceWholesale, minStock, time.Now().Unix())
			if err != nil {
				if strings.Contains(strings.ToLower(err.Error()), "unique") {
					skipped++
					if len(errs) < 10 {
						errs = append(errs, "ردیف "+strconv.Itoa(i+1)+": بارکد تکراری ("+barcode+")")
					}
					continue
				}
				return err
			}
			imported++
		}
		return nil
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"imported": imported, "skipped": skipped, "warnings": errs})
}

// handleImportCustomers imports customers from CSV: name,phone,address
func (a *App) handleImportCustomers(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CSV string `json:"csv"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.CSV = strings.TrimPrefix(in.CSV, "\ufeff")
	rd := csv.NewReader(strings.NewReader(in.CSV))
	rd.FieldsPerRecord = -1
	records, err := rd.ReadAll()
	if err != nil {
		writeAppErr(w, badReq("ساختار CSV نامعتبر است"))
		return
	}
	imported := 0
	err = a.withTx(func(tx *sql.Tx) error {
		for i, rec := range records {
			if i == 0 && len(rec) > 0 && (strings.Contains(rec[0], "نام") || strings.EqualFold(strings.TrimSpace(rec[0]), "name")) {
				continue
			}
			get := func(j int) string {
				if j < len(rec) {
					return strings.TrimSpace(rec[j])
				}
				return ""
			}
			name := get(0)
			if name == "" {
				continue
			}
			if _, err := tx.Exec(`INSERT INTO customers(name, phone, address, active, created_at) VALUES(?,?,?,1,?)`,
				name, get(1), get(2), time.Now().Unix()); err != nil {
				return err
			}
			imported++
		}
		return nil
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"imported": imported})
}
