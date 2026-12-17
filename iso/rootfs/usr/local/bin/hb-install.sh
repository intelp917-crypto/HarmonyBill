#!/bin/bash
# HarmonyBill disk installer/updater. Runs as root on the live ISO.
# Usage:
#   hb-install.sh <disk>     fresh install (WIPES the whole disk)
#   hb-install.sh --update   update system files, keep the data partition untouched

LOG=/run/hb-installer.log
exec >>"$LOG" 2>&1

T=/target
SQ=""
DISK=""
MODE="install"

prog() { echo "PROGRESS $1 $2"; }
say() { echo "[hb-install] $*"; }
fail() { echo "ERROR $1"; say "FATAL: $1"; exit 1; }

find_squashfs() {
  for c in /run/live/medium/live/filesystem.squashfs /lib/live/mount/medium/live/filesystem.squashfs /run/live/medium/LiveOS/filesystem.squashfs; do
    [ -f "$c" ] && { SQ="$c"; return 0; }
  done
  SQ=$(find / -maxdepth 6 -name filesystem.squashfs 2>/dev/null | head -1)
  [ -n "$SQ" ]
}

disk_of_partition() {
  local p="$1"
  case "$p" in
    /dev/nvme*|/dev/mmcblk*|/dev/loop*) echo "${p%p[0-9]*}" ;;
    *) echo "${p%[0-9]*}" ;;
  esac
}

if [ "$1" = "--update" ]; then
  MODE="update"
  prog 3 "جستجوی نصب قبلی HarmonyBill"
  SYS_PART=$(blkid -L hb-sys 2>/dev/null | head -1)
  [ -n "$SYS_PART" ] || fail "نصب قبلی HarmonyBill پیدا نشد (پارتیشن hb-sys وجود ندارد)"
  DATA_PART=$(blkid -L hb-data 2>/dev/null | head -1)
  [ -n "$DATA_PART" ] || fail "پارتیشن داده‌های HarmonyBill پیدا نشد"
  DISK=$(disk_of_partition "$SYS_PART")
else
  DISK="$1"
  [ -n "$DISK" ] || fail "دیسک مشخص نشده است"
fi

find_squashfs || fail "فایل سیستم نصب‌کننده پیدا نشد"

if [ "$MODE" = "install" ]; then
  prog 5 "بررسی دیسک $DISK"
  [ -b "$DISK" ] || fail "دیسک $DISK پیدا نشد"
  case "$DISK" in
    *[0-9]) SFX="p" ;;
    *) SFX="" ;;
  esac
  EFI_PART="${DISK}${SFX}2"
  SYS_PART="${DISK}${SFX}3"
  DATA_PART="${DISK}${SFX}4"

  prog 8 "پاک کردن جدول پارتیشن"
  swapoff -a 2>/dev/null || true
  umount -R "$T" 2>/dev/null || true
  lsblk -ln -o NAME "$DISK" | grep -v "^$(basename "$DISK")$" | while read -r n; do umount "/dev/$n" 2>/dev/null || true; done
  sgdisk --zap-all "$DISK" || fail "پاک کردن جدول پارتیشن ناموفق بود"
  sgdisk -n 1:2048:+2M -t 1:ef02 -c 1:bios_grub \
         -n 2:0:+512M -t 2:ef00 -c 2:HBEFI \
         -n 3:0:+6G  -t 3:8300 -c 3:hb-sys \
         -n 4:0:0    -t 4:8300 -c 4:hb-data "$DISK" || fail "ایجاد پارتیشن‌ها ناموفق بود"
  partprobe "$DISK" 2>/dev/null || true
  for i in $(seq 1 20); do [ -b "$SYS_PART" ] && [ -b "$DATA_PART" ] && [ -b "$EFI_PART" ] && break; sleep 0.5; done
  udevadm settle 2>/dev/null || sleep 1
  [ -b "$SYS_PART" ] && [ -b "$DATA_PART" ] && [ -b "$EFI_PART" ] || fail "پارتیشن‌های جدید ساخته نشدند"

  prog 14 "قالب‌بندی پارتیشن‌ها"
  mkfs.vfat -F 32 -n HBEFI "$EFI_PART" >/dev/null || fail "قالب‌بندی پارتیشن EFI ناموفق بود"
  mkfs.ext4 -F -q -L hb-sys "$SYS_PART" || fail "قالب‌بندی پارتیشن سیستم ناموفق بود"
  mkfs.ext4 -F -q -L hb-data "$DATA_PART" || fail "قالب‌بندی پارتیشن داده ناموفق بود"
else
  # derive EFI partition next to the system partition (always partition 2 of our layout)
  PREFIX=$(disk_of_partition "$SYS_PART")
  case "$SYS_PART" in
    /dev/nvme*|/dev/mmcblk*|/dev/loop*) EFI_PART="${PREFIX}p2" ;;
    *) EFI_PART="${PREFIX}2" ;;
  esac
fi

umount -R "$T" 2>/dev/null || true
mkdir -p "$T" || fail "ساخت پوشه نصب ناموفق بود"
mount "$SYS_PART" "$T" || fail "اتصال پارتیشن سیستم ناموفق بود"

