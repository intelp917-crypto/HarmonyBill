package app

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/scrypt"
)

var editableSettings = map[string]string{
	"shop_name": "str", "shop_phone": "str", "shop_address": "text", "logo": "logo",
	"fiscal_start": "jalali", "tax_rate": "percent", "currency": "str",
	"invoice_official_prefix": "prefix", "invoice_unofficial_prefix": "prefix",
	"proforma_prefix": "prefix", "return_prefix": "prefix",
	"purchase_prefix": "prefix", "purchase_return_prefix": "prefix", "transfer_prefix": "prefix",
	"receipt_header": "text", "receipt_footer": "text",
	"printer_thermal_mode": "enum:none,usb,lan", "printer_usb_path": "str", "printer_lan_addr": "str",
	"printer_a4_mode": "enum:none,network,usb", "printer_a4_addr": "str",
	"discount_limit": "percent", "lock_minutes": "int", "require_shift": "bool",
	"allow_negative_stock": "bool", "industry_template": "str",
	"printer_codepage": "int", "printer_qr": "bool",
}

func (a *App) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	m := a.settingsMap()
	delete(m, "jwt_secret")
	delete(m, "license_key")
	delete(m, "license_grace_logged")
	writeJSON(w, http.StatusOK, m)
}

func (a *App) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var in map[string]any
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	updates := map[string]string{}
	for k, v := range in {
		rule, ok := editableSettings[k]
		if !ok {
			continue
		}
		var sv string
		switch {
		case rule == "str" || rule == "text" || rule == "prefix":
			sv = fmt.Sprint(v)
			sv = strings.TrimSpace(sv)
		case strings.HasPrefix(rule, "enum:"):
			sv = fmt.Sprint(v)
			opts := strings.Split(strings.TrimPrefix(rule, "enum:"), ",")
			if !containsStr(opts, sv) {
				writeAppErr(w, badReq("مقدار «"+k+"» نامعتبر است"))
				return
			}
		case rule == "percent":
			f, err := toFloat(v)
			if err != nil || f < 0 || f > 100 {
				writeAppErr(w, badReq("مقدار «"+k+"» باید عددی بین ۰ تا ۱۰۰ باشد"))
				return
			}
			sv = strconv.FormatFloat(f, 'f', -1, 64)
		case rule == "int":
			f, err := toFloat(v)
			if err != nil || f < 0 || f > 100000 {
				writeAppErr(w, badReq("مقدار «"+k+"» نامعتبر است"))
				return
			}
			sv = strconv.FormatInt(int64(f), 10)
		case rule == "bool":
			if b, ok := v.(bool); ok {
				if b {
					sv = "1"
				} else {
					sv = "0"
				}
			} else {
				s := strings.TrimSpace(fmt.Sprint(v))
				if s == "1" || s == "true" {
					sv = "1"
				} else {
					sv = "0"
				}
			}
		case rule == "jalali":
			js, err := NormalizeJalali(fmt.Sprint(v))
			if err != nil {
				writeAppErr(w, badReq("تاریخ شروع سال مالی نامعتبر است"))
				return
			}
			sv = js
		case rule == "logo":
			sv = fmt.Sprint(v)
			if len(sv) > 3_000_000 {
				writeAppErr(w, badReq("حجم لوگو بیش از حد مجاز است"))
				return
			}
			if sv != "" && !strings.HasPrefix(sv, "data:image/") {
				writeAppErr(w, badReq("فرمت لوگو نامعتبر است"))
				return
			}
		}
		updates[k] = sv
	}
	if len(updates) == 0 {
		writeAppErr(w, badReq("هیچ تنظیم معتبری ارسال نشد"))
		return
	}
	err := a.withTx(func(tx *sql.Tx) error {
		for k, v := range updates {
			if err := a.setSettingTx(tx, k, v); err != nil {
				return err
			}
		}
		if fs, ok := updates["fiscal_start"]; ok {
			jy, _, _, _ := ParseJalali(fs)
			fe, _ := NormalizeJalali(fmt.Sprintf("%04d/12/%02d", jy, DaysInJalaliMonth(jy, 12)))
			var cnt int
			_ = tx.QueryRow(`SELECT COUNT(*) FROM fiscal_years WHERE start_date=?`, fs).Scan(&cnt)
			if cnt == 0 {
				if _, err := tx.Exec(`INSERT INTO fiscal_years(title,start_date,end_date,closed) VALUES(?,?,?,0)`, "سال مالی "+fs[:4], fs, fe); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(userFromCtx(r).ID, "update_settings", "settings", 0, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func toFloat(v any) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case int:
		return float64(x), nil
	case string:
		return strconv.ParseFloat(strings.TrimSpace(x), 64)
	default:
		return 0, errors.New("not a number")
	}
}

// ---- USB & system ----

type usbDrive struct {
	Path string   `json:"path"`
	Name string   `json:"name"`
	Free string   `json:"free"`
	Files []string `json:"files"`
}

func (a *App) listUSBDrives() []usbDrive {
	out := []usbDrive{}
	roots := []string{}
	if ov := strings.TrimSpace(os.Getenv("HARMONY_USB_DIR")); ov != "" {
		roots = append(roots, ov)
	} else {
		roots = append(roots, "/media", "/run/media", "/mnt")
	}
	seen := map[string]bool{}
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			p := filepath.Join(root, e.Name())
			// include one level deeper (e.g. /run/media/user/USB)
			sub, err := os.ReadDir(p)
			if err == nil {
				hasSub := false
				for _, s := range sub {
					if s.IsDir() {
						hasSub = true
						sp := filepath.Join(p, s.Name())
						if !seen[sp] {
							seen[sp] = true
							out = append(out, a.describeUSBDir(sp, s.Name()))
						}
					}
				}
				if hasSub {
					continue
				}
			}
			if !seen[p] {
				seen[p] = true
				out = append(out, a.describeUSBDir(p, e.Name()))
			}
		}
	}
	return out
}

func (a *App) describeUSBDir(p, name string) usbDrive {
	d := usbDrive{Path: p, Name: name, Files: []string{}}
	if entries, err := os.ReadDir(p); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".hbb") {
				d.Files = append(d.Files, e.Name())
			}
		}
	}
	return d
}

