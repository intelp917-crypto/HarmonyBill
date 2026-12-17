# syntax=docker/dockerfile:1
# Builds the HarmonyBill installable live ISO (BIOS + UEFI).
# Output: /out/harmonybill.iso (mount host iso/out to /out)

# ---------- 1) frontend ----------
FROM node:22-bookworm-slim AS fe
WORKDIR /src
COPY frontend/package*.json ./
RUN (npm ci --no-audit --no-fund || npm install --no-audit --no-fund)
COPY frontend/ ./
RUN npm run build

# ---------- 2) backend binary (Rust, SQLite embedded via rusqlite) ----------
FROM rust:1-bookworm AS be
WORKDIR /src
COPY backend/Cargo.toml backend/Cargo.lock backend/build.rs backend/schema.sql ./
COPY backend/src ./src
COPY --from=fe /src/dist ./web/dist
RUN cargo build --release \
 && mkdir -p /out \
 && cp target/release/harmonybill /out/harmonybill

# ---------- 2b) keygen + live installer tools ----------
FROM debian:bookworm-slim AS tools
ARG GO_VERSION=1.23.5
ENV PATH=/usr/local/go/bin:$PATH \
    GOPROXY=https://mirrors.aliyun.com/goproxy/,direct \
    GOSUMDB=off GOTOOLCHAIN=local GOFLAGS=-mod=mod
