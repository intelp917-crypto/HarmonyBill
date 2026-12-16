package app

import (
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// PublicKeyHex is the Ed25519 public key (hex) embedded at build time.
// It is replaced by the build script from keys/public.key.
//
//go:embed public_key.txt
var embeddedPublicKey string

const freeMonthlyInvoiceLimit = 50

type licensePayload struct {
	V    int       `json:"v"`
	Plan string    `json:"plan"`
	Name string    `json:"name"`
	Exp  string    `json:"exp"`
	H    [3]string `json:"h"`
	Iat  int64     `json:"iat"`
}

type LicenseStatus struct {
	Plan      string `json:"plan"`
	PlanLabel string `json:"plan_label"`
	Name      string `json:"name"`
	Exp       string `json:"exp"`
	DeviceCode string `json:"device_code"`
	Used      int64  `json:"used"`
	Limit     int64  `json:"limit"`
	Remaining int64  `json:"remaining"`
	ReadOnly  bool   `json:"read_only"`
	Reason    string `json:"reason"`
	ReasonCode string `json:"reason_code"`
	HasKey    bool   `json:"has_key"`
	Today     string `json:"today"`
}

func planLabel(plan string) string {
	switch plan {
	case "pro":
		return "حرفه‌ای"
	case "enterprise":
		return "فروشگاهی"
	default:
		return "رایگان"
	}
}

func publicKey() (ed25519.PublicKey, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(embeddedPublicKey))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errf(http.StatusInternalServerError, "NO_PUBLIC_KEY", "کلید عمومی برنامه تنظیم نشده است")
	}
	return ed25519.PublicKey(raw), nil
}

func shortHash(v string) string {
	sum := sha256.Sum256([]byte("hb-hw-v1|" + v))
	enc := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:5])
	return enc
}

