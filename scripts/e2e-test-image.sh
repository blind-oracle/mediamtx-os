#!/usr/bin/env bash
# e2e-test-image.sh IMAGE_XZ   (Linux arm64 host, root, systemd-nspawn)
# Runs tests/e2e/inside.sh inside the image's root file system with
# systemd-nspawn: the real boot applier, MediaMTX, agent and web UI, using
# tests/e2e/mediamtx-os.txt (CRLF) as the boot configuration.
set -euo pipefail
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

img_xz="${1:?usage: e2e-test-image.sh IMAGE_XZ}"
[ "$(id -u)" -eq 0 ] || die "run as root"
command -v systemd-nspawn >/dev/null || die "systemd-nspawn not found (apt install systemd-container)"

work="$(mktemp -d)"
loop=""
cleanup() {
	set +e
	for m in "${work}/boot" "${work}/root"; do
		mountpoint -q "${m}" && umount "${m}"
	done
	[ -n "${loop}" ] && losetup -d "${loop}"
	rm -rf "${work}"
}
trap cleanup EXIT

xz -dc "${img_xz}" >"${work}/image.img"
loop="$(losetup --find --show --partscan "${work}/image.img")"
udevadm settle 2>/dev/null || sleep 2
mkdir -p "${work}/root" "${work}/boot"
mount "${loop}p2" "${work}/root"
mount "${loop}p1" "${work}/boot"

cp "${REPO_ROOT}/tests/e2e/mediamtx-os.txt" "${work}/boot/mediamtx-os.txt"
install -m 0755 "${REPO_ROOT}/tests/e2e/inside.sh" "${work}/root/root/e2e-inside.sh"

systemd-nspawn --quiet --pipe --register=no --keep-unit \
	--directory="${work}/root" \
	--bind="${work}/boot:/boot/firmware" \
	--resolv-conf=off \
	/bin/bash /root/e2e-inside.sh
