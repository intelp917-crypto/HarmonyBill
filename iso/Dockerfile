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

# ---------- 2) backend binaries (static, pure Go) ----------
FROM debian:bookworm-slim AS be
ARG GO_VERSION=1.23.5
ENV PATH=/usr/local/go/bin:$PATH \
    GOPROXY=https://mirrors.aliyun.com/goproxy/,direct \
    GOSUMDB=off GOTOOLCHAIN=local GOFLAGS=-mod=mod
RUN sed -i 's|deb.debian.org|mirrors.aliyun.com|g' /etc/apt/sources.list.d/debian.sources \
 && apt-get update && apt-get install -y --no-install-recommends ca-certificates curl \
 && rm -rf /var/lib/apt/lists/* \
 && curl -fsSL --retry 4 --retry-delay 2 "https://mirrors.aliyun.com/golang/go${GO_VERSION}.linux-amd64.tar.gz" -o /tmp/go.tgz \
 && tar -C /usr/local -xzf /tmp/go.tgz && rm /tmp/go.tgz

WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY --from=fe /src/dist ./internal/web/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /out/harmonybill ./cmd/harmonybill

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
      squashfs-tools xorriso grub-pc-bin grub-efi-amd64-bin grub2-common mtools \
      dosfstools e2fsprogs gdisk parted rsync \
      ca-certificates curl procps pciutils usbutils iproute2 iputils-ping tzdata zram-tools network-manager \
      xserver-xorg-core xserver-xorg xinit x11-xserver-utils xinput openbox \
      xserver-xorg-input-libinput \
      xserver-xorg-video-intel xserver-xorg-video-amdgpu xserver-xorg-video-nouveau xserver-xorg-video-fbdev xserver-xorg-video-vesa \
      chromium fonts-dejavu-core \
      cups cups-client cups-bsd printer-driver-all \
 && rm -rf /var/lib/apt/lists/* /var/cache/apt/*

# application binaries + installer backend
COPY --from=be /out/ /opt/harmonybill/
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

# hybrid BIOS + UEFI bootable ISO
RUN mkdir -p /out \
 && grub-mkrescue -o /out/harmonybill.iso /iso --volid HARMONYBILL -joliet -rock \
 && ls -la /out/harmonybill.iso
