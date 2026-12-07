#!/bin/bash
# Runs inside the image (systemd-nspawn, as root) — see scripts/e2e-test-image.sh.
# Exercises the real binaries with the real OS tools: boot applier, MediaMTX,
# agent and web UI talking to each other.
set -uo pipefail

failures=0
ok() { echo "  ok   $*"; }
bad() { echo "  FAIL $*"; failures=$((failures + 1)); }
expect() {
	local desc="$1"
	shift
	if "$@" >/dev/null 2>&1; then ok "${desc}"; else bad "${desc}"; fi
}
json() { python3 -c "import json,sys; d=json.load(sys.stdin); print($1)"; }

B=/boot/firmware
NM=/etc/NetworkManager/system-connections
. /etc/mediamtx-os-release

echo "== boot applier"
/usr/local/bin/mediamtx-os apply-boot
rc=$?
tr -d '\r' <"${B}/mediamtx-os-status.txt"
[ "${rc}" -eq 0 ] && ok "apply-boot exit 0" || bad "apply-boot exit ${rc}"
expect "status mentions the Wi-Fi network" grep -aq 'wifi: network "E2E Net"' "${B}/mediamtx-os-status.txt"
expect "status warns about the missing country" grep -aq 'WIFI_COUNTRY is not set' "${B}/mediamtx-os-status.txt"
expect "status never contains secrets" bash -c "! grep -aE 'e2e#pass|e2e admin password|nvr password' '${B}/mediamtx-os-status.txt'"
expect "Wi-Fi keyfile is 0600 root" test "$(stat -c '%a %u' "${NM}/mediamtx-os-wifi.nmconnection")" = "600 0"
expect "Wi-Fi keyfile has the SSID" grep -q '^ssid=E2E Net$' "${NM}/mediamtx-os-wifi.nmconnection"
expect "Wi-Fi keyfile has the password" grep -q '^psk=e2e#pass word$' "${NM}/mediamtx-os-wifi.nmconnection"
expect "Wi-Fi keyfile is hidden" grep -q '^hidden=true$' "${NM}/mediamtx-os-wifi.nmconnection"
expect "Wi-Fi keyfile priority 10" grep -q '^autoconnect-priority=10$' "${NM}/mediamtx-os-wifi.nmconnection"
expect "Wi-Fi power saving off" grep -q '^powersave=2$' "${NM}/mediamtx-os-wifi.nmconnection"
expect "Ethernet keyfile has the static address" grep -q '192.168.77.10/24' "${NM}/mediamtx-os-eth.nmconnection"
expect "radio enabled in NetworkManager.state" grep -q '^WirelessEnabled=true' /var/lib/NetworkManager/NetworkManager.state
expect "host name set" test "$(cat /etc/hostname)" = e2e-cam
expect "/etc/hosts updated" grep -q $'^127.0.1.1\te2e-cam$' /etc/hosts
expect "time zone set" test "$(readlink /etc/localtime)" = /usr/share/zoneinfo/Europe/Berlin
expect "admin.json is 0640 root:mtxweb" test "$(stat -c '%a %U %G' /etc/mediamtx-os/admin.json)" = "640 root mtxweb"
expect "mediamtx.yml has the admin user" grep -q 'user: admin' /etc/mediamtx/mediamtx.yml
expect "mediamtx.yml has the stream user" grep -q 'user: nvr' /etc/mediamtx/mediamtx.yml
expect "mediamtx.yml has no plaintext password" bash -c "! grep -qE 'e2e admin password|nvr password' /etc/mediamtx/mediamtx.yml"
expect "camera rotated 180" grep -q 'rpiCameraHFlip: true' /etc/mediamtx/mediamtx.yml
expect "camera bitrate 2000 kbit/s" grep -q 'rpiCameraBitrate: 2000000' /etc/mediamtx/mediamtx.yml
expect "mediamtx.yml still valid" /usr/local/bin/mediamtx --validate-conf /etc/mediamtx/mediamtx.yml
expect "SSH user created" id admin
expect "SSH key installed" grep -q 'e2e@test' /home/admin/.ssh/authorized_keys
expect "ssh enabled" test "$(systemctl --root=/ is-enabled ssh 2>/dev/null)" = enabled
expect "state has no secrets" bash -c "! grep -E 'e2e#pass|e2e admin password' /var/lib/mediamtx-os/state.json"

/usr/local/bin/mediamtx-os apply-boot >/dev/null 2>&1
expect "second boot: no changes" grep -aq 'no changes since the last boot' "${B}/mediamtx-os-status.txt"

