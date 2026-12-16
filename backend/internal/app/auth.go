package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	FullName string `json:"full_name"`
	Role     string `json:"role"`
	Active   bool   `json:"active"`
}

type ctxKey string

const ctxUser ctxKey = "user"

var validRoles = []string{"admin", "cashier", "warehouse", "accountant"}

func isValidRole(r string) bool { return containsStr(validRoles, r) }

func hashPassword(pw string) (string, error) {
	if len([]rune(pw)) < 6 {
		return "", badReq("رمز عبور باید حداقل ۶ کاراکتر باشد")
	}
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func checkPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

func (a *App) makeToken(u User) string {
	exp := time.Now().Add(14 * time.Hour).Unix()
	payload := fmt.Sprintf("%d:%d:%s", u.ID, exp, u.Role)
	enc := base64.RawURLEncoding.EncodeToString([]byte(payload))
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(enc))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return enc + "." + sig
}

func (a *App) parseToken(token string) (*User, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return nil, errors.New("bad token")
	}
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(parts[0]))
	expected := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || subtle.ConstantTimeCompare(expected, got) != 1 {
		return nil, errors.New("bad signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	fields := strings.Split(string(raw), ":")
	if len(fields) != 3 {
		return nil, errors.New("bad payload")
	}
	uid, _ := strconv.ParseInt(fields[0], 10, 64)
	exp, _ := strconv.ParseInt(fields[1], 10, 64)
	if exp < time.Now().Unix() {
		return nil, errors.New("expired")
	}
	var u User
	var active int
	err = a.db.QueryRow(`SELECT id, username, full_name, role, active FROM users WHERE id=?`, uid).
		Scan(&u.ID, &u.Username, &u.FullName, &u.Role, &active)
	if err != nil {
		return nil, err
	}
	u.Active = active == 1
	if !u.Active {
		return nil, errors.New("inactive")
	}
	return &u, nil
}

func userFromCtx(r *http.Request) *User {
	u, _ := r.Context().Value(ctxUser).(*User)
	return u
}

func (a *App) userFromRequest(r *http.Request) *User {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return nil
	}
	u, err := a.parseToken(strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")))
	if err != nil {
		return nil
	}
	return u
}

// auth wraps a handler with authentication, role check and read-only gate.
func (a *App) auth(h http.HandlerFunc, roles []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := a.userFromRequest(r)
		if u == nil {
			writeErr(w, http.StatusUnauthorized, "UNAUTHENTICATED", "ابتدا وارد حساب کاربری شوید")
			return
		}
		if len(roles) > 0 && !containsStr(roles, u.Role) {
			writeErr(w, http.StatusForbidden, "FORBIDDEN", "برای این کار دسترسی ندارید")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if ro, reason := a.isReadOnly(); ro {
				writeErr(w, http.StatusForbidden, "READ_ONLY", reason)
				return
			}
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxUser, u)))
	}
}

// authAlways authenticates and checks role but ignores read-only mode (for recovery actions).
func (a *App) authAlways(h http.HandlerFunc, roles []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := a.userFromRequest(r)
		if u == nil {
			writeErr(w, http.StatusUnauthorized, "UNAUTHENTICATED", "ابتدا وارد حساب کاربری شوید")
			return
		}
		if len(roles) > 0 && !containsStr(roles, u.Role) {
			writeErr(w, http.StatusForbidden, "FORBIDDEN", "برای این کار دسترسی ندارید")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxUser, u)))
	}
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	var u User
	var hash string
	var active int
	err := a.db.QueryRow(`SELECT id, username, full_name, role, active, password_hash FROM users WHERE username=?`, in.Username).
		Scan(&u.ID, &u.Username, &u.FullName, &u.Role, &active, &hash)
	if err != nil || !checkPassword(hash, in.Password) {
		writeErr(w, http.StatusUnauthorized, "BAD_CREDENTIALS", "نام کاربری یا رمز عبور اشتباه است")
		return
	}
	if active != 1 {
		writeErr(w, http.StatusForbidden, "INACTIVE", "این حساب کاربری غیرفعال است")
		return
	}
	u.Active = true
	token := a.makeToken(u)
	a.audit(u.ID, "login", "user", u.ID, "")
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "user": u})
}

