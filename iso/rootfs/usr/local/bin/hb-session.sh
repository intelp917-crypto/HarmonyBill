#!/bin/bash
# X session: minimal window manager + Chromium in kiosk (fullscreen) mode.
URL="${1:-http://127.0.0.1:8080/}"
export LANG=fa_IR.UTF-8
export LC_ALL=C.UTF-8

/usr/bin/xsetroot -solid "#1f4d3b" >/dev/null 2>&1 || true

# Keyboard layouts: Persian (default) + English, switched with Shift+Alt.
if command -v setxkbmap >/dev/null 2>&1; then
  setxkbmap -layout ir,us -option grp:alt_shift_toggle -option grp_led:scroll >/dev/null 2>&1 || true
fi

if [ -x /usr/bin/openbox-session ]; then
  /usr/bin/openbox-session >/dev/null 2>&1 &
else
  /usr/bin/openbox >/dev/null 2>&1 &
fi
sleep 0.5

CHROME_FLAGS=(
  --kiosk
  --no-first-run
  --no-default-browser-check
  --disable-infobars
  --disable-translate
  --disable-features=Translate,MediaRouter,OptimizationHints,InterestFeedContentSuggestions
  --disable-sync
  --disable-background-networking
  --disable-component-update
  --disable-dev-shm-usage
  --disable-session-crashed-bubble
  --password-store=basic
  --renderer-process-limit=1
  --check-for-update-interval=31536000
  --disk-cache-dir=/tmp/hb-chrome-cache
  --user-data-dir=/tmp/hb-chrome
  --noerrdialogs
  --no-sandbox
  "$URL"
)
exec /usr/bin/chromium "${CHROME_FLAGS[@]}"