echo "== services"
mkdir -p /run/mediamtx-os /var/lib/mediamtx /var/lib/mediamtx-os-web
chown mediamtx:mediamtx /var/lib/mediamtx
chown mtxweb:mtxweb /var/lib/mediamtx-os-web
chmod 0700 /var/lib/mediamtx-os-web
expect "mtx-precheck" /usr/local/bin/mediamtx-os mtx-precheck
(cd /var/lib/mediamtx && exec runuser -u mediamtx -- /usr/local/bin/mediamtx /etc/mediamtx/mediamtx.yml) >/tmp/mediamtx.log 2>&1 &
/usr/local/bin/mediamtx-os agent >/tmp/agent.log 2>&1 &
runuser -u mtxweb -- env STATE_DIRECTORY=/var/lib/mediamtx-os-web /usr/local/bin/mediamtx-os web --listen 127.0.0.1:8080 >/tmp/web.log 2>&1 &
for _ in $(seq 1 60); do
	curl -fs http://127.0.0.1:9997/v3/info >/dev/null && curl -fs http://127.0.0.1:8080/api/session >/dev/null && break
	sleep 0.5
done
expect "MediaMTX API is up" curl -fs http://127.0.0.1:9997/v3/info
expect "web UI is up" curl -fs http://127.0.0.1:8080/

echo "== web UI"
W=http://127.0.0.1:8080
J=/tmp/jar
expect "setup not required (password from the boot file)" bash -c "curl -fs $W/api/session | grep -q '\"setupRequired\":false'"
code=$(curl -s -o /dev/null -w '%{http_code}' -c "$J" -b "$J" -H 'Content-Type: application/json' -d '{"password":"wrong password"}' "$W/api/login")
[ "${code}" = 401 ] && ok "wrong password rejected" || bad "wrong password: HTTP ${code}"
csrf=$(curl -fs -c "$J" -b "$J" -H 'Content-Type: application/json' -d '{"password":"e2e admin password"}' "$W/api/login" | json 'd["csrf"]')
[ -n "${csrf}" ] && ok "login" || bad "login failed"
st=$(curl -fs -b "$J" "$W/api/status")
[ "$(json 'd["mediamtx"]["version"]' <<<"${st}")" = "${MEDIAMTX_VERSION}" ] && ok "status reports MediaMTX ${MEDIAMTX_VERSION}" || bad "status: ${st}"
[ "$(json 'd["hostname"]' <<<"${st}")" = e2e-cam ] && ok "status reports the host name" || bad "hostname in status"
cam=$(curl -fs -b "$J" "$W/api/camera" | json 'json.dumps(dict(d["camera"], width=1280, height=720, fps=25))')
code=$(curl -s -o /tmp/put.json -w '%{http_code}' -b "$J" -X PUT -H 'Content-Type: application/json' -H "X-CSRF-Token: ${csrf}" -d "${cam}" "$W/api/camera")
[ "${code}" = 200 ] && ok "camera saved through web -> agent -> mediamtx.yml" || { bad "camera PUT: HTTP ${code}"; cat /tmp/put.json; }
expect "mediamtx.yml has the new width" grep -q 'rpiCameraWidth: 1280' /etc/mediamtx/mediamtx.yml
expect "MediaMTX hot-reloaded the new width" bash -c "curl -fs http://127.0.0.1:9997/v3/config/paths/get/cam | grep -q '\"rpiCameraWidth\":1280'"
code=$(curl -s -o /dev/null -w '%{http_code}' -b "$J" -X PUT -H 'Content-Type: application/json' -d "${cam}" "$W/api/camera")
[ "${code}" = 403 ] && ok "missing CSRF token rejected" || bad "no CSRF: HTTP ${code}"
code=$(curl -s -o /dev/null -w '%{http_code}' -H 'Host: evil.example' "$W/api/session")
[ "${code}" = 421 ] && ok "foreign Host header rejected" || bad "Host check: HTTP ${code}"
code=$(curl -s -o /dev/null -w '%{http_code}' -b "$J" "$W/webrtc/cam/")
[ "${code}" = 200 ] && ok "WebRTC player proxied" || bad "WebRTC proxy: HTTP ${code}"
cp "$J" /tmp/oldjar
r=$(curl -fs -c "$J" -b "$J" -H 'Content-Type: application/json' -H "X-CSRF-Token: ${csrf}" -d '{"current":"e2e admin password","new":"new admin password"}' "$W/api/system/password")
[ -n "$(json 'd["csrf"]' <<<"${r}")" ] && ok "password changed" || bad "password change: ${r}"
code=$(curl -s -o /dev/null -w '%{http_code}' -b /tmp/oldjar "$W/api/system")
[ "${code}" = 401 ] && ok "old session revoked" || bad "old session: HTTP ${code}"
expect "stream password follows the admin password" bash -c "grep -q \"\$(printf %s 'new admin password' | openssl dgst -binary -sha256 | openssl base64)\" /etc/mediamtx/mediamtx.yml"

if [ "${failures}" -ne 0 ]; then
	for f in /tmp/mediamtx.log /tmp/agent.log /tmp/web.log; do echo "--- ${f}"; tail -n 50 "${f}"; done
	echo "E2E: ${failures} failure(s)"
	exit 1
fi
echo "E2E: all checks passed"