RUN sed -i 's|deb.debian.org|mirrors.aliyun.com|g' /etc/apt/sources.list.d/debian.sources \
 && apt-get update && apt-get install -y --no-install-recommends ca-certificates curl \
 && rm -rf /var/lib/apt/lists/* \
 && curl -fsSL --retry 4 --retry-delay 2 "https://mirrors.aliyun.com/golang/go${GO_VERSION}.linux-amd64.tar.gz" -o /tmp/go.tgz \
 && tar -C /usr/local -xzf /tmp/go.tgz && rm /tmp/go.tgz

WORKDIR /src-keygen
COPY keygen/go.mod ./
COPY keygen/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /out/hbkeygen .

WORKDIR /src-installer
COPY installer/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /out/hb-installer .

# ---------- 3) live root filesystem + ISO ----------
FROM debian:bookworm-slim AS iso
ENV DEBIAN_FRONTEND=noninteractive
RUN sed -i 's|deb.debian.org|mirrors.aliyun.com|g' /etc/apt/sources.list.d/debian.sources \
 && apt-get update && apt-get install -y --no-install-recommends \
      live-boot live-boot-initramfs-tools initramfs-tools linux-image-amd64 \
      squashfs-tools xorriso grub-pc-bin grub-efi-amd64-bin grub-efi-amd64-signed shim-signed grub2-common mtools \
      efibootmgr dosfstools e2fsprogs gdisk parted rsync \
      ca-certificates curl procps pciutils usbutils iproute2 iputils-ping tzdata zram-tools network-manager \
      xserver-xorg-core xserver-xorg xinit x11-xserver-utils x11-xkb-utils xdotool xinput openbox \
      xserver-xorg-input-libinput \
      xserver-xorg-video-intel xserver-xorg-video-amdgpu xserver-xorg-video-nouveau xserver-xorg-video-fbdev xserver-xorg-video-vesa \
      chromium fonts-dejavu-core \
      cups cups-client cups-bsd printer-driver-all \
 && rm -rf /var/lib/apt/lists/* /var/cache/apt/*

# application binaries + installer backend
COPY --from=be /out/ /opt/harmonybill/
COPY --from=tools /out/ /opt/harmonybill/
# kiosk / installer scripts, systemd units, chromium policy, zram config
COPY iso/rootfs/ /

RUN chmod +x /usr/local/bin/hb-*.sh /opt/harmonybill/hb-* \
 && mkdir -p /etc/systemd/system/multi-user.target.wants /boot/efi /var/lib/harmonybill /iso/live /iso/boot/grub /export \
 && ln -sf /etc/systemd/system/hb-live.service /etc/systemd/system/multi-user.target.wants/hb-live.service \
 && ln -sf /etc/systemd/system/NetworkManager.service /etc/systemd/system/multi-user.target.wants/NetworkManager.service \
 && echo "HarmonyBill offline appliance - do not edit" > /etc/hb-image

# kernel + initramfs with live-boot hooks
RUN update-initramfs -c -k all \
 && cp /boot/vmlinuz-* /iso/live/vmlinuz \
 && cp /boot/initrd.img-* /iso/live/initrd.img

COPY iso/grub.cfg /iso/boot/grub/grub.cfg

# squashfs of the live root filesystem (excludes runtime/build paths)
RUN rsync -a \
      --exclude /proc --exclude /sys --exclude /dev --exclude /run --exclude /tmp \
      --exclude /export --exclude /iso --exclude /out \
      --exclude /var/cache/apt --exclude /var/lib/apt/lists --exclude /var/log \
      --exclude /root/.cache --exclude /etc/machine-id \
      / /export/ \
 && mkdir -p /export/proc /export/sys /export/dev /export/run /export/tmp /export/boot/efi /export/var/lib/harmonybill \
 && chmod 1777 /export/tmp \
 && rm -f /export/etc/resolv.conf \
 && mksquashfs /export /iso/live/filesystem.squashfs -noappend -comp gzip -no-progress \
 && ls -la /iso/live

# hybrid BIOS + Secure Boot signed UEFI ISO
# BIOS: unsigned GRUB El Torito image. UEFI: Debian signed shim + signed GRUB in a FAT image,
# so the ISO boots on Secure Boot firmware as well as legacy BIOS.
RUN mkdir -p /out /tmp/efiimg/EFI/BOOT /iso/boot/grub/i386-pc \
 && grub-mkimage -O i386-pc-eltorito -o /iso/boot/grub/i386-pc/eltorito.img -p /boot/grub \
      biosdisk iso9660 part_gpt part_msdos ext2 search search_fs_file search_fs_uuid configfile normal linux echo test \
 && cp /usr/lib/shim/shimx64.efi.signed /tmp/efiimg/EFI/BOOT/BOOTX64.EFI \
 && cp /usr/lib/shim/shimx64.efi.signed /tmp/efiimg/EFI/BOOT/shimx64.efi \
 && cp /usr/lib/grub/x86_64-efi-signed/grubx64.efi.signed /tmp/efiimg/EFI/BOOT/grubx64.efi \
 && (cp /usr/lib/shim/mmx64.efi.signed /tmp/efiimg/EFI/BOOT/mmx64.efi 2>/dev/null || true) \
 && printf 'search --no-floppy --file --set=root /boot/grub/grub.cfg\nset prefix=($root)/boot/grub\nconfigfile ($root)/boot/grub/grub.cfg\n' > /tmp/efiimg/EFI/BOOT/grub.cfg \
 && dd if=/dev/zero of=/iso/boot/grub/efi.img bs=1M count=8 status=none \
 && mkfs.vfat -n HBEFI /iso/boot/grub/efi.img >/dev/null \
 && mmd -i /iso/boot/grub/efi.img ::/EFI ::/EFI/BOOT \
 && mcopy -i /iso/boot/grub/efi.img /tmp/efiimg/EFI/BOOT/BOOTX64.EFI /tmp/efiimg/EFI/BOOT/shimx64.efi /tmp/efiimg/EFI/BOOT/grubx64.efi /tmp/efiimg/EFI/BOOT/grub.cfg ::/EFI/BOOT/ \
 && (mcopy -i /iso/boot/grub/efi.img /tmp/efiimg/EFI/BOOT/mmx64.efi ::/EFI/BOOT/ 2>/dev/null || true) \
 && xorriso -as mkisofs -r -V HARMONYBILL -J -joliet-long \
      -isohybrid-mbr /usr/lib/grub/i386-pc/boot_hybrid.img \
      -c boot/grub/i386-pc/boot.cat \
      -b boot/grub/i386-pc/eltorito.img -no-emul-boot -boot-load-size 4 -boot-info-table --grub2-boot-info \
      -eltorito-alt-boot -e boot/grub/efi.img -no-emul-boot -isohybrid-gpt-basdat \
      -o /out/harmonybill.iso /iso \
 && ls -la /out/harmonybill.iso
