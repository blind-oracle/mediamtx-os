#!/usr/bin/env bash
# dev-run.sh: run the web UI on your computer (macOS or Linux) against a
# local MediaMTX that publishes a test pattern, with an in-memory fake agent.
#   http://127.0.0.1:8080/
# Needs ffmpeg for the test pattern (optional).
set -euo pipefail
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

load_env "${REPO_ROOT}/versions.env"
case "$(uname -s)-$(uname -m)" in
Darwin-arm64) plat=darwin-arm64 ;;
Darwin-x86_64) plat=darwin-amd64 ;;
Linux-x86_64) plat=amd64 ;;
Linux-aarch64) plat=arm64 ;;
*) die "unsupported platform" ;;
esac
tarball="$("${REPO_ROOT}/scripts/fetch-mediamtx.sh" "${plat}")"
dev="${REPO_ROOT}/tmp/dev"
mkdir -p "${dev}/etc" "${dev}/state" "${dev}/mtx"
tar -xzf "${tarball}" -C "${dev}/mtx" mediamtx
cp "${REPO_ROOT}/tests/e2e/mediamtx-dev.yml" "${dev}/mtx/mediamtx.yml"

pids=()
trap 'kill "${pids[@]}" 2>/dev/null || true' EXIT
(cd "${dev}/mtx" && ./mediamtx mediamtx.yml) &
pids+=($!)
sleep 1
if command -v ffmpeg >/dev/null; then
	ffmpeg -loglevel error -re -f lavfi -i "testsrc2=size=1280x720:rate=30" \
		-vf "drawtext=text='%{localtime}':x=20:y=20:fontsize=36:fontcolor=white:box=1:boxcolor=black@0.5" \
		-c:v libx264 -preset ultrafast -tune zerolatency -g 30 -f rtsp rtsp://127.0.0.1:8554/cam &
	pids+=($!)
else
	echo "ffmpeg not found: the live view will stay black" >&2
fi
cd "${REPO_ROOT}"
go run ./cmd/mediamtx-os web --agent=fake --listen 127.0.0.1:8080 \
	--etc-dir "${dev}/etc" --state-dir "${dev}/state" --no-host-check
