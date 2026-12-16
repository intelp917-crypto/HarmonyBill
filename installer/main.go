// hb-installer serves the offline graphical installer UI on the live ISO.
package main

import (
	"bufio"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed installer.html
var assets embed.FS

const (
	version  = "1.0.0"
	logFile  = "/run/hb-installer.log"
	scriptIn = "/usr/local/bin/hb-install.sh"
	scriptUp = "/usr/local/bin/hb-update.sh"
)

type job struct {
	mu       sync.Mutex
	running  bool
	done     bool
	error    string
	percent  int
	step     string
	output   []string
	finished time.Time
}

var current = &job{}

func (j *job) addLine(line string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return
	}
	switch {
	case strings.HasPrefix(line, "PROGRESS "):
		parts := strings.SplitN(strings.TrimPrefix(line, "PROGRESS "), " ", 2)
		if n, err := strconv.Atoi(parts[0]); err == nil {
			j.percent = n
		}
		if len(parts) > 1 {
			j.step = parts[1]
		}
	case strings.HasPrefix(line, "DONE"):
		j.done = true
		j.percent = 100
		j.step = "پایان"
		j.finished = time.Now()
	case strings.HasPrefix(line, "ERROR "):
		j.error = strings.TrimPrefix(line, "ERROR ")
		j.done = true
		j.finished = time.Now()
		j.output = append(j.output, line)
	default:
		j.output = append(j.output, line)
		if len(j.output) > 200 {
			j.output = j.output[len(j.output)-200:]
		}
	}
}

func (j *job) snapshot() map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	tail := j.output
	if len(tail) > 14 {
		tail = tail[len(tail)-14:]
	}
	return map[string]any{
		"running": j.running, "done": j.done, "error": j.error, "percent": j.percent,
		"step": j.step, "log": strings.Join(tail, "\n"), "finished": j.finished.Unix(),
	}
}

func (j *job) start(script string, args ...string) error {
	j.mu.Lock()
	if j.running {
		j.mu.Unlock()
		return fmt.Errorf("عملیات دیگری در حال اجراست")
	}
	j.running, j.done, j.error, j.percent, j.step, j.output, j.finished = true, false, "", 2, "آماده‌سازی…", nil, time.Time{}
	j.mu.Unlock()

	_ = os.Remove(logFile)
	f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		j.mu.Lock()
		j.running, j.error, j.done = false, "امکان ایجاد فایل گزارش نیست", true
		j.mu.Unlock()
		return err
	}
	cmd := exec.Command(script, args...)
	cmd.Stdout, cmd.Stderr = f, f
	cmd.Env = append(os.Environ(), "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	if err := cmd.Start(); err != nil {
		f.Close()
		j.mu.Lock()
		j.running, j.error, j.done = false, "اجرای اسکریپت نصب ناموفق بود", true
		j.mu.Unlock()
		return err
	}
	go func() {
		defer f.Close()
		var off int64
		ticker := time.NewTicker(350 * time.Millisecond)
		defer ticker.Stop()
		drained := make(chan error, 1)
		go func() { drained <- cmd.Wait() }()
		readNew := func() {
			rd, err := os.Open(logFile)
			if err != nil {
				return
			}
			defer rd.Close()
			if _, err := rd.Seek(off, 0); err != nil {
				return
			}
			sc := bufio.NewScanner(rd)
			sc.Buffer(make([]byte, 64*1024), 1024*1024)
			for sc.Scan() {
				if strings.HasPrefix(sc.Text(), "PROGRESS ") || strings.HasPrefix(sc.Text(), "DONE") || strings.HasPrefix(sc.Text(), "ERROR ") {
					j.addLine(sc.Text())
				} else {
					j.mu.Lock()
					l := sc.Text()
					if len(j.output) == 0 || j.output[len(j.output)-1] != l {
						j.output = append(j.output, l)
						if len(j.output) > 200 {
							j.output = j.output[len(j.output)-200:]
						}
					}
					j.mu.Unlock()
				}
			}
			if pos, _ := rd.Seek(0, 1); pos > off {
				off = pos
			}
		}
		for {
			select {
			case werr := <-drained:
				readNew()
				j.mu.Lock()
				wasDone := j.done
				j.running = false
				j.mu.Unlock()
				if werr != nil && !wasDone {
					j.addLine("ERROR خطای ناشناخته در نصب")
				}
				return
			case <-ticker.C:
				readNew()
			}
		}
	}()
	return nil
}

