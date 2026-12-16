package app

import (
	"database/sql"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"
)

type JLine struct {
	AccountID   int64   `json:"account_id"`
	Debit       float64 `json:"debit"`
	Credit      float64 `json:"credit"`
	Description string  `json:"description"`
}

// postJournal writes a balanced journal entry inside tx. Zero lines are skipped.
func (a *App) postJournal(tx *sql.Tx, date, desc, refType string, refID int64, source string, userID int64, lines []JLine) (int64, error) {
	var clean []JLine
	var sumD, sumC float64
	for _, l := range lines {
		d, c := round2(l.Debit), round2(l.Credit)
		if d == 0 && c == 0 {
			continue
		}
		if d < 0 || c < 0 {
			return 0, badReq("مبلغ بدهکار یا بستانکار نمی‌تواند منفی باشد")
		}
		clean = append(clean, JLine{AccountID: l.AccountID, Debit: d, Credit: c, Description: l.Description})
		sumD += d
		sumC += c
	}
	if len(clean) == 0 {
		return 0, nil
	}
	if math.Abs(sumD-sumC) > 0.01 {
		return 0, errf(http.StatusBadRequest, "UNBALANCED", "سند تراز نیست: جمع بدهکار و بستانکار برابر نیست")
	}
	number, err := a.nextCounter(tx, "journal")
	if err != nil {
		return 0, err
	}
	now := time.Now().Unix()
	res, err := tx.Exec(`INSERT INTO journal_entries(number,date,description,ref_type,ref_id,source,created_by,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		number, date, desc, refType, nullID(refID), source, nullID(userID), now)
	if err != nil {
		return 0, err
	}
	entryID, _ := res.LastInsertId()
	for _, l := range clean {
		if _, err := tx.Exec(`INSERT INTO journal_lines(entry_id,account_id,debit,credit,description) VALUES(?,?,?,?,?)`,
			entryID, l.AccountID, l.Debit, l.Credit, l.Description); err != nil {
			return 0, err
		}
	}
	return entryID, nil
}

// postReverse writes a reversing entry for all lines of an existing journal entry (found by ref).
func (a *App) postReverse(tx *sql.Tx, refType string, refID int64, date, desc, source string, userID int64) error {
	rows, err := tx.Query(`SELECT l.account_id, l.debit, l.credit, COALESCE(l.description,'') FROM journal_lines l JOIN journal_entries e ON e.id=l.entry_id WHERE e.ref_type=? AND e.ref_id=? ORDER BY l.id`, refType, refID)
	if err != nil {
		return err
	}
	var lines []JLine
	for rows.Next() {
		var l JLine
		if err := rows.Scan(&l.AccountID, &l.Debit, &l.Credit, &l.Description); err != nil {
			rows.Close()
			return err
		}
		lines = append(lines, JLine{AccountID: l.AccountID, Debit: l.Credit, Credit: l.Debit, Description: l.Description})
	}
	rows.Close()
	if len(lines) == 0 {
		return nil
	}
	_, err = a.postJournal(tx, date, desc, source, refID, source, userID, lines)
	return err
}

func (a *App) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(`SELECT id, code, name, COALESCE(parent_id,0), type, is_group, system FROM accounts ORDER BY code`)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type acc struct {
		ID       int64  `json:"id"`
		Code     string `json:"code"`
		Name     string `json:"name"`
		ParentID int64  `json:"parent_id"`
		Type     string `json:"type"`
		IsGroup  bool   `json:"is_group"`
		System   bool   `json:"system"`
		Balance  float64 `json:"balance"`
		MapKey   string `json:"map_key"`
	}
	out := []acc{}
	idx := map[int64]int{}
	for rows.Next() {
		var x acc
		var g, s int
		if err := rows.Scan(&x.ID, &x.Code, &x.Name, &x.ParentID, &x.Type, &g, &s); err != nil {
			writeAppErr(w, err)
			return
		}
		x.IsGroup = g == 1
		x.System = s == 1
		idx[x.ID] = len(out)
		out = append(out, x)
	}
	rows.Close()
	// attach map keys
	mrows, err := a.db.Query(`SELECT key, account_id FROM account_maps`)
	if err == nil {
		for mrows.Next() {
			var k string
			var aid int64
			if mrows.Scan(&k, &aid) == nil {
				if i, ok := idx[aid]; ok {
					out[i].MapKey = k
				}
			}
		}
		mrows.Close()
	}
	// balances (debit - credit) for leaf accounts
	brows, err := a.db.Query(`SELECT account_id, COALESCE(SUM(debit-credit),0) FROM journal_lines GROUP BY account_id`)
	if err == nil {
		for brows.Next() {
			var aid int64
			var bal float64
			if brows.Scan(&aid, &bal) == nil {
				if i, ok := idx[aid]; ok {
					out[i].Balance = round2(bal)
				}
			}
		}
		brows.Close()
	}
	writeJSON(w, http.StatusOK, out)
}

func accountTypeValid(t string) bool {
	return containsStr([]string{"asset", "liability", "equity", "revenue", "expense"}, t)
}

func (a *App) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code     string `json:"code"`
		Name     string `json:"name"`
		ParentID int64  `json:"parent_id"`
		Type     string `json:"type"`
		IsGroup  bool   `json:"is_group"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.Code = strings.TrimSpace(in.Code)
	in.Name = strings.TrimSpace(in.Name)
	if in.Code == "" || in.Name == "" {
		writeAppErr(w, badReq("کد و نام حساب الزامی است"))
		return
	}
	if in.ParentID > 0 {
		var ptype string
		var isGroup int
		if err := a.db.QueryRow(`SELECT type, is_group FROM accounts WHERE id=?`, in.ParentID).Scan(&ptype, &isGroup); err != nil {
			writeAppErr(w, notFound("حساب والد پیدا نشد"))
			return
		}
		if isGroup != 1 {
			writeAppErr(w, badReq("حساب والد باید گروه باشد"))
			return
		}
		if in.Type == "" {
			in.Type = ptype
		}
	}
	if !accountTypeValid(in.Type) {
		writeAppErr(w, badReq("نوع حساب نامعتبر است"))
		return
	}
	g := 0
	if in.IsGroup {
		g = 1
	}
	res, err := a.db.Exec(`INSERT INTO accounts(code,name,parent_id,type,is_group,system) VALUES(?,?,?,?,?,0)`,
		in.Code, in.Name, nullID(in.ParentID), in.Type, g)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeAppErr(w, errf(http.StatusConflict, "DUPLICATE", "این کد حساب قبلاً ثبت شده است"))
			return
		}
		writeAppErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (a *App) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var in struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	var curCode, curName string
	var system int
	if err := a.db.QueryRow(`SELECT code, name, system FROM accounts WHERE id=?`, id).Scan(&curCode, &curName, &system); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAppErr(w, notFound("حساب پیدا نشد"))
			return
		}
		writeAppErr(w, err)
		return
	}
	in.Code = strings.TrimSpace(in.Code)
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = curName
	}
	if in.Code == "" || system == 1 {
		in.Code = curCode
	}
	if _, err := a.db.Exec(`UPDATE accounts SET code=?, name=? WHERE id=?`, in.Code, in.Name, id); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeAppErr(w, errf(http.StatusConflict, "DUPLICATE", "این کد حساب قبلاً ثبت شده است"))
			return
		}
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var system int
	if err := a.db.QueryRow(`SELECT system FROM accounts WHERE id=?`, id).Scan(&system); err != nil {
		writeAppErr(w, notFound("حساب پیدا نشد"))
		return
	}
	if system == 1 {
		writeAppErr(w, badReq("حساب‌های پیش‌فرض قابل حذف نیستند"))
		return
	}
	var children, lines, maps int
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM accounts WHERE parent_id=?`, id).Scan(&children)
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM journal_lines WHERE account_id=?`, id).Scan(&lines)
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM account_maps WHERE account_id=?`, id).Scan(&maps)
	if children > 0 || maps > 0 {
		writeAppErr(w, badReq("حساب دارای زیرمجموعه یا نقش پیش‌فرض است و حذف نمی‌شود"))
		return
	}
	if lines > 0 {
		writeAppErr(w, badReq("حساب دارای گردش مالی است و حذف نمی‌شود"))
		return
	}
	if _, err := a.db.Exec(`DELETE FROM accounts WHERE id=?`, id); err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleListJournal(w http.ResponseWriter, r *http.Request) {
	from, to := qStr(r, "from"), qStr(r, "to")
	q := qStr(r, "q")
	source := qStr(r, "source")
	where := []string{"1=1"}
	args := []any{}
	if from != "" {
		where = append(where, "e.date >= ?")
		args = append(args, from)
	}
	if to != "" {
		where = append(where, "e.date <= ?")
		args = append(args, to)
	}
	if source != "" {
		where = append(where, "e.source = ?")
		args = append(args, source)
	}
	if q != "" {
		where = append(where, "(COALESCE(e.description,'') LIKE ? OR e.ref_type LIKE ? OR CAST(e.number AS TEXT) LIKE ?)")
		args = append(args, "%"+q+"%", "%"+q+"%", "%"+q+"%")
	}
	rows, err := a.db.Query(`SELECT e.id, e.number, e.date, COALESCE(e.description,''), COALESCE(e.ref_type,''), COALESCE(e.source,''), e.created_at,
		(SELECT COALESCE(SUM(debit),0) FROM journal_lines l WHERE l.entry_id=e.id)
		FROM journal_entries e WHERE `+strings.Join(where, " AND ")+` ORDER BY e.date DESC, e.id DESC LIMIT 500`, args...)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		ID          int64   `json:"id"`
		Number      int64   `json:"number"`
		Date        string  `json:"date"`
		Description string  `json:"description"`
		RefType     string  `json:"ref_type"`
		Source      string  `json:"source"`
		CreatedAt   int64   `json:"created_at"`
		Amount      float64 `json:"amount"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.ID, &x.Number, &x.Date, &x.Description, &x.RefType, &x.Source, &x.CreatedAt, &x.Amount); err != nil {
			writeAppErr(w, err)
			return
		}
		x.Amount = round2(x.Amount)
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleGetJournal(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var e struct {
		ID          int64   `json:"id"`
		Number      int64   `json:"number"`
		Date        string  `json:"date"`
		Description string  `json:"description"`
		RefType     string  `json:"ref_type"`
		Source      string  `json:"source"`
		CreatedAt   int64   `json:"created_at"`
		Lines       []JLine `json:"lines"`
	}
	var refType, source sql.NullString
	if err := a.db.QueryRow(`SELECT id, number, date, COALESCE(description,''), ref_type, source, created_at FROM journal_entries WHERE id=?`, id).
		Scan(&e.ID, &e.Number, &e.Date, &e.Description, &refType, &source, &e.CreatedAt); err != nil {
		writeAppErr(w, notFound("سند پیدا نشد"))
		return
	}
	e.RefType = refType.String
	e.Source = source.String
	rows, err := a.db.Query(`SELECT l.account_id, a.code, a.name, l.debit, l.credit, COALESCE(l.description,'') FROM journal_lines l JOIN accounts a ON a.id=l.account_id WHERE l.entry_id=? ORDER BY l.id`, id)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type line struct {
		AccountID   int64   `json:"account_id"`
		AccountCode string  `json:"account_code"`
		AccountName string  `json:"account_name"`
		Debit       float64 `json:"debit"`
		Credit      float64 `json:"credit"`
		Description string  `json:"description"`
	}
	lines := []line{}
	for rows.Next() {
		var l line
		if err := rows.Scan(&l.AccountID, &l.AccountCode, &l.AccountName, &l.Debit, &l.Credit, &l.Description); err != nil {
			writeAppErr(w, err)
			return
		}
		lines = append(lines, l)
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": e, "lines": lines})
}

func (a *App) handleCreateJournal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Date        string  `json:"date"`
		Description string  `json:"description"`
		Lines       []JLine `json:"lines"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	date, err := NormalizeJalali(in.Date)
	if err != nil {
		writeAppErr(w, badReq("تاریخ سند نامعتبر است"))
		return
	}
	if len(in.Lines) < 2 {
		writeAppErr(w, badReq("سند باید حداقل دو ردیف داشته باشد"))
		return
	}
	var sumD, sumC float64
	for i, l := range in.Lines {
		if l.Debit < 0 || l.Credit < 0 {
			writeAppErr(w, badReq("مبلغ ردیف‌ها نمی‌تواند منفی باشد"))
			return
		}
		if (l.Debit > 0) == (l.Credit > 0) {
			writeAppErr(w, badReq("در هر ردیف فقط یکی از بدهکار یا بستانکار باید مقدار داشته باشد"))
			return
		}
		var isGroup int
		if err := a.db.QueryRow(`SELECT is_group FROM accounts WHERE id=?`, l.AccountID).Scan(&isGroup); err != nil {
			writeAppErr(w, badReq("حساب ردیف "+string(rune('۱'+i))+" نامعتبر است"))
			return
		}
		if isGroup == 1 {
			writeAppErr(w, badReq("حساب‌های گروهی قابل استفاده در سند نیستند"))
			return
		}
		sumD += l.Debit
		sumC += l.Credit
	}
	if math.Abs(sumD-sumC) > 0.01 {
		writeAppErr(w, errf(http.StatusBadRequest, "UNBALANCED", "سند تراز نیست: جمع بدهکار و بستانکار برابر نیست"))
		return
	}
	user := userFromCtx(r)
	var entryID int64
	err = a.withTx(func(tx *sql.Tx) error {
		id, err := a.postJournal(tx, date, strings.TrimSpace(in.Description), "manual", 0, "manual", user.ID, in.Lines)
		entryID = id
		return err
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(user.ID, "create_journal", "journal", entryID, in.Description)
	writeJSON(w, http.StatusCreated, map[string]any{"id": entryID})
}

func (a *App) handleDeleteJournal(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var source string
	if err := a.db.QueryRow(`SELECT source FROM journal_entries WHERE id=?`, id).Scan(&source); err != nil {
		writeAppErr(w, notFound("سند پیدا نشد"))
		return
	}
	if source != "manual" {
		writeAppErr(w, badReq("سندهای خودکار از این بخش قابل حذف نیستند؛ از فاکتور مربوطه استفاده کنید"))
		return
	}
	err = a.withTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM journal_lines WHERE entry_id=?`, id); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM journal_entries WHERE id=?`, id)
		return err
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(userFromCtx(r).ID, "delete_journal", "journal", id, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
