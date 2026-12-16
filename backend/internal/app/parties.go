package app

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

type Party struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Phone     string  `json:"phone"`
	Address   string  `json:"address"`
	Note      string  `json:"note"`
	Active    bool    `json:"active"`
	CreatedAt int64   `json:"created_at"`
	Balance   float64 `json:"balance"`
}

func (a *App) listParties(w http.ResponseWriter, r *http.Request, table string) {
	q := qStr(r, "q")
	all := qStr(r, "all") == "1"
	where := []string{"1=1"}
	args := []any{}
	if q != "" {
		where = append(where, "(t.name LIKE ? OR COALESCE(t.phone,'') LIKE ?)")
		args = append(args, "%"+q+"%", "%"+q+"%")
	}
	if !all {
		where = append(where, "t.active=1")
	}
	partyType := strings.TrimSuffix(table, "s")
	rows, err := a.db.Query(`SELECT t.id, t.name, COALESCE(t.phone,''), COALESCE(t.address,''), COALESCE(t.note,''), t.active, t.created_at,
		COALESCE((SELECT SUM(l.debit-l.credit) FROM party_ledger l WHERE l.party_type=? AND l.party_id=t.id),0) AS balance
		FROM `+table+` t WHERE `+strings.Join(where, " AND ")+` ORDER BY t.name LIMIT 1000`, append([]any{partyType}, args...)...)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	out := []Party{}
	for rows.Next() {
		var p Party
		var active int
		if err := rows.Scan(&p.ID, &p.Name, &p.Phone, &p.Address, &p.Note, &active, &p.CreatedAt, &p.Balance); err != nil {
			writeAppErr(w, err)
			return
		}
		p.Active = active == 1
		p.Balance = round2(p.Balance)
		out = append(out, p)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) saveParty(w http.ResponseWriter, r *http.Request, table, kind string) {
	var in struct {
		ID      int64  `json:"id"`
		Name    string `json:"name"`
		Phone   string `json:"phone"`
		Address string `json:"address"`
		Note    string `json:"note"`
		Active  *bool  `json:"active"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		writeAppErr(w, badReq("نام الزامی است"))
		return
	}
	active := 1
	if in.Active != nil && !*in.Active {
		active = 0
	}
	if in.ID > 0 {
		_, err := a.db.Exec(`UPDATE `+table+` SET name=?, phone=?, address=?, note=?, active=? WHERE id=?`,
			in.Name, in.Phone, in.Address, in.Note, active, in.ID)
		if err != nil {
			writeAppErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": in.ID})
		return
	}
	res, err := a.db.Exec(`INSERT INTO `+table+`(name,phone,address,note,active,created_at) VALUES(?,?,?,?,1,?)`,
		in.Name, in.Phone, in.Address, in.Note, time.Now().Unix())
	if err != nil {
		writeAppErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

// handlePartyStatement returns ledger rows and related cheques/installments for a party.
func (a *App) handlePartyStatement(w http.ResponseWriter, r *http.Request, table, kind string) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var p Party
	var active int
	if err := a.db.QueryRow(`SELECT id, name, COALESCE(phone,''), COALESCE(address,''), COALESCE(note,''), active, created_at FROM `+table+` WHERE id=?`, id).
		Scan(&p.ID, &p.Name, &p.Phone, &p.Address, &p.Note, &active, &p.CreatedAt); err != nil {
		writeAppErr(w, notFound("رکورد پیدا نشد"))
		return
	}
	p.Active = active == 1
	type ledgerRow struct {
		ID          int64   `json:"id"`
		Date        string  `json:"date"`
		RefType     string  `json:"ref_type"`
		RefID       int64   `json:"ref_id"`
		Debit       float64 `json:"debit"`
		Credit      float64 `json:"credit"`
		Description string  `json:"description"`
		Balance     float64 `json:"balance"`
	}
	rows, err := a.db.Query(`SELECT id, date, COALESCE(ref_type,''), COALESCE(ref_id,0), debit, credit, COALESCE(description,'') FROM party_ledger WHERE party_type=? AND party_id=? ORDER BY date ASC, id ASC`, kind, id)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	ledger := []ledgerRow{}
	var bal float64
	for rows.Next() {
		var x ledgerRow
		if err := rows.Scan(&x.ID, &x.Date, &x.RefType, &x.RefID, &x.Debit, &x.Credit, &x.Description); err != nil {
			writeAppErr(w, err)
			return
		}
		if kind == "customer" {
			bal += x.Debit - x.Credit
		} else {
			bal += x.Credit - x.Debit
		}
		x.Balance = round2(bal)
		ledger = append(ledger, x)
	}
	p.Balance = round2(bal)

	// cheques
	cheques := []map[string]any{}
	crows, err := a.db.Query(`SELECT id, number, COALESCE(bank,''), due_date, amount, direction, status, COALESCE(note,'') FROM cheques WHERE party_type=? AND party_id=? ORDER BY due_date DESC, id DESC`, kind, id)
	if err == nil {
		for crows.Next() {
			var cid int64
			var number, bank, due, direction, status, note string
			var amount float64
			if crows.Scan(&cid, &number, &bank, &due, &amount, &direction, &status, &note) == nil {
				cheques = append(cheques, map[string]any{"id": cid, "number": number, "bank": bank, "due_date": due, "amount": amount, "direction": direction, "status": status, "note": note})
			}
		}
		crows.Close()
	}
	// payments
	payments := []map[string]any{}
	prows, err := a.db.Query(`SELECT id, date, kind, amount, method, COALESCE(description,'') FROM payments WHERE party_type=? AND party_id=? ORDER BY date DESC, id DESC LIMIT 200`, kind, id)
	if err == nil {
		for prows.Next() {
			var pid int64
			var date, ptype, method, desc string
			var amount float64
			if prows.Scan(&pid, &date, &ptype, &amount, &method, &desc) == nil {
				payments = append(payments, map[string]any{"id": pid, "date": date, "kind": ptype, "amount": amount, "method": method, "description": desc})
			}
		}
		prows.Close()
	}
	// installments (customers)
	installments := []Installment{}
	if kind == "customer" {
		irows, err := a.db.Query(`SELECT x.id, x.customer_id, COALESCE(x.sale_id,0), COALESCE(s.number,''), COALESCE(c.name,''), x.due_date, x.amount, x.paid_amount, x.status, COALESCE(x.note,'')
			FROM installments x LEFT JOIN sales s ON s.id=x.sale_id LEFT JOIN customers c ON c.id=x.customer_id
			WHERE x.customer_id=? ORDER BY x.due_date ASC, x.id ASC`, id)
		if err == nil {
			for irows.Next() {
				var x Installment
				if irows.Scan(&x.ID, &x.CustomerID, &x.SaleID, &x.Number, &x.Customer, &x.DueDate, &x.Amount, &x.PaidAmount, &x.Status, &x.Note) == nil {
					installments = append(installments, x)
				}
			}
			irows.Close()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"party": p, "ledger": ledger, "cheques": cheques, "payments": payments, "installments": installments})
}

func (a *App) handleDeleteParty(w http.ResponseWriter, r *http.Request, table, kind string) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var used int
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM party_ledger WHERE party_type=? AND party_id=?`, kind, id).Scan(&used)
	var cheques int
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM cheques WHERE party_type=? AND party_id=?`, kind, id).Scan(&cheques)
	if used > 0 || cheques > 0 {
		writeAppErr(w, badReq("این رکورد گردش مالی دارد و حذف نمی‌شود؛ آن را غیرفعال کنید"))
		return
	}
	_, _ = a.db.Exec(`DELETE FROM `+table+` WHERE id=?`, id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- payments & cheques ----

type PaymentInput struct {
	Date        string  `json:"date"`
	Kind        string  `json:"kind"`       // receipt (from customer) | payment (to supplier)
	PartyType   string  `json:"party_type"` // customer | supplier
	PartyID     int64   `json:"party_id"`
	Amount      float64 `json:"amount"`
	Method      string  `json:"method"` // cash | card | cheque
	Description string  `json:"description"`
	SaleID      int64   `json:"sale_id"`
	ChequeNo    string  `json:"cheque_number"`
	ChequeBank  string  `json:"cheque_bank"`
	ChequeDue   string  `json:"cheque_due_date"`
	InstallmentID int64 `json:"installment_id"`
}

func (a *App) createPayment(tx *sql.Tx, in PaymentInput, userID, shiftID int64) (int64, int64, error) {
	if in.Kind != "receipt" && in.Kind != "payment" {
		return 0, 0, badReq("نوع پرداخت نامعتبر است")
	}
	if in.PartyType == "" {
		if in.Kind == "receipt" {
			in.PartyType = "customer"
		} else {
			in.PartyType = "supplier"
		}
	}
	if (in.Kind == "receipt" && in.PartyType != "customer") || (in.Kind == "payment" && in.PartyType != "supplier") {
		return 0, 0, badReq("نوع طرف حساب با نوع پرداخت هم‌خوانی ندارد")
	}
	if in.Amount <= 0 {
		return 0, 0, badReq("مبلغ باید بزرگ‌تر از صفر باشد")
	}
	date := in.Date
	if date == "" {
		date = TodayJalali()
	}
	date, err := NormalizeJalali(date)
	if err != nil {
		return 0, 0, badReq("تاریخ پرداخت نامعتبر است")
	}
	table := "customers"
	if in.PartyType == "supplier" {
		table = "suppliers"
	}
	if in.PartyID <= 0 {
		return 0, 0, badReq("طرف حساب را انتخاب کنید")
	}
	var partyName string
	if err := tx.QueryRow(`SELECT name FROM `+table+` WHERE id=?`, in.PartyID).Scan(&partyName); err != nil {
		return 0, 0, badReq("طرف حساب پیدا نشد")
	}
	method := in.Method
	if method == "" {
		method = "cash"
	}
	if !containsStr([]string{"cash", "card", "cheque"}, method) {
		return 0, 0, badReq("روش پرداخت نامعتبر است")
	}
	amount := round2(in.Amount)
	desc := strings.TrimSpace(in.Description)
	if desc == "" {
		if in.Kind == "receipt" {
			desc = "دریافت از " + partyName
		} else {
			desc = "پرداخت به " + partyName
		}
	}
	num, err := a.nextCounter(tx, "payment")
	if err != nil {
		return 0, 0, err
	}
	_ = num
	var shiftArg any
	if shiftID > 0 {
		shiftArg = shiftID
	}
	res, err := tx.Exec(`INSERT INTO payments(date,kind,party_type,party_id,amount,method,sale_id,description,user_id,shift_id,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		date, in.Kind, in.PartyType, in.PartyID, amount, method, nullID(in.SaleID), desc, nullID(userID), shiftArg, time.Now().Unix())
	if err != nil {
		return 0, 0, err
	}
	payID, _ := res.LastInsertId()

	cashAcc, err := a.mapAccount(tx, "cash")
	if err != nil {
		return 0, 0, err
	}
	bankAcc, err := a.mapAccount(tx, "bank")
	if err != nil {
		return 0, 0, err
	}
	arAcc, err := a.mapAccount(tx, "ar")
	if err != nil {
		return 0, 0, err
	}
	apAcc, err := a.mapAccount(tx, "ap")
	if err != nil {
		return 0, 0, err
	}
	chqRecv, err := a.mapAccount(tx, "cheque_receivable")
	if err != nil {
		return 0, 0, err
	}
	chqPay, err := a.mapAccount(tx, "cheque_payable")
	if err != nil {
		return 0, 0, err
	}

	var chequeID int64
	var lines []JLine
	if in.Kind == "receipt" {
		if method == "cheque" {
			if strings.TrimSpace(in.ChequeNo) == "" {
				return 0, 0, badReq("شماره چک را وارد کنید")
			}
			due := in.ChequeDue
			if due == "" {
				due = date
			}
			due, err = NormalizeJalali(due)
			if err != nil {
				return 0, 0, badReq("تاریخ سررسید چک نامعتبر است")
			}
			cres, err := tx.Exec(`INSERT INTO cheques(number, bank, due_date, amount, party_type, party_id, direction, status, note, payment_id, created_at) VALUES(?,?,?,?,?,?,'received','pending',?,?,?)`,
				strings.TrimSpace(in.ChequeNo), strings.TrimSpace(in.ChequeBank), due, amount, in.PartyType, in.PartyID, desc, payID, time.Now().Unix())
			if err != nil {
				return 0, 0, err
			}
			chequeID, _ = cres.LastInsertId()
			_, _ = tx.Exec(`UPDATE payments SET cheque_id=? WHERE id=?`, chequeID, payID)
			lines = []JLine{
				{AccountID: chqRecv, Debit: amount, Description: "چک دریافتنی " + desc},
				{AccountID: arAcc, Credit: amount, Description: desc},
			}
		} else {
			acc := cashAcc
			if method == "card" {
				acc = bankAcc
			}
			lines = []JLine{
				{AccountID: acc, Debit: amount, Description: desc},
				{AccountID: arAcc, Credit: amount, Description: desc},
			}
		}
		if err := a.addPartyLedger(tx, "customer", in.PartyID, date, "payment", payID, 0, amount, desc); err != nil {
			return 0, 0, err
		}
	} else {
		if method == "cheque" {
			if strings.TrimSpace(in.ChequeNo) == "" {
				return 0, 0, badReq("شماره چک را وارد کنید")
			}
			due := in.ChequeDue
			if due == "" {
				due = date
			}
			due, err = NormalizeJalali(due)
			if err != nil {
				return 0, 0, badReq("تاریخ سررسید چک نامعتبر است")
			}
			cres, err := tx.Exec(`INSERT INTO cheques(number, bank, due_date, amount, party_type, party_id, direction, status, note, payment_id, created_at) VALUES(?,?,?,?,?,?,'issued','pending',?,?,?)`,
				strings.TrimSpace(in.ChequeNo), strings.TrimSpace(in.ChequeBank), due, amount, in.PartyType, in.PartyID, desc, payID, time.Now().Unix())
			if err != nil {
				return 0, 0, err
			}
			chequeID, _ = cres.LastInsertId()
			_, _ = tx.Exec(`UPDATE payments SET cheque_id=? WHERE id=?`, chequeID, payID)
			lines = []JLine{
				{AccountID: apAcc, Debit: amount, Description: desc},
				{AccountID: chqPay, Credit: amount, Description: "چک پرداختنی " + desc},
			}
		} else {
			acc := cashAcc
			if method == "card" {
				acc = bankAcc
			}
			lines = []JLine{
				{AccountID: apAcc, Debit: amount, Description: desc},
				{AccountID: acc, Credit: amount, Description: desc},
			}
		}
		if err := a.addPartyLedger(tx, "supplier", in.PartyID, date, "payment", payID, amount, 0, desc); err != nil {
			return 0, 0, err
		}
	}
	refType := "payment"
	if _, err := a.postJournal(tx, date, desc, refType, payID, "payment", userID, lines); err != nil {
		return 0, 0, err
	}
	return payID, chequeID, nil
}

func (a *App) handleCreatePayment(w http.ResponseWriter, r *http.Request) {
	var in PaymentInput
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	user := userFromCtx(r)
	var shiftID int64
	_ = a.db.QueryRow(`SELECT id FROM shifts WHERE user_id=? AND status='open' ORDER BY id DESC LIMIT 1`, user.ID).Scan(&shiftID)
	var payID, chequeID int64
	err := a.withTx(func(tx *sql.Tx) error {
		pid, cid, err := a.createPayment(tx, in, user.ID, shiftID)
		payID, chequeID = pid, cid
		return err
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(user.ID, "create_payment", "payment", payID, in.Kind)
	writeJSON(w, http.StatusCreated, map[string]any{"id": payID, "cheque_id": chequeID})
}

func (a *App) handleListPayments(w http.ResponseWriter, r *http.Request) {
	kind := qStr(r, "kind")
	partyType := qStr(r, "party_type")
	partyID := qInt(r, "party_id", 0)
	rows, err := a.db.Query(`SELECT p.id, p.date, p.kind, p.party_type, p.party_id, CASE WHEN p.party_type='customer' THEN COALESCE(c.name,'') ELSE COALESCE(s.name,'') END,
		p.amount, p.method, COALESCE(p.description,''), COALESCE(p.cheque_id,0), COALESCE(u.full_name,'')
		FROM payments p LEFT JOIN customers c ON c.id=p.party_id AND p.party_type='customer' LEFT JOIN suppliers s ON s.id=p.party_id AND p.party_type='supplier' LEFT JOIN users u ON u.id=p.user_id
		WHERE (?='' OR p.kind=?) AND (?='' OR p.party_type=?) AND (?=0 OR p.party_id=?)
		ORDER BY p.date DESC, p.id DESC LIMIT 500`, kind, kind, partyType, partyType, partyID, partyID)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		ID          int64   `json:"id"`
		Date        string  `json:"date"`
		Kind        string  `json:"kind"`
		PartyType   string  `json:"party_type"`
		PartyID     int64   `json:"party_id"`
		PartyName   string  `json:"party_name"`
		Amount      float64 `json:"amount"`
		Method      string  `json:"method"`
		Description string  `json:"description"`
		ChequeID    int64   `json:"cheque_id"`
		UserName    string  `json:"user_name"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.ID, &x.Date, &x.Kind, &x.PartyType, &x.PartyID, &x.PartyName, &x.Amount, &x.Method, &x.Description, &x.ChequeID, &x.UserName); err != nil {
			writeAppErr(w, err)
			return
		}
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleListCheques(w http.ResponseWriter, r *http.Request) {
	status := qStr(r, "status")
	direction := qStr(r, "direction")
	partyID := qInt(r, "party_id", 0)
	from, to := qStr(r, "from"), qStr(r, "to")
	rows, err := a.db.Query(`SELECT ch.id, ch.number, COALESCE(ch.bank,''), ch.due_date, ch.amount, ch.party_type, COALESCE(ch.party_id,0),
		CASE WHEN ch.party_type='customer' THEN COALESCE(c.name,'') ELSE COALESCE(s.name,'') END, ch.direction, ch.status, COALESCE(ch.note,''), COALESCE(ch.payment_id,0)
		FROM cheques ch LEFT JOIN customers c ON c.id=ch.party_id AND ch.party_type='customer' LEFT JOIN suppliers s ON s.id=ch.party_id AND ch.party_type='supplier'
		WHERE (?='' OR ch.status=?) AND (?='' OR ch.direction=?) AND (?=0 OR ch.party_id=?) AND (?='' OR ch.due_date>=?) AND (?='' OR ch.due_date<=?)
		ORDER BY ch.due_date ASC, ch.id DESC LIMIT 500`, status, status, direction, direction, partyID, partyID, from, from, to, to)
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
		PartyType string  `json:"party_type"`
		PartyID   int64   `json:"party_id"`
		PartyName string  `json:"party_name"`
		Direction string  `json:"direction"`
		Status    string  `json:"status"`
		Note      string  `json:"note"`
		PaymentID int64   `json:"payment_id"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.ID, &x.Number, &x.Bank, &x.DueDate, &x.Amount, &x.PartyType, &x.PartyID, &x.PartyName, &x.Direction, &x.Status, &x.Note, &x.PaymentID); err != nil {
			writeAppErr(w, err)
			return
		}
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleSettleCheque(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	action := r.PathValue("action") // cash | bounce
	if action != "cash" && action != "bounce" {
		writeAppErr(w, badReq("عملیات نامعتبر است"))
		return
	}
	user := userFromCtx(r)
	err = a.withTx(func(tx *sql.Tx) error {
		var number, bank, dueDate, partyType, direction, status string
		var amount float64
		var partyID int64
		if err := tx.QueryRow(`SELECT number, COALESCE(bank,''), due_date, amount, party_type, COALESCE(party_id,0), direction, status FROM cheques WHERE id=?`, id).
			Scan(&number, &bank, &dueDate, &amount, &partyType, &partyID, &direction, &status); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return notFound("چک پیدا نشد")
			}
			return err
		}
		if status != "pending" {
			return badReq("این چک قبلاً تعیین وضعیت شده است")
		}
		today := TodayJalali()
		_ = dueDate
		cashAcc, err := a.mapAccount(tx, "cash")
		if err != nil {
			return err
		}
		bankAcc, err := a.mapAccount(tx, "bank")
		if err != nil {
			return err
		}
		arAcc, err := a.mapAccount(tx, "ar")
		if err != nil {
			return err
		}
		apAcc, err := a.mapAccount(tx, "ap")
		if err != nil {
			return err
		}
		chqRecv, err := a.mapAccount(tx, "cheque_receivable")
		if err != nil {
			return err
		}
		chqPay, err := a.mapAccount(tx, "cheque_payable")
		if err != nil {
			return err
		}
		_ = cashAcc
		if direction == "received" {
			if action == "cash" {
				if _, err := a.postJournal(tx, today, "وصول چک شماره "+number+" ("+bank+")", "cheque", id, "cheque", user.ID, []JLine{
					{AccountID: bankAcc, Debit: amount, Description: "وصول چک " + number},
					{AccountID: chqRecv, Credit: amount, Description: "وصول چک " + number},
				}); err != nil {
					return err
				}
			} else {
				if _, err := a.postJournal(tx, today, "برگشت چک شماره "+number+" ("+bank+")", "cheque", id, "cheque", user.ID, []JLine{
					{AccountID: arAcc, Debit: amount, Description: "برگشت چک " + number},
					{AccountID: chqRecv, Credit: amount, Description: "برگشت چک " + number},
				}); err != nil {
					return err
				}
				if err := a.addPartyLedger(tx, partyType, partyID, today, "cheque_bounce", id, amount, 0, "برگشت چک شماره "+number); err != nil {
					return err
				}
			}
		} else { // issued
			if action == "cash" {
				if _, err := a.postJournal(tx, today, "پرداخت چک شماره "+number+" ("+bank+")", "cheque", id, "cheque", user.ID, []JLine{
					{AccountID: chqPay, Debit: amount, Description: "پرداخت چک " + number},
					{AccountID: bankAcc, Credit: amount, Description: "پرداخت چک " + number},
				}); err != nil {
					return err
				}
			} else {
				if _, err := a.postJournal(tx, today, "برگشت چک پرداختنی شماره "+number, "cheque", id, "cheque", user.ID, []JLine{
					{AccountID: chqPay, Debit: amount, Description: "چک برگشتی " + number},
					{AccountID: apAcc, Credit: amount, Description: "چک برگشتی " + number},
				}); err != nil {
					return err
				}
				if err := a.addPartyLedger(tx, partyType, partyID, today, "cheque_bounce", id, 0, amount, "برگشت چک شماره "+number); err != nil {
					return err
				}
			}
		}
		newStatus := "cashed"
		if action == "bounce" {
			newStatus = "bounced"
		}
		_, err = tx.Exec(`UPDATE cheques SET status=?, settled_at=? WHERE id=?`, newStatus, time.Now().Unix(), id)
		return err
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(user.ID, "cheque_"+action, "cheque", id, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- installments ----

func (a *App) handleListInstallments(w http.ResponseWriter, r *http.Request) {
	customerID := qInt(r, "customer_id", 0)
	status := qStr(r, "status")
	dueBefore := qStr(r, "due_before")
	rows, err := a.db.Query(`SELECT x.id, x.customer_id, COALESCE(x.sale_id,0), COALESCE(s.number,''), COALESCE(c.name,''), x.due_date, x.amount, x.paid_amount, x.status, COALESCE(x.note,'')
		FROM installments x LEFT JOIN sales s ON s.id=x.sale_id LEFT JOIN customers c ON c.id=x.customer_id
		WHERE (?=0 OR x.customer_id=?) AND (?='' OR x.status=?) AND (?='' OR x.due_date<=?)
		ORDER BY x.due_date ASC, x.id ASC LIMIT 1000`, customerID, customerID, status, status, dueBefore, dueBefore)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	out := []Installment{}
	for rows.Next() {
		var x Installment
		if err := rows.Scan(&x.ID, &x.CustomerID, &x.SaleID, &x.Number, &x.Customer, &x.DueDate, &x.Amount, &x.PaidAmount, &x.Status, &x.Note); err != nil {
			writeAppErr(w, err)
			return
		}
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handlePayInstallment(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var in PaymentInput
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	user := userFromCtx(r)
	var shiftID int64
	_ = a.db.QueryRow(`SELECT id FROM shifts WHERE user_id=? AND status='open' ORDER BY id DESC LIMIT 1`, user.ID).Scan(&shiftID)
	err = a.withTx(func(tx *sql.Tx) error {
		var customerID, saleID int64
		var amount, paid float64
		var dueDate, status string
		if err := tx.QueryRow(`SELECT customer_id, COALESCE(sale_id,0), amount, paid_amount, due_date, status FROM installments WHERE id=?`, id).
			Scan(&customerID, &saleID, &amount, &paid, &dueDate, &status); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return notFound("قسط پیدا نشد")
			}
			return err
		}
		if status == "paid" {
			return badReq("این قسط قبلاً تسویه شده است")
		}
		remaining := round2(amount - paid)
		pay := round2(in.Amount)
		if pay <= 0 || pay > remaining+0.01 {
			return badReq("مبلغ پرداخت باید بین صفر و مانده قسط باشد")
		}
		in.Kind = "receipt"
		in.PartyType = "customer"
		in.PartyID = customerID
		in.Amount = pay
		in.SaleID = saleID
		if in.Description == "" {
			in.Description = "پرداخت قسط سررسید " + dueDate
		}
		if _, _, err := a.createPayment(tx, in, user.ID, shiftID); err != nil {
			return err
		}
		newPaid := round2(paid + pay)
		newStatus := "partial"
		if newPaid >= amount-0.01 {
			newStatus = "paid"
			newPaid = amount
		}
		_, err := tx.Exec(`UPDATE installments SET paid_amount=?, status=? WHERE id=?`, newPaid, newStatus, id)
		return err
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