prog 22 "کپی کردن سیستم‌عامل روی دیسک (چند دقیقه طول می‌کشد)"
unsquashfs -f -no-xattrs -d "$T" "$SQ" >/dev/null 2>&1 || fail "کپی سیستم‌عامل ناموفق بود"
sync

mkdir -p "$T/boot/efi" "$T/var/lib/harmonybill" "$T/dev" "$T/proc" "$T/sys" "$T/run" || fail "آماده‌سازی پوشه‌ها ناموفق بود"
mount "$EFI_PART" "$T/boot/efi" || echo "WARN: cannot mount EFI partition"
if [ "$MODE" = "install" ]; then
  mount "$DATA_PART" "$T/var/lib/harmonybill" || fail "اتصال پارتیشن داده ناموفق بود"
fi

prog 68 "پیکربندی سیستم"
echo harmonybill > "$T/etc/hostname"
printf '127.0.0.1\tlocalhost\n127.0.1.1\tharmonybill\n' > "$T/etc/hosts"
# systemd refuses to boot when /etc/machine-id is missing and the root filesystem is still
# read-only (the kernel mounts root as ro first). Always generate a fresh machine-id.
mkdir -p "$T/etc"
if [ -s /proc/sys/kernel/random/uuid ]; then
  tr -d '-' < /proc/sys/kernel/random/uuid > "$T/etc/machine-id" || true
else
  echo "$(date +%s)$(date +%N)" | cut -c1-32 > "$T/etc/machine-id" || true
fi
[ -s "$T/etc/machine-id" ] || echo "0123456789abcdef0123456789abcdef" > "$T/etc/machine-id"
chmod 444 "$T/etc/machine-id"
W="$T/etc/systemd/system/multi-user.target.wants"
mkdir -p "$W"
rm -f "$W/hb-live.service"
ln -sf /etc/systemd/system/harmonybill.service "$W/harmonybill.service"
ln -sf /etc/systemd/system/harmonybill-kiosk.service "$W/harmonybill-kiosk.service"
ln -sf /etc/systemd/system/NetworkManager.service "$W/NetworkManager.service"
chmod +x "$T"/usr/local/bin/hb-*.sh "$T"/opt/harmonybill/hb-* 2>/dev/null || true

U3=$(blkid -s UUID -o value "$SYS_PART")
U2=$(blkid -s UUID -o value "$EFI_PART")
U4=$(blkid -s UUID -o value "$DATA_PART")
[ -n "$U3" ] || fail "UUID پارتیشن سیستم خوانده نشد"
{
  echo "# /etc/fstab - HarmonyBill"
  echo "UUID=$U3  /  ext4  errors=remount-ro,noatime  0  1"
  [ -n "$U2" ] && echo "UUID=$U2  /boot/efi  vfat  umask=0077  0  2"
  [ -n "$U4" ] && echo "UUID=$U4  /var/lib/harmonybill  ext4  defaults,noatime  0  2"
} > "$T/etc/fstab"

prog 78 "نصب بوت‌لودر برای BIOS و UEFI"
mount --bind /dev "$T/dev" 2>/dev/null || true
mount --bind /proc "$T/proc" 2>/dev/null || true
mount --bind /sys "$T/sys" 2>/dev/null || true
mount --bind /run "$T/run" 2>/dev/null || true
if [ -d /sys/firmware/efi/efivars ]; then
  mkdir -p "$T/sys/firmware/efi/efivars" 2>/dev/null || true
  mount --bind /sys/firmware/efi/efivars "$T/sys/firmware/efi/efivars" 2>/dev/null || true
fi

# GRUB config: boot the root filesystem by UUID (never by /dev/sdX name, which can change),
# short timeout, no os-prober.
cat > "$T/etc/default/grub" <<'GRUBCFG'
GRUB_DEFAULT=0
GRUB_TIMEOUT=2
GRUB_TIMEOUT_STYLE=menu
GRUB_DISTRIBUTOR="HarmonyBill"
GRUB_CMDLINE_LINUX_DEFAULT="quiet"
GRUB_CMDLINE_LINUX=""
GRUB_DISABLE_LINUX_UUID=false
GRUB_DISABLE_OS_PROBER=true
GRUBCFG
mkdir -p "$T/boot/grub"
chroot "$T" grub-mkconfig -o /boot/grub/grub.cfg >/dev/null 2>&1 || fail "ساخت فایل grub.cfg ناموفق بود"
if ! grep -q "root=UUID=$U3" "$T/boot/grub/grub.cfg"; then
  # grub-probe may not resolve the UUID inside the chroot; write the entry directly.
  mkdir -p "$T/boot/grub"
  cat > "$T/boot/grub/grub.cfg" <<EOF