type userInput struct {
	Username string `json:"username"`
	FullName string `json:"full_name"`
	Password string `json:"password"`
	Role     string `json:"role"`
	Active   *bool  `json:"active"`
}

func (a *App) handleListUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(`SELECT id, username, full_name, role, active FROM users ORDER BY id`)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		var active int
		if err := rows.Scan(&u.ID, &u.Username, &u.FullName, &u.Role, &active); err != nil {
			writeAppErr(w, err)
			return
		}
		u.Active = active == 1
		out = append(out, u)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var in userInput
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	in.FullName = strings.TrimSpace(in.FullName)
	if in.Username == "" || in.FullName == "" {
		writeAppErr(w, badReq("نام کاربری و نام کامل الزامی است"))
		return
	}
	if !isValidRole(in.Role) {
		writeAppErr(w, badReq("نقش کاربری نامعتبر است"))
		return
	}
	hash, err := hashPassword(in.Password)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	res, err := a.db.Exec(`INSERT INTO users(username, full_name, password_hash, role, active, created_at) VALUES(?,?,?,?,1,?)`,
		in.Username, in.FullName, hash, in.Role, time.Now().Unix())
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeAppErr(w, errf(http.StatusConflict, "DUPLICATE", "این نام کاربری قبلاً ثبت شده است"))
			return
		}
		writeAppErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	a.audit(userFromCtx(r).ID, "create_user", "user", id, in.Username)
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (a *App) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeAppErr(w, err)
		return
	}
	var in userInput
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	var cur User
	var active int
	if err := a.db.QueryRow(`SELECT id, username, full_name, role, active FROM users WHERE id=?`, id).Scan(&cur.ID, &cur.Username, &cur.FullName, &cur.Role, &active); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAppErr(w, notFound("کاربر پیدا نشد"))
			return
		}
		writeAppErr(w, err)
		return
	}
	if in.FullName == "" {
		in.FullName = cur.FullName
	}
	if in.Role == "" {
		in.Role = cur.Role
	}
	if !isValidRole(in.Role) {
		writeAppErr(w, badReq("نقش کاربری نامعتبر است"))
		return
	}
	newActive := active
	if in.Active != nil {
		if !*in.Active {
			newActive = 0
		} else {
			newActive = 1
		}
	}
	if id == userFromCtx(r).ID && (in.Role != "admin" || newActive == 0) {
		writeAppErr(w, badReq("نمی‌توانید نقش یا وضعیت حساب خودتان را تغییر دهید"))
		return
	}
	// make sure at least one active admin remains
	if cur.Role == "admin" && (in.Role != "admin" || newActive == 0) {
		var admins int
		_ = a.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role='admin' AND active=1 AND id<>?`, id).Scan(&admins)
		if admins == 0 {
			writeAppErr(w, badReq("حداقل یک مدیر فعال باید باقی بماند"))
			return
		}
	}
	if _, err := a.db.Exec(`UPDATE users SET full_name=?, role=?, active=? WHERE id=?`, in.FullName, in.Role, newActive, id); err != nil {
		writeAppErr(w, err)
		return
	}
	if in.Password != "" {
		hash, err := hashPassword(in.Password)
		if err != nil {
			writeAppErr(w, err)
			return
		}
		if _, err := a.db.Exec(`UPDATE users SET password_hash=? WHERE id=?`, hash, id); err != nil {
			writeAppErr(w, err)
			return
		}
	}
	a.audit(userFromCtx(r).ID, "update_user", "user", id, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleVerifyPassword checks the current user's password (or any admin password when admin=true).
func (a *App) handleVerifyPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
		Username string `json:"username"`
		Admin    bool   `json:"admin"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	u := userFromCtx(r)
	query := `SELECT password_hash FROM users WHERE id=?`
	args := []any{u.ID}
	if in.Admin {
		query = `SELECT password_hash FROM users WHERE username=? AND role='admin' AND active=1`
		args = []any{in.Username}
	}
	var hash string
	if err := a.db.QueryRow(query, args...).Scan(&hash); err != nil || !checkPassword(hash, in.Password) {
		writeErr(w, http.StatusForbidden, "BAD_PASSWORD", "رمز عبور اشتباه است")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"setup_done": a.isSetupDone(),
		"shop_name":  a.getSetting("shop_name"),
	})
}

