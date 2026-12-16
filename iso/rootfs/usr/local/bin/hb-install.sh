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
rm -f "$T/etc/machine-id"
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

# BIOS bootloader (always installed: core.img goes to the bios_grub partition)
chroot "$T" grub-install --target=i386-pc --recheck --no-floppy "$DISK" || echo "WARN: BIOS grub-install failed"
# UEFI bootloader
if [ -d /sys/firmware/efi ]; then
  chroot "$T" grub-install --target=x86_64-efi --efi-directory=/boot/efi --bootloader-id=HarmonyBill --recheck \
    || chroot "$T" grub-install --target=x86_64-efi --efi-directory=/boot/efi --bootloader-id=HarmonyBill --no-nvram --removable \
    || echo "WARN: UEFI grub-install failed"
else
  chroot "$T" grub-install --target=x86_64-efi --efi-directory=/boot/efi --bootloader-id=HarmonyBill --no-nvram --removable \
    || echo "WARN: UEFI fallback grub-install failed"
fi
chroot "$T" grub-mkconfig -o /boot/grub/grub.cfg >/dev/null 2>&1 || echo "WARN: grub-mkconfig failed"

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