set default=0
set timeout=2
set timeout_style=menu
menuentry 'HarmonyBill' {
    insmod part_gpt
    insmod ext2
    search --no-floppy --fs-uuid --set=root $U3
    linux /boot/vmlinuz-$(ls "$T/boot" | sed -n 's/^vmlinuz-//p' | head -1) root=UUID=$U3 rw quiet
    initrd /boot/initrd.img-$(ls "$T/boot" | sed -n 's/^initrd.img-//p' | head -1)
}
EOF
fi

# BIOS bootloader (always installed: core.img goes to the bios_grub partition)
BIOS_OK=0; EFI_OK=0
if chroot "$T" grub-install --target=i386-pc --recheck --no-floppy "$DISK"; then BIOS_OK=1; else say "WARN: BIOS grub-install failed"; fi

# UEFI bootloader: signed shim + signed GRUB chain (Secure Boot compatible).
# We copy the Debian signed shim/GRUB files directly to both the removable fallback path
# (\EFI\BOOT\BOOTX64.EFI) and the vendor path (\EFI\HarmonyBill\shimx64.efi), and write a
# small early grub.cfg next to each loader that chainloads the real config from the root
# filesystem by UUID. This works with or without NVRAM entries.
SHIM=/usr/lib/shim/shimx64.efi.signed
SIGNED_GRUB=/usr/lib/grub/x86_64-efi-signed/grubx64.efi.signed
MOK=/usr/lib/shim/mmx64.efi.signed
EARLY_CFG="$T/boot/efi/EFI/BOOT/grub.cfg"
mkdir -p "$T/boot/efi/EFI/BOOT" "$T/boot/efi/EFI/HarmonyBill"
cat > "$EARLY_CFG" <<EOF
search --no-floppy --fs-uuid --set=root $U3
set prefix=(\$root)/boot/grub
configfile (\$root)/boot/grub/grub.cfg
EOF
if [ -f "$SHIM" ] && [ -f "$SIGNED_GRUB" ]; then
  for d in "$T/boot/efi/EFI/BOOT" "$T/boot/efi/EFI/HarmonyBill"; do
    cp -f "$SHIM" "$d/BOOTX64.EFI" || fail "کپی شیم امنیتی EFI ناموفق بود"
    cp -f "$SHIM" "$d/shimx64.efi" || fail "کپی شیم امنیتی EFI ناموفق بود"
    cp -f "$SIGNED_GRUB" "$d/grubx64.efi" || fail "کپی گراب امضاشده ناموفق بود"
    [ -f "$MOK" ] && cp -f "$MOK" "$d/mmx64.efi" 2>/dev/null || true
    cp -f "$EARLY_CFG" "$d/grub.cfg"
  done
  EFI_OK=1
  say "Secure Boot chain installed (signed shim + signed GRUB)"
elif [ -b "$EFI_PART" ]; then
  # Fallback for images built without the signed packages
  if chroot "$T" grub-install --target=x86_64-efi --efi-directory=/boot/efi --bootloader-id=HarmonyBill --removable --no-nvram --recheck; then
    EFI_OK=1
    cp -f "$T/boot/efi/EFI/BOOT/BOOTX64.EFI" "$T/boot/efi/EFI/HarmonyBill/grubx64.efi" 2>/dev/null || true
    cp -f "$EARLY_CFG" "$T/boot/efi/EFI/HarmonyBill/grub.cfg" 2>/dev/null || true
  else
    say "WARN: UEFI grub-install failed"
  fi
fi

# Register a UEFI NVRAM boot entry (BootOrder) when the firmware exposes variables.
if [ "$EFI_OK" = "1" ] && [ -d /sys/firmware/efi/efivars ] && command -v efibootmgr >/dev/null 2>&1; then
  for num in $(efibootmgr 2>/dev/null | sed -n 's/^Boot\([0-9A-Fa-f]\{4\}\)\*\{0,1\} HarmonyBill$/\1/p'); do
    efibootmgr -b "$num" -B >/dev/null 2>&1 || true
  done
  if efibootmgr -c -d "$DISK" -p 2 -L "HarmonyBill" -l '\EFI\HarmonyBill\shimx64.efi' >/dev/null 2>&1; then
    say "UEFI NVRAM boot entry created"
  else
    say "WARN: could not create UEFI NVRAM boot entry; removable path will be used"
  fi
fi
if [ "$BIOS_OK$EFI_OK" = "00" ]; then fail "نصب بوت‌لودر ناموفق بود"; fi
if ! grep -q "root=UUID=$U3" "$T/boot/grub/grub.cfg"; then fail "فایل grub.cfg معتبر نیست"; fi
mkdir -p "$T/boot/efi/EFI/BOOT"
if [ -d /sys/firmware/efi ] && [ ! -f "$T/boot/efi/EFI/BOOT/BOOTX64.EFI" ]; then fail "فایل بوت EFI ساخته نشد"; fi

prog 94 "پاک‌سازی و پایان کار"
sync
umount -R "$T" 2>/dev/null || true
sync

if [ "$MODE" = "update" ]; then
  prog 99 "به‌روزرسانی کامل شد؛ داده‌های فروشگاه دست‌نخورده است"
else
  prog 99 "نصب کامل شد"
fi
echo "DONE"
exit 0