func (a *App) handleSetup(w http.ResponseWriter, r *http.Request) {
	if a.isSetupDone() {
		writeAppErr(w, errf(http.StatusConflict, "ALREADY_SETUP", "برنامه قبلاً راه‌اندازی شده است"))
		return
	}
	var in struct {
		ShopName      string  `json:"shop_name"`
		ShopPhone     string  `json:"shop_phone"`
		ShopAddress   string  `json:"shop_address"`
		FiscalStart   string  `json:"fiscal_start"`
		TaxRate       float64 `json:"tax_rate"`
		AdminUsername string  `json:"admin_username"`
		AdminPassword string  `json:"admin_password"`
		AdminName     string  `json:"admin_name"`
		Industry      string  `json:"industry"`
		WarehouseName string  `json:"warehouse_name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	in.ShopName = strings.TrimSpace(in.ShopName)
	in.AdminUsername = strings.TrimSpace(in.AdminUsername)
	in.AdminName = strings.TrimSpace(in.AdminName)
	if in.ShopName == "" {
		writeAppErr(w, badReq("نام فروشگاه را وارد کنید"))
		return
	}
	if in.AdminUsername == "" || in.AdminName == "" {
		writeAppErr(w, badReq("نام و نام کاربری مدیر را وارد کنید"))
		return
	}
	if in.FiscalStart == "" {
		in.FiscalStart = TodayJalali()[:4] + "/01/01"
	}
	fs, err := NormalizeJalali(in.FiscalStart)
	if err != nil {
		writeAppErr(w, badReq("تاریخ شروع سال مالی نامعتبر است"))
		return
	}
	jy, _, _, _ := ParseJalali(fs)
	fe, _ := NormalizeJalali(fmt.Sprintf("%04d/12/%02d", jy, DaysInJalaliMonth(jy, 12)))
	hash, err := hashPassword(in.AdminPassword)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	err = a.withTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE settings SET value=? WHERE key='setup_done'`, "1"); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE settings SET value=? WHERE key='shop_name'`, in.ShopName); err != nil {
			return err
		}
		_ = a.setSettingTx(tx, "jwt_secret", a.getSetting("jwt_secret"))
		for k, v := range map[string]string{
			"shop_phone": in.ShopPhone, "shop_address": in.ShopAddress,
			"tax_rate": strconv.FormatFloat(in.TaxRate, 'f', -1, 64),
			"fiscal_start": fs, "industry_template": in.Industry,
		} {
			if err := a.setSettingTx(tx, k, v); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`INSERT INTO fiscal_years(title,start_date,end_date,closed) VALUES(?,?,?,0)`,
			"سال مالی "+fs[:4], fs, fe); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO users(username,full_name,password_hash,role,active,created_at) VALUES(?,?,?,?,1,?)`,
			in.AdminUsername, in.AdminName, hash, "admin", time.Now().Unix()); err != nil {
			return err
		}
		if strings.TrimSpace(in.WarehouseName) != "" {
			_, _ = tx.Exec(`UPDATE warehouses SET name=? WHERE is_default=1`, strings.TrimSpace(in.WarehouseName))
		}
		return nil
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(0, "setup", "settings", 0, in.ShopName)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, userFromCtx(r))
}

func parseJSONSetting[T any](s string, out *T) {
	_ = json.Unmarshal([]byte(s), out)
}
