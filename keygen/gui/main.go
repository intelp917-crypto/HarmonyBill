// hbkeygen-gui: a small local GUI for issuing and checking HarmonyBill offline license keys.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

//go:embed ui.html
var assets embed.FS

type payload struct {
	V    int      `json:"v"`
	Plan string   `json:"plan"`
	Name string   `json:"name"`
	Exp  string   `json:"exp"`
	H    []string `json:"h"`
	Iat  int64    `json:"iat"`
}

var expRe = regexp.MustCompile(`^\d{4}/\d{2}/\d{2}$`)

func exeDir() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	return "."
}

// keysDir picks the first existing keys folder: ./keys, <exe>/keys, <exe>/../keys.
func keysDir() string {
	exe := exeDir()
	var cands []string
	if wd, err := os.Getwd(); err == nil {
		cands = append(cands, filepath.Join(wd, "keys"))
	}
	cands = append(cands, filepath.Join(exe, "keys"), filepath.Join(exe, "..", "keys"))
	for _, c := range cands {
		if _, err := os.Stat(filepath.Join(c, "private.key")); err == nil {
			return c
		}
	}
	if wd, err := os.Getwd(); err == nil {
		return filepath.Join(wd, "keys")
	}
	return filepath.Join(exe, "keys")
}

func loadPrivateKey(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("فایل کلید خصوصی خوانده نشد: %s", path)
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("فایل کلید خصوصی معتبر نیست")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func loadPublicKey(path string) (ed25519.PublicKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("فایل کلید عمومی خوانده نشد: %s", path)
	}
	raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("فایل کلید عمومی معتبر نیست")
	}
	return ed25519.PublicKey(raw), nil
}

func parseDeviceCode(code string) ([]string, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	parts := strings.FieldsFunc(code, func(r rune) bool { return r == '-' || r == ' ' || r == ',' })
	if len(parts) != 3 {
		return nil, errors.New("کد دستگاه باید سه بخش ۸ کاراکتری باشد؛ مثل EFZXFDPA-KTA32UZH-4DZF64KV")
	}
	for _, p := range parts {
		if len(p) != 8 {
			return nil, errors.New("هر بخش کد دستگاه باید ۸ کاراکتر باشد")
		}
		for _, c := range p {
			if !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7') {
				return nil, errors.New("کد دستگاه کاراکتر غیرمجاز دارد؛ آن را از صفحه «تنظیمات ← کد نصب» دوباره کپی کنید")
			}
		}
	}
	return parts, nil
}

func makeLicense(privPath, code, plan, name, exp string) (string, *payload, error) {
	if plan != "pro" && plan != "enterprise" {
		return "", nil, errors.New("پلن باید pro یا enterprise باشد")
	}
	exp = strings.TrimSpace(exp)
	if exp != "" {
		if !expRe.MatchString(exp) {
			return "", nil, errors.New("تاریخ انقضا باید به شکل 1406/12/29 باشد")
		}
		if _, err := time.Parse("2006/01/02", exp); err != nil {
			return "", nil, errors.New("تاریخ انقضا معتبر نیست")
		}
	}
	h, err := parseDeviceCode(code)
	if err != nil {
		return "", nil, err
	}
	priv, err := loadPrivateKey(privPath)
	if err != nil {
		return "", nil, err
	}
	p := payload{V: 1, Plan: plan, Name: strings.TrimSpace(name), Exp: exp, H: h, Iat: time.Now().Unix()}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", nil, err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(raw)
	sig := ed25519.Sign(priv, []byte(payloadB64))
	return "HB1." + payloadB64 + "." + base64.RawURLEncoding.EncodeToString(sig), &p, nil
}

