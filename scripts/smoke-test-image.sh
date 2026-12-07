#!/usr/bin/env bash
# smoke-test-image.sh IMAGE_XZ ARCH   (Linux, root)
# Static checks of a built image: loop-mount both partitions read-only and
# assert that MediaMTX OS is installed and configured as intended. The
# shipped binaries are executed in a chroot (natively on arm64 runners,
# through qemu binfmt for armhf on x86).
set -euo pipefail
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

img_xz="${1:?usage: smoke-test-image.sh IMAGE_XZ ARCH}"
arch="${2:?}"
[ "$(id -u)" -eq 0 ] || die "run as root"
load_env "${REPO_ROOT}/versions.env"

work="$(mktemp -d)"
loop=""
cleanup() {
	set +e
	for m in "${work}/root/boot/firmware" "${work}/root/proc" "${work}/root/dev" "${work}/root"; do
		mountpoint -q "${m}" && umount "${m}"
	done
	[ -n "${loop}" ] && losetup -d "${loop}"
	rm -rf "${work}"
}
trap cleanup EXIT

failures=0
pass() { echo "  ok   $*"; }
fail() { echo "  FAIL $*"; failures=$((failures + 1)); }
check() {
	local desc="$1"
	shift
	if "$@" >/dev/null 2>&1; then pass "${desc}"; else fail "${desc}"; fi
}

size=$(stat -c %s "${img_xz}")
echo "image: ${img_xz} ($((size / 1024 / 1024)) MiB compressed)"
[ "${size}" -lt $((1536 * 1024 * 1024)) ] && pass "compressed size below 1.5 GiB" || fail "compressed image is too big"

xz -dc "${img_xz}" >"${work}/image.img"
loop="$(losetup --find --show --partscan --read-only "${work}/image.img")"
udevadm settle 2>/dev/null || sleep 2
mkdir -p "${work}/root"
mount -o ro "${loop}p2" "${work}/root"
mount -o ro "${loop}p1" "${work}/root/boot/firmware"
mount -t proc proc "${work}/root/proc"
mount --bind /dev "${work}/root/dev"
R="${work}/root"
B="${R}/boot/firmware"

echo "boot partition:"
for f in mediamtx-os.txt user-data network-config meta-data cmdline.txt config.txt; do
	check "has ${f}" test -f "${B}/${f}"
done
check "mediamtx-os.txt has no build placeholder" bash -c "! grep -q '@REPO_URL@' '${B}/mediamtx-os.txt'"

echo "binaries:"
case "${arch}" in
arm64) want_elf="ARM aarch64" ;;
armhf) want_elf="ARM, EABI5" ;;
esac
check "mediamtx is ${want_elf}" bash -c "file -L '${R}/usr/local/bin/mediamtx' | grep -q '${want_elf}'"
check "mediamtx-os is ${want_elf}" bash -c "file -L '${R}/usr/local/bin/mediamtx-os' | grep -q '${want_elf}'"
mtx_version="$(chroot "${R}" /usr/local/bin/mediamtx --version 2>/dev/null | tr -d '\r' | tail -n1 || true)"
[ "${mtx_version}" = "${MEDIAMTX_VERSION}" ] && pass "mediamtx --version = ${MEDIAMTX_VERSION}" || fail "mediamtx --version = '${mtx_version}', want ${MEDIAMTX_VERSION}"
check "shipped mediamtx.yml passes --validate-conf" chroot "${R}" /usr/local/bin/mediamtx --validate-conf /etc/mediamtx/mediamtx.yml
check "mediamtx-os version runs" chroot "${R}" /usr/local/bin/mediamtx-os version
check "apply-boot --dry-run accepts the shipped mediamtx-os.txt" chroot "${R}" /usr/local/bin/mediamtx-os apply-boot --dry-run

echo "services:"
for u in mediamtx.service mediamtx-os-apply.service mediamtx-os-agent.socket mediamtx-os-web.socket \
	mediamtx-os-web.service mediamtx-os-status.service NetworkManager.service avahi-daemon.service cloud-init-local.service; do
	state="$(systemctl --root="${R}" is-enabled "${u}" 2>/dev/null || true)"
	[ "${state}" = enabled ] && pass "${u} enabled" || fail "${u} is '${state}', want enabled"
done
state="$(systemctl --root="${R}" is-enabled ssh.service 2>/dev/null || true)"
[ "${state}" = disabled ] && pass "ssh disabled by default" || fail "ssh is '${state}', want disabled"
for u in apt-daily.timer apt-daily-upgrade.timer; do
	state="$(systemctl --root="${R}" is-enabled "${u}" 2>/dev/null || true)"
	[ "${state}" = masked ] && pass "${u} masked" || fail "${u} is '${state}', want masked"
done

echo "users and permissions:"
check "user mediamtx exists" grep -q '^mediamtx:' "${R}/etc/passwd"
check "user mtxweb exists" grep -q '^mtxweb:' "${R}/etc/passwd"
check "mediamtx is in group video" bash -c "grep '^video:' '${R}/etc/group' | cut -d: -f4 | tr , '\n' | grep -qx mediamtx"
mtx_gid="$(awk -F: '$1=="mediamtx"{print $3}' "${R}/etc/group")"
web_gid="$(awk -F: '$1=="mtxweb"{print $3}' "${R}/etc/group")"
perm="$(stat -c '%a %u %g' "${R}/etc/mediamtx/mediamtx.yml")"
[ "${perm}" = "640 0 ${mtx_gid}" ] && pass "mediamtx.yml is 0640 root:mediamtx" || fail "mediamtx.yml is '${perm}'"
perm="$(stat -c '%a %u %g' "${R}/etc/mediamtx-os")"
[ "${perm}" = "750 0 ${web_gid}" ] && pass "/etc/mediamtx-os is 0750 root:mtxweb" || fail "/etc/mediamtx-os is '${perm}'"
check "no baked-in admin password" test ! -e "${R}/etc/mediamtx-os/admin.json"
for u in root pi; do
	pw="$(awk -F: -v u="${u}" '$1==u{print $2}' "${R}/etc/shadow")"
	case "${pw}" in
	'*'* | '!'*) pass "user ${u} has no usable password" ;;
	*) fail "user ${u} has a usable password" ;;
	esac
done
check "no baked-in SSH host keys" bash -c "! ls '${R}'/etc/ssh/ssh_host_*_key >/dev/null 2>&1"

echo "metadata:"
check "/etc/mediamtx-os-release has MEDIAMTX_VERSION" grep -q "^MEDIAMTX_VERSION=\"${MEDIAMTX_VERSION}\"" "${R}/etc/mediamtx-os-release"
check "/etc/mediamtx-os-release has ARCH=${arch}" grep -q "^ARCH=\"${arch}\"" "${R}/etc/mediamtx-os-release"
check "NetworkManager powersave drop-in" test -f "${R}/etc/NetworkManager/conf.d/50-mediamtx-os.conf"
check "watchdog drop-in" test -f "${R}/etc/systemd/system.conf.d/50-mediamtx-os-watchdog.conf"

if [ "${failures}" -ne 0 ]; then
	die "${failures} smoke test(s) failed"
fi
echo "all smoke tests passed"