func (a *App) handleListUSB(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.listUSBDrives())
}

func (a *App) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]any{
		"version": a.Version, "hostname": host, "os": runtime.GOOS, "arch": runtime.GOARCH,
		"started_at": a.startTime.Unix(), "today": TodayJalali(), "device_code": a.deviceCode(),
		"data_dir": a.DataDir,
	})
}

func (a *App) handlePower(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	if action != "shutdown" && action != "reboot" {
		writeAppErr(w, badReq("عملیات نامعتبر است"))
		return
	}
	a.audit(userFromCtx(r).ID, "system_"+action, "system", 0, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "action": action})
	go func() {
		time.Sleep(700 * time.Millisecond)
		if os.Getenv("HARMONY_NO_POWER") == "1" || runtime.GOOS == "windows" {
			return
		}
		cmd := "poweroff"
		if action == "reboot" {
			cmd = "reboot"
		}
		_ = exec.Command("systemctl", cmd).Run()
	}()
}

// ---- backup / restore ----

const backupMagic = "HBBACK1\n"

func (a *App) snapshotDB() ([]byte, error) {
	tmp, err := os.CreateTemp(filepath.Dir(a.DBPath), "hb-snap-*.db")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)
	if _, err := a.db.Exec(`VACUUM INTO ?`, tmpPath); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encryptBackup(plain []byte, password string) ([]byte, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	key, err := scrypt.Key([]byte(password), salt, 32768, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	cipherText := gcm.Seal(nil, nonce, plain, []byte(backupMagic))
	out := make([]byte, 0, len(backupMagic)+len(salt)+len(nonce)+len(cipherText))
	out = append(out, []byte(backupMagic)...)
	out = append(out, salt...)
	out = append(out, nonce...)
	out = append(out, cipherText...)
	return out, nil
}

func decryptBackup(data []byte, password string) ([]byte, error) {
	if !bytes.HasPrefix(data, []byte(backupMagic)) {
		return nil, badReq("فایل پشتیبان نامعتبر است")
	}
	rest := data[len(backupMagic):]
	if len(rest) < 16+12+16 {
		return nil, badReq("فایل پشتیبان نامعتبر است")
	}
	salt := rest[:16]
	nonce := rest[16:28]
	cipherText := rest[28:]
	key, err := scrypt.Key([]byte(password), salt, 32768, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, cipherText, []byte("HBBACK1\n"))
	if err != nil {
		return nil, errf(http.StatusBadRequest, "BAD_BACKUP_PASSWORD", "رمز فایل پشتیبان اشتباه است یا فایل خراب است")
	}
	gz, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return nil, badReq("فایل پشتیبان خراب است")
	}
	defer gz.Close()
	raw, err := io.ReadAll(io.LimitReader(gz, 1<<30))
	if err != nil {
		return nil, badReq("فایل پشتیبان خراب است")
	}
	if !bytes.HasPrefix(raw, []byte("SQLite format 3\x00")) {
		return nil, badReq("محتوای فایل پشتیبان معتبر نیست")
	}
	return raw, nil
}