func inspectLicense(pubPath, key string) (*payload, error) {
	key = strings.TrimSpace(key)
	parts := strings.Split(key, ".")
	if len(parts) != 3 || parts[0] != "HB1" {
		return nil, errors.New("قالب کد نصب درست نیست (باید با HB1. شروع شود و سه بخش داشته باشد)")
	}
	pub, err := loadPublicKey(pubPath)
	if err != nil {
		return nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(pub, []byte(parts[1]), sig) {
		return nil, errors.New("امضای این کد با کلید عمومی فعلی معتبر نیست")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("محتوای کد نصب خوانده نشد")
	}
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, errors.New("محتوای کد نصب معتبر نیست")
	}
	return &p, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func errJSON(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

func main() {
	addr := flag.String("addr", "127.0.0.1:18999", "listen address")
	noOpen := flag.Bool("no-open", false, "do not open the browser")
	flag.Parse()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		data, _ := assets.ReadFile("ui.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})

	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		dir := keysDir()
		privPath, pubPath := filepath.Join(dir, "private.key"), filepath.Join(dir, "public.key")
		st := map[string]any{"keys_dir": dir, "private_path": privPath, "public_path": pubPath}
		if _, err := os.Stat(privPath); err == nil {
			_, e2 := loadPrivateKey(privPath)
			st["has_private"] = e2 == nil
		} else {
			st["has_private"] = false
		}
		if pub, err := loadPublicKey(pubPath); err == nil {
			st["has_public"] = true
			st["public_hex"] = hex.EncodeToString(pub)
		} else {
			st["has_public"] = false
		}
		writeJSON(w, 200, st)
	})

	mux.HandleFunc("/api/init", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "method"})
			return
		}
		var in struct {
			Force bool `json:"force"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		dir := keysDir()
		privPath, pubPath := filepath.Join(dir, "private.key"), filepath.Join(dir, "public.key")
		if !in.Force {
			if _, err := os.Stat(privPath); err == nil {
				errJSON(w, 409, "جفت‌کلید از قبل وجود دارد. برای ساخت جفت‌کلید جدید باید تأیید کنید؛ توجه: کدهای نصب قبلی باطل می‌شوند.")
				return
			}
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			errJSON(w, 500, "ساخت پوشه کلیدها ناموفق بود")
			return
		}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			errJSON(w, 500, "تولید جفت‌کلید ناموفق بود")
			return
		}
		if err := os.WriteFile(privPath, []byte(hex.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
			errJSON(w, 500, "ذخیره کلید خصوصی ناموفق بود")
			return
		}
		if err := os.WriteFile(pubPath, []byte(hex.EncodeToString(pub)+"\n"), 0o644); err != nil {
			errJSON(w, 500, "ذخیره کلید عمومی ناموفق بود")
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "public_hex": hex.EncodeToString(pub), "private_path": privPath})
	})

	mux.HandleFunc("/api/issue", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "method"})
			return
		}
		var in struct {
			Code string `json:"code"`
			Plan string `json:"plan"`
			Name string `json:"name"`
			Exp  string `json:"exp"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			errJSON(w, 400, "درخواست نامعتبر است")
			return
		}
		key, p, err := makeLicense(filepath.Join(keysDir(), "private.key"), in.Code, in.Plan, in.Name, in.Exp)
		if err != nil {
			errJSON(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"key": key, "payload": p})
	})

	mux.HandleFunc("/api/inspect", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "method"})
			return
		}
		var in struct {
			License string `json:"license"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			errJSON(w, 400, "درخواست نامعتبر است")
			return
		}
		p, err := inspectLicense(filepath.Join(keysDir(), "public.key"), in.License)
		if err != nil {
			errJSON(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"payload": p})
	})

	srv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	url := "http://" + *addr + "/"
	if !*noOpen {
		go func() {
			time.Sleep(500 * time.Millisecond)
			openBrowser(url)
		}()
	}
	log.Printf("hbkeygen-gui listening on %s", url)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func openBrowser(url string) {
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		_ = exec.Command("open", url).Start()
	default:
		_ = exec.Command("xdg-open", url).Start()
	}
}
