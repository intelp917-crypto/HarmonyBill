package app

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Employee struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Position   string  `json:"position"`
	Phone      string  `json:"phone"`
	BaseSalary float64 `json:"base_salary"`
	Active     bool    `json:"active"`
}

func (a *App) handleListEmployees(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(`SELECT id, name, COALESCE(position,''), COALESCE(phone,''), base_salary, active FROM employees ORDER BY name`)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	out := []Employee{}
	for rows.Next() {
		var e Employee
		var active int
		if err := rows.Scan(&e.ID, &e.Name, &e.Position, &e.Phone, &e.BaseSalary, &active); err != nil {
			writeAppErr(w, err)
			return
		}
		e.Active = active == 1
		out = append(out, e)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleSaveEmployee(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID         int64   `json:"id"`
		Name       string  `json:"name"`
		Position   string  `json:"position"`
		Phone      string  `json:"phone"`
		BaseSalary float64 `json:"base_salary"`
		Active     *bool   `json:"active"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		writeAppErr(w, badReq("نام کارمند الزامی است"))
		return
	}
	if in.BaseSalary < 0 {
		writeAppErr(w, badReq("حقوق پایه نمی‌تواند منفی باشد"))
		return
	}
	active := 1
	if in.Active != nil && !*in.Active {
		active = 0
	}
	if in.ID > 0 {
		if _, err := a.db.Exec(`UPDATE employees SET name=?, position=?, phone=?, base_salary=?, active=? WHERE id=?`,
			in.Name, in.Position, in.Phone, in.BaseSalary, active, in.ID); err != nil {
			writeAppErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": in.ID})
		return
	}
	res, err := a.db.Exec(`INSERT INTO employees(name,position,phone,base_salary,active,created_at) VALUES(?,?,?,?,1,?)`,
		in.Name, in.Position, in.Phone, in.BaseSalary, time.Now().Unix())
	if err != nil {
		writeAppErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	a.audit(userFromCtx(r).ID, "create_employee", "employee", id, in.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (a *App) handleDeleteEmployee(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var n int
	_ = a.db.QueryRow(`SELECT (SELECT COUNT(*) FROM attendance WHERE employee_id=?) + (SELECT COUNT(*) FROM payrolls WHERE employee_id=?)`, id, id).Scan(&n)
	if n > 0 {
		writeAppErr(w, badReq("این کارمند سابقه حضور یا حقوق دارد و حذف نمی‌شود؛ او را غیرفعال کنید"))
		return
	}
	_, _ = a.db.Exec(`DELETE FROM employees WHERE id=?`, id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- attendance ----

func validYearMonth(s string) bool {
	parts := strings.Split(s, "/")
	if len(parts) != 2 {
		return false
	}
	y, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || y < 1300 || y > 1500 || m < 1 || m > 12 {
		return false
	}
	return true
}

func (a *App) handleListAttendance(w http.ResponseWriter, r *http.Request) {
	employeeID := qInt(r, "employee_id", 0)
	ym := qStr(r, "year_month")
	rows, err := a.db.Query(`SELECT at.id, at.employee_id, e.name, at.date, COALESCE(at.check_in,''), COALESCE(at.check_out,''), at.kind, COALESCE(at.note,'')
		FROM attendance at JOIN employees e ON e.id=at.employee_id
		WHERE (?=0 OR at.employee_id=?) AND (?='' OR substr(at.date,1,7)=?)
		ORDER BY at.date DESC, at.id DESC LIMIT 1000`, employeeID, employeeID, ym, ym)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		ID         int64  `json:"id"`
		EmployeeID int64  `json:"employee_id"`
		Employee   string `json:"employee_name"`
		Date       string `json:"date"`
		CheckIn    string `json:"check_in"`
		CheckOut   string `json:"check_out"`
		Kind       string `json:"kind"`
		Note       string `json:"note"`
		Hours      float64 `json:"hours"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.ID, &x.EmployeeID, &x.Employee, &x.Date, &x.CheckIn, &x.CheckOut, &x.Kind, &x.Note); err != nil {
			writeAppErr(w, err)
			return
		}
		x.Hours = calcHours(x.CheckIn, x.CheckOut)
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, out)
}