type diskInfo struct {
	Path      string `json:"path"`
	Size      string `json:"size"`
	SizeBytes uint64 `json:"size_bytes"`
	Model     string `json:"model"`
	Removable bool   `json:"removable"`
}

func listDisks() []diskInfo {
	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return []diskInfo{}
	}
	var out []diskInfo
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "zram") ||
			strings.HasPrefix(name, "sr") || strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "md") || strings.HasPrefix(name, "nbd") {
			continue
		}
		base := filepath.Join("/sys/block", name)
		sectors, _ := os.ReadFile(filepath.Join(base, "size"))
		n, _ := strconv.ParseUint(strings.TrimSpace(string(sectors)), 10, 64)
		bytes := n * 512
		if bytes < 2<<30 { // skip tiny devices (<2GB)
			continue
		}
		modelRaw, _ := os.ReadFile(filepath.Join(base, "device", "model"))
		model := strings.TrimSpace(string(modelRaw))
		if model == "" {
			model = "Disk"
		}
		rem, _ := os.ReadFile(filepath.Join(base, "removable"))
		out = append(out, diskInfo{
			Path: "/dev/" + name, Size: humanGB(bytes), SizeBytes: bytes, Model: model,
			Removable: strings.TrimSpace(string(rem)) == "1",
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func humanGB(b uint64) string {
	gb := float64(b) / (1 << 30)
	if gb >= 100 {
		return fmt.Sprintf("%.0f GB", gb)
	}
	return fmt.Sprintf("%.1f GB", gb)
}

func bootMode() string {
	b, _ := os.ReadFile("/proc/cmdline")
	for _, f := range strings.Fields(string(b)) {
		if f == "hb.mode=update" {
			return "update"
		}
	}
	return "install"
}

func hasUpdateTarget() bool {
	b, _ := os.ReadFile("/proc/cmdline")
	if strings.Contains(string(b), "hb.no-update") {
		return false
	}
	// any non-removable disk with hb-sys partition
	for _, d := range listDisks() {
		if d.Removable {
			continue
		}
		m, _ := filepath.Glob(d.Path + "*")
		for _, p := range m {
			if p == d.Path {
				continue
			}
			if label, _ := exec.Command("blkid", "-s", "LABEL", "-o", "value", p).Output(); strings.TrimSpace(string(label)) == "hb-sys" {
				return true
			}
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()
	os.MkdirAll("/run", 0o755)
	log.Printf("hb-installer %s on %s", version, *addr)

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		data, _ := assets.ReadFile("installer.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})
	http.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{
			"version": version, "disks": listDisks(), "mode": bootMode(), "update_available": hasUpdateTarget(),
			"uefi": func() bool { _, err := os.Stat("/sys/firmware/efi"); return err == nil }(),
		})
	})
	http.HandleFunc("/api/progress", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, current.snapshot())
	})
	http.HandleFunc("/api/install", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "method"})
			return
		}
		var in struct{ Disk string `json:"disk"` }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]any{"error": "درخواست نامعتبر"})
			return
		}
		if !strings.HasPrefix(in.Disk, "/dev/") || filepath.Clean(in.Disk) != in.Disk || strings.Contains(strings.TrimPrefix(in.Disk, "/dev/"), "/") || strings.Contains(in.Disk, "..") {
			writeJSON(w, 400, map[string]any{"error": "دیسک نامعتبر است"})
			return
		}
		if _, err := os.Stat(in.Disk); err != nil {
			writeJSON(w, 400, map[string]any{"error": "دیسک پیدا نشد"})
			return
		}
		if err := current.start(scriptIn, in.Disk); err != nil {
			writeJSON(w, 409, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	http.HandleFunc("/api/update", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "method"})
			return
		}
		if !hasUpdateTarget() {
			writeJSON(w, 400, map[string]any{"error": "نصب قبلی HarmonyBill پیدا نشد"})
			return
		}
		if err := current.start(scriptUp); err != nil {
			writeJSON(w, 409, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	http.HandleFunc("/api/power", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "method"})
			return
		}
		var in struct{ Action string `json:"action"` }
		_ = json.NewDecoder(r.Body).Decode(&in)
		cmd := "poweroff"
		if in.Action == "reboot" {
			cmd = "reboot"
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		go func() {
			time.Sleep(1500 * time.Millisecond)
			_ = exec.Command("sh", "-c", "sync; systemctl "+cmd+" || "+cmd+" -f").Run()
		}()
	})
	log.Fatal(http.ListenAndServe(*addr, nil))
}