func (a *App) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
		USB      bool   `json:"usb"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	if len(in.Password) < 4 {
		writeAppErr(w, badReq("رمز فایل پشتیبان باید حداقل ۴ کاراکتر باشد"))
		return
	}
	snap, err := a.snapshotDB()
	if err != nil {
		writeAppErr(w, err)
		return
	}
	enc, err := encryptBackup(snap, in.Password)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	now := time.Now()
	jy, jm, jd := GregorianToJalali(now.Year(), int(now.Month()), now.Day())
	fname := fmt.Sprintf("HarmonyBill-backup-%04d%02d%02d-%02d%02d%02d.hbb", jy, jm, jd, now.Hour(), now.Minute(), now.Second())
	if in.USB {
		drives := a.listUSBDrives()
		if len(drives) == 0 {
			writeAppErr(w, badReq("هیچ حافظه USB متصلی پیدا نشد"))
			return
		}
		target := filepath.Join(drives[0].Path, fname)
		if err := os.WriteFile(target, enc, 0o644); err != nil {
			writeAppErr(w, errf(http.StatusInternalServerError, "USB_WRITE", "نوشتن روی USB ناموفق بود: "+err.Error()))
			return
		}
		a.audit(userFromCtx(r).ID, "backup_usb", "backup", 0, fname)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "filename": fname, "size": len(enc), "usb_path": target})
		return
	}
	a.audit(userFromCtx(r).ID, "backup_download", "backup", 0, fname)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+fname+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(enc)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(enc)
}

func (a *App) restoreFromBytes(raw []byte) error {
	if !bytes.HasPrefix(raw, []byte("SQLite format 3\x00")) {
		return badReq("فایل پشتیبان معتبر نیست")
	}
	if err := a.db.Close(); err != nil {
		return err
	}
	pre := filepath.Join(filepath.Dir(a.DBPath), "harmonybill.pre-restore.db")
	_ = copyFile(a.DBPath, pre)
	_ = os.Remove(a.DBPath + "-wal")
	_ = os.Remove(a.DBPath + "-shm")
	if err := os.WriteFile(a.DBPath, raw, 0o600); err != nil {
		return err
	}
	db, err := openDB(a.DBPath)
	if err != nil {
		return err
	}
	a.db = db
	a.secret = []byte(a.getSetting("jwt_secret"))
	return nil
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o600)
}

func (a *App) handleBackupRestoreUpload(w http.ResponseWriter, r *http.Request) {
	password := r.Header.Get("X-Backup-Password")
	if password == "" {
		password = r.URL.Query().Get("password")
	}
	if password == "" {
		writeAppErr(w, badReq("رمز فایل پشتیبان را وارد کنید"))
		return
	}
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, 600<<20))
	if err != nil {
		writeAppErr(w, badReq("خواندن فایل ناموفق بود"))
		return
	}
	raw, err := decryptBackup(data, password)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	if err := a.restoreFromBytes(raw); err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleBackupRestoreFile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
		Path     string `json:"path"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	if in.Password == "" || in.Path == "" {
		writeAppErr(w, badReq("رمز و مسیر فایل پشتیبان الزامی است"))
		return
	}
	// path must be inside a detected USB drive and a .hbb file
	allowed := false
	clean := filepath.Clean(in.Path)
	for _, d := range a.listUSBDrives() {
		for _, f := range d.Files {
			if filepath.Clean(filepath.Join(d.Path, f)) == clean {
				allowed = true
				break
			}
		}
	}
	if !allowed {
		writeAppErr(w, badReq("فایل انتخاب‌شده در حافظه USB پیدا نشد"))
		return
	}
	data, err := os.ReadFile(clean)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	raw, err := decryptBackup(data, in.Password)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	if err := a.restoreFromBytes(raw); err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