func readTrimmed(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// hardwareComponents returns 3 stable identifiers: board, disk, mac.
func hardwareComponents() [3]string {
	if ov := strings.TrimSpace(os.Getenv("HARMONY_HW")); ov != "" {
		parts := strings.Split(ov, ",")
		var out [3]string
		for i := 0; i < 3 && i < len(parts); i++ {
			out[i] = parts[i]
		}
		for i := 0; i < 3; i++ {
			if out[i] == "" {
				out[i] = "missing-" + string(rune('a'+i))
			}
		}
		return out
	}
	machineID := readTrimmed("/etc/machine-id")
	if machineID == "" {
		machineID = readTrimmed("/var/lib/dbus/machine-id")
	}
	board := readTrimmed("/sys/class/dmi/id/product_uuid")
	if board == "" {
		board = readTrimmed("/sys/class/dmi/id/board_serial")
	}
	if board == "" {
		board = readTrimmed("/sys/firmware/devicetree/base/serial-number")
	}
	if board == "" {
		board = "board-fallback-" + machineID
	}
	disk := ""
	if entries, err := os.ReadDir("/sys/block"); err == nil {
		var names []string
		for _, e := range entries {
			n := e.Name()
			if strings.HasPrefix(n, "loop") || strings.HasPrefix(n, "ram") || strings.HasPrefix(n, "zram") || strings.HasPrefix(n, "sr") {
				continue
			}
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			cands := []string{
				filepath.Join("/sys/block", n, "device", "serial"),
				filepath.Join("/sys/block", n, "serial"),
				filepath.Join("/sys/block", n, "device", "wwid"),
			}
			if n == "nvme0n1" {
				cands = append(cands, "/sys/class/dmi/id/product_uuid")
			}
			for _, c := range cands {
				if v := readTrimmed(c); v != "" {
					disk = n + "-" + v
					break
				}
			}
			if disk != "" {
				break
			}
		}
	}
	if disk == "" {
		disk = "disk-fallback-" + machineID
	}
	mac := ""
	if entries, err := os.ReadDir("/sys/class/net"); err == nil {
		var names []string
		for _, e := range entries {
			if e.Name() != "lo" {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, n := range names {
			v := readTrimmed(filepath.Join("/sys/class/net", n, "address"))
			if v != "" && v != "00:00:00:00:00:00" {
				mac = v
				break
			}
		}
	}
	if mac == "" {
		mac = "mac-fallback-" + machineID
	}
	return [3]string{board, disk, mac}
}

func (a *App) deviceCodes() [3]string {
	comp := hardwareComponents()
	return [3]string{shortHash(comp[0]), shortHash(comp[1]), shortHash(comp[2])}
}

func (a *App) deviceCode() string {
	c := a.deviceCodes()
	return c[0] + "-" + c[1] + "-" + c[2]
}

func verifyLicenseKey(key string) (*licensePayload, error) {
	key = strings.TrimSpace(key)
	key = strings.ReplaceAll(key, "\n", "")
	key = strings.ReplaceAll(key, "\r", "")
	key = strings.ReplaceAll(key, " ", "")
	if !strings.HasPrefix(key, "HB1.") {
		return nil, errf(http.StatusBadRequest, "BAD_KEY", "کلید نصب نامعتبر است")
	}
	parts := strings.Split(key, ".")
	if len(parts) != 3 {
		return nil, errf(http.StatusBadRequest, "BAD_KEY", "کلید نصب نامعتبر است")
	}
	payloadRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errf(http.StatusBadRequest, "BAD_KEY", "کلید نصب نامعتبر است")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, errf(http.StatusBadRequest, "BAD_KEY", "کلید نصب نامعتبر است")
	}
	pub, err := publicKey()
	if err != nil {
		return nil, err
	}
	if !ed25519.Verify(pub, []byte(parts[1]), sig) {
		return nil, errf(http.StatusBadRequest, "BAD_SIGNATURE", "امضای کلید نصب معتبر نیست")
	}
	var p licensePayload
	if err := json.Unmarshal(payloadRaw, &p); err != nil || p.V != 1 {
		return nil, errf(http.StatusBadRequest, "BAD_KEY", "کلید نصب نامعتبر است")
	}
	if p.Plan != "pro" && p.Plan != "enterprise" {
		return nil, errf(http.StatusBadRequest, "BAD_KEY", "پلن کلید نصب نامعتبر است")
	}
	if p.Exp != "" {
		if _, err := NormalizeJalali(p.Exp); err != nil {
			return nil, errf(http.StatusBadRequest, "BAD_KEY", "تاریخ انقضای کلید نامعتبر است")
		}
	}
	return &p, nil
}

// evaluateLicense returns the current license state (pure, no DB writes).
func (a *App) evaluateLicense() LicenseStatus {
	st := LicenseStatus{Today: TodayJalali(), DeviceCode: a.deviceCode()}
	key := strings.TrimSpace(a.getSetting("license_key"))
	plan := "free"
	exp := ""
	name := ""
	reasonCode := ""
	reason := ""

	if key != "" {
		st.HasKey = true
		p, err := verifyLicenseKey(key)
		if err != nil {
			reasonCode = "BAD_KEY"
			reason = "کلید نصب ذخیره‌شده معتبر نیست. لطفاً کلید را دوباره وارد کنید."
		} else {
			codes := a.deviceCodes()
			match := 0
			for i := 0; i < 3; i++ {
				if p.H[i] != "" && p.H[i] == codes[i] {
					match++
				}
			}
			if match < 2 {
				reasonCode = "HW_MISMATCH"
				reason = "کلید نصب با این دستگاه هماهنگ نیست (بیش از یک قطعه سخت‌افزار عوض شده است)."
			} else if p.Exp != "" && p.Exp < st.Today {
				reasonCode = "EXPIRED"
				reason = "اعتبار کلید نصب در تاریخ " + p.Exp + " پایان یافته است."
			} else {
				plan = p.Plan
				exp = p.Exp
				name = p.Name
			}
		}
	}

	month := JalaliMonth(st.Today)
	var used int64
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM sales WHERE doc_type='invoice' AND status='confirmed' AND substr(date,1,7)=?`, month).Scan(&used)
	st.Used = used
	st.Limit = freeMonthlyInvoiceLimit
	st.Plan = plan
	st.PlanLabel = planLabel(plan)
	st.Name = name
	st.Exp = exp

	if plan == "free" {
		if used >= freeMonthlyInvoiceLimit {
			st.ReadOnly = true
			if reasonCode == "" {
				reasonCode = "FREE_LIMIT"
				reason = "سقف ۵۰ فاکتور در ماه برای پلن رایگان پر شده است. برنامه تا اول ماه بعد فقط‌خواندنی است."
			} else {
				reason = reason + " سقف ۵۰ فاکتور ماهانه پلن رایگان هم پر شده و برنامه تا اول ماه بعد فقط‌خواندنی است."
			}
		}
		if used < freeMonthlyInvoiceLimit {
			st.Remaining = freeMonthlyInvoiceLimit - used
		} else {
			st.Remaining = 0
		}
	}
	st.ReasonCode = reasonCode
	st.Reason = reason
	return st
}

func (a *App) isReadOnly() (bool, string) {
	st := a.evaluateLicense()
	return st.ReadOnly, st.Reason
}

// proOnly blocks features that are not part of the free plan (payroll / attendance).
func (a *App) proOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if st := a.evaluateLicense(); st.Plan == "free" {
			writeErr(w, http.StatusForbidden, "PLAN_REQUIRED", "ماژول حقوق و دستمزد در پلن رایگان فعال نیست. برای فعال‌سازی، کد نصب پولی را از بخش تنظیمات وارد کنید.")
			return
		}
		h(w, r)
	}
}

func (a *App) handleLicenseStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.evaluateLicense())
}

func (a *App) handleLicenseActivate(w http.ResponseWriter, r *http.Request) {
	if !a.isSetupDone() {
		writeAppErr(w, errf(http.StatusConflict, "NOT_SETUP", "ابتدا برنامه را راه‌اندازی کنید"))
		return
	}
	var in struct {
		Key string `json:"key"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	p, err := verifyLicenseKey(in.Key)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	codes := a.deviceCodes()
	match := 0
	for i := 0; i < 3; i++ {
		if p.H[i] != "" && p.H[i] == codes[i] {
			match++
		}
	}
	if match < 2 {
		writeErr(w, http.StatusBadRequest, "HW_MISMATCH", "این کلید برای دستگاه دیگری صادر شده است. کد دستگاه: "+a.deviceCode())
		return
	}
	if p.Exp != "" && p.Exp < TodayJalali() {
		writeErr(w, http.StatusBadRequest, "EXPIRED", "اعتبار این کلید به پایان رسیده است")
		return
	}
	key := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(in.Key), "\n", ""), "\r", "")
	key = strings.ReplaceAll(key, " ", "")
	if err := a.setSetting("license_key", key); err != nil {
		writeAppErr(w, err)
		return
	}
	_ = a.setSetting("license_plan", p.Plan)
	_ = a.setSetting("license_exp", p.Exp)
	_ = a.setSetting("license_name", p.Name)
	_ = a.setSetting("license_hwid", a.deviceCode())
	a.audit(0, "license_activate", "license", 0, p.Plan+" / "+p.Name)
	writeJSON(w, http.StatusOK, a.evaluateLicense())
}

// handleLicenseRemove removes the license key (admin only). Used for testing and resetting.
func (a *App) handleLicenseRemove(w http.ResponseWriter, r *http.Request) {
	if err := a.withTx(func(tx *sql.Tx) error {
		return a.setSettingTx(tx, "license_key", "")
	}); err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(userFromCtx(r).ID, "license_remove", "license", 0, "")
	writeJSON(w, http.StatusOK, a.evaluateLicense())
}

func licenseExpiryUnix(exp string) int64 {
	if exp == "" {
		return 0
	}
	jy, jm, jd, err := ParseJalali(exp)
	if err != nil {
		return 0
	}
	gy, gm, gd, err := JalaliToGregorian(jy, jm, jd)
	if err != nil {
		return 0
	}
	return time.Date(gy, time.Month(gm), gd, 23, 59, 59, 0, time.Local).Unix()
}
