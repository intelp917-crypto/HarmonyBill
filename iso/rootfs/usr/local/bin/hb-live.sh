#!/bin/bash
# Live ISO session: start the installer server and show it fullscreen.
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
mkdir -p /run /tmp /var/log
chmod 1777 /tmp

/opt/harmonybill/hb-installer --addr 127.0.0.1:8080 >/var/log/hb-installer-server.log 2>&1 &
for i in $(seq 1 60); do
  curl -sf http://127.0.0.1:8080/api/state >/dev/null 2>&1 && break
  sleep 0.25
done

if [ -x /usr/bin/startx ]; then
  exec /usr/bin/startx /usr/local/bin/hb-session.sh http://127.0.0.1:8080/ -- :0 -keeptty vt1 -nolisten tcp
fi
# Fallback if X is not available: keep the service alive so the log stays on tty1
echo "HarmonyBill installer: X server not available" >/dev/tty1
sleep infinity
