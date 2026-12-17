package app

import (
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

// Keyboard layout switching for the kiosk (X11).
// Layouts are "ir,us" with Shift+Alt toggling; the UI corner button calls /api/keyboard/toggle.
var (
	kbMu     sync.Mutex
	kbActive = "fa"
	kbOption = "grp:alt_shift_toggle"
)

func kbDisplay() string {
	if d := os.Getenv("DISPLAY"); d != "" {
		return d
	}
	return ":0"
}

func kbAvailable() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if _, err := exec.LookPath("setxkbmap"); err != nil {
		return false
	}
	return true
}

func kbApply(active string) error {
	layout := "ir,us"
	if active == "en" {
		layout = "us,ir"
	}
	cmd := exec.Command("setxkbmap", "-display", kbDisplay(), "-layout", layout, "-option", kbOption)
	cmd.Env = append(os.Environ(), "DISPLAY="+kbDisplay())
	out, err := cmd.CombinedOutput()
	if err != nil {
		return errf(http.StatusInternalServerError, "KEYBOARD", "تغییر زبان صفحه‌کلید ناموفق بود: "+strings.TrimSpace(string(out)))
	}
	return nil
}

// kbToggle switches the active layout. If xdotool exists we simulate the Alt+Shift
// key press so XKB does the switch itself; otherwise we re-apply setxkbmap in the
// other order so the other layout becomes group 1.
func kbToggle() (string, error) {
	kbMu.Lock()
	defer kbMu.Unlock()
	next := "en"
	if kbActive == "en" {
		next = "fa"
	}
	if xd, err := exec.LookPath("xdotool"); err == nil && runtime.GOOS == "linux" {
		cmd := exec.Command(xd, "key", "--clearmodifiers", "alt+shift")
		cmd.Env = append(os.Environ(), "DISPLAY="+kbDisplay())
		if err := cmd.Run(); err != nil {
			if err := kbApply(next); err != nil {
				return kbActive, err
			}
		}
	} else {
		if err := kbApply(next); err != nil {
			return kbActive, err
		}
	}
	kbActive = next
	return kbActive, nil
}

func (a *App) handleKeyboard(w http.ResponseWriter, r *http.Request) {
	kbMu.Lock()
	layout := kbActive
	kbMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"available": kbAvailable(), "layout": layout})
}

func (a *App) handleKeyboardToggle(w http.ResponseWriter, r *http.Request) {
	if !kbAvailable() {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "layout": kbActive})
		return
	}
	layout, err := kbToggle()
	if err != nil {
		writeAppErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "layout": layout})
}