func calcHours(in, out string) float64 {
	a, ok1 := parseClock(in)
	b, ok2 := parseClock(out)
	if !ok1 || !ok2 {
		return 0
	}
	diff := b - a
	if diff < 0 {
		diff += 24 * 60
	}
	return round2(float64(diff) / 60)
}

func parseClock(s string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, e1 := strconv.Atoi(parts[0])
	m, e2 := strconv.Atoi(parts[1])
	if e1 != nil || e2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func (a *App) handleSaveAttendance(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID         int64  `json:"id"`
		EmployeeID int64  `json:"employee_id"`
		Date       string `json:"date"`
		CheckIn    string `json:"check_in"`
		CheckOut   string `json:"check_out"`
		Kind       string `json:"kind"`
		Note       string `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	if in.EmployeeID <= 0 {
		writeAppErr(w, badReq("کارمند را انتخاب کنید"))
		return
	}
	var n int
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM employees WHERE id=?`, in.EmployeeID).Scan(&n)
	if n == 0 {
		writeAppErr(w, badReq("کارمند پیدا نشد"))
		return
	}
	date, err := NormalizeJalali(in.Date)
	if err != nil {
		writeAppErr(w, badReq("تاریخ نامعتبر است"))
		return
	}
	kind := in.Kind
	if kind == "" {
		kind = "work"
	}
	if !containsStr([]string{"work", "leave", "rest"}, kind) {
		writeAppErr(w, badReq("نوع حضور نامعتبر است"))
		return
	}
	in.CheckIn = strings.TrimSpace(in.CheckIn)
	in.CheckOut = strings.TrimSpace(in.CheckOut)
	if kind == "work" {
		if _, ok := parseClock(in.CheckIn); !ok {
			writeAppErr(w, badReq("ساعت ورود را به شکل HH:MM وارد کنید"))
			return
		}
		if _, ok := parseClock(in.CheckOut); !ok {
			writeAppErr(w, badReq("ساعت خروج را به شکل HH:MM وارد کنید"))
			return
		}
	}
	if in.ID > 0 {
		_, err = a.db.Exec(`UPDATE attendance SET employee_id=?, date=?, check_in=?, check_out=?, kind=?, note=? WHERE id=?`,
			in.EmployeeID, date, nullStr(in.CheckIn), nullStr(in.CheckOut), kind, strings.TrimSpace(in.Note), in.ID)
	} else {
		_, err = a.db.Exec(`INSERT INTO attendance(employee_id, date, check_in, check_out, kind, note) VALUES(?,?,?,?,?,?)
			ON CONFLICT(employee_id, date) DO UPDATE SET check_in=excluded.check_in, check_out=excluded.check_out, kind=excluded.kind, note=excluded.note`,
			in.EmployeeID, date, nullStr(in.CheckIn), nullStr(in.CheckOut), kind, strings.TrimSpace(in.Note))
	}
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleDeleteAttendance(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	_, _ = a.db.Exec(`DELETE FROM attendance WHERE id=?`, id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- payroll ----

type Payroll struct {
	ID         int64   `json:"id"`
	EmployeeID int64   `json:"employee_id"`
	Employee   string  `json:"employee_name"`
	YearMonth  string  `json:"year_month"`
	BaseSalary float64 `json:"base_salary"`
	Additions  float64 `json:"additions"`
	Deductions float64 `json:"deductions"`
	Advance    float64 `json:"advance"`
	Net        float64 `json:"net"`
	Date       string  `json:"date"`
	Note       string  `json:"note"`
}

func (a *App) handleListPayroll(w http.ResponseWriter, r *http.Request) {
	ym := qStr(r, "year_month")
	employeeID := qInt(r, "employee_id", 0)
	rows, err := a.db.Query(`SELECT p.id, p.employee_id, e.name, p.year_month, p.base_salary, p.additions, p.deductions, p.advance, p.net, p.date, COALESCE(p.note,'')
		FROM payrolls p JOIN employees e ON e.id=p.employee_id
		WHERE (?='' OR p.year_month=?) AND (?=0 OR p.employee_id=?) ORDER BY p.year_month DESC, e.name`, ym, ym, employeeID, employeeID)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	out := []Payroll{}
	for rows.Next() {
		var p Payroll
		if err := rows.Scan(&p.ID, &p.EmployeeID, &p.Employee, &p.YearMonth, &p.BaseSalary, &p.Additions, &p.Deductions, &p.Advance, &p.Net, &p.Date, &p.Note); err != nil {
			writeAppErr(w, err)
			return
		}
		out = append(out, p)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleCreatePayroll(w http.ResponseWriter, r *http.Request) {
	var in struct {
		EmployeeID int64   `json:"employee_id"`
		YearMonth  string  `json:"year_month"`
		BaseSalary float64 `json:"base_salary"`
		Additions  float64 `json:"additions"`
		Deductions float64 `json:"deductions"`
		Advance    float64 `json:"advance"`
		Date       string  `json:"date"`
		Note       string  `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	if !validYearMonth(in.YearMonth) {
		writeAppErr(w, badReq("ماه حقوق را به شکل ۱۴۰۴/۰۹ وارد کنید"))
		return
	}
	if in.BaseSalary < 0 || in.Additions < 0 || in.Deductions < 0 || in.Advance < 0 {
		writeAppErr(w, badReq("مبالغ نمی‌توانند منفی باشند"))
		return
	}
	date := in.Date
	if date == "" {
		date = TodayJalali()
	}
	date, err := NormalizeJalali(date)
	if err != nil {
		writeAppErr(w, badReq("تاریخ پرداخت نامعتبر است"))
		return
	}
	net := round2(in.BaseSalary + in.Additions - in.Deductions - in.Advance)
	if net < 0 {
		writeAppErr(w, badReq("جمع کسورات و مساعده بیشتر از حقوق است"))
		return
	}
	user := userFromCtx(r)
	var pid int64
	err = a.withTx(func(tx *sql.Tx) error {
		var ename string
		if err := tx.QueryRow(`SELECT name FROM employees WHERE id=?`, in.EmployeeID).Scan(&ename); err != nil {
			return badReq("کارمند را انتخاب کنید")
		}
		res, err := tx.Exec(`INSERT INTO payrolls(employee_id, year_month, base_salary, additions, deductions, advance, net, date, note, created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			in.EmployeeID, in.YearMonth, in.BaseSalary, in.Additions, in.Deductions, in.Advance, net, date, strings.TrimSpace(in.Note), time.Now().Unix())
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return errf(http.StatusConflict, "DUPLICATE", "برای این کارمند در این ماه قبلاً حقوق ثبت شده است")
			}
			return err
		}
		pid, _ = res.LastInsertId()
		expAcc, err := a.mapAccount(tx, "payroll_expense")
		if err != nil {
			return err
		}
		cashAcc, err := a.mapAccount(tx, "cash")
		if err != nil {
			return err
		}
		salPay, err := a.mapAccount(tx, "salary_payable")
		if err != nil {
			return err
		}
		advAcc, err := a.mapAccount(tx, "advance_employee")
		if err != nil {
			return err
		}
		totalExp := round2(in.BaseSalary + in.Additions)
		if _, err := a.postJournal(tx, date, "حقوق ماه "+in.YearMonth+" — "+ename, "payroll", pid, "payroll", user.ID, []JLine{
			{AccountID: expAcc, Debit: totalExp, Description: "هزینه حقوق " + ename},
			{AccountID: cashAcc, Credit: net, Description: "پرداخت حقوق " + ename},
			{AccountID: salPay, Credit: round2(in.Deductions), Description: "کسورات حقوق " + ename},
			{AccountID: advAcc, Credit: round2(in.Advance), Description: "تسویه مساعده " + ename},
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(user.ID, "create_payroll", "payroll", pid, in.YearMonth)
	writeJSON(w, http.StatusCreated, map[string]any{"id": pid})
}

func (a *App) handleDeletePayroll(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	user := userFromCtx(r)
	err = a.withTx(func(tx *sql.Tx) error {
		var ym string
		if err := tx.QueryRow(`SELECT year_month FROM payrolls WHERE id=?`, id).Scan(&ym); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return notFound("رکورد حقوق پیدا نشد")
			}
			return err
		}
		if err := a.postReverse(tx, "payroll", id, TodayJalali(), "ابطال حقوق ماه "+ym, "payroll_void", user.ID); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM payrolls WHERE id=?`, id)
		return err
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
