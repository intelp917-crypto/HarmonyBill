#!/usr/bin/env bash
# Build the HarmonyBill installable ISO inside Docker.
# Usage: bash iso/build.sh
# Result: iso/out/harmonybill.iso
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p iso/out
echo "[build] starting docker build (this can take 10-30 minutes on first run)..."
docker build -f iso/Dockerfile -t harmonybill-iso-builder .
cid=$(docker create harmonybill-iso-builder)
trap 'docker rm -f "$cid" >/dev/null 2>&1 || true' EXIT
docker cp "$cid:/out/harmonybill.iso" iso/out/harmonybill.iso
ls -lh iso/out/harmonybill.iso
sha256sum iso/out/harmonybill.iso > iso/out/harmonybill.iso.sha256
echo "[build] done: iso/out/harmonybill.iso"
