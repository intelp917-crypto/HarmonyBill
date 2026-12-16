#!/bin/bash
# Installed system: wait for the HarmonyBill backend and start the kiosk UI fullscreen.
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
mkdir -p /tmp /var/log
chmod 1777 /tmp
for i in $(seq 1 240); do
  curl -sf http://127.0.0.1:8080/api/health >/dev/null 2>&1 && break
  sleep 0.5
done

if [ -x /usr/bin/startx ]; then
  exec /usr/bin/startx /usr/local/bin/hb-session.sh http://127.0.0.1:8080/ -- :0 -keeptty vt1 -nolisten tcp
fi
echo "HarmonyBill: X server not available" >/dev/tty1
sleep infinity
