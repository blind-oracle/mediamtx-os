#!/usr/bin/env bash
# Shared helpers for the build scripts. Source it; do not run it.

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export REPO_ROOT

die() {
	echo "error: $*" >&2
	exit 1
}

log() {
	echo "==> $*" >&2
}

# load_env FILE: export KEY=value lines (no shell evaluation of the values).
load_env() {
	local file="$1" line key value
	[ -f "${file}" ] || die "missing ${file}"
	while IFS= read -r line || [ -n "${line}" ]; do
		line="${line%$'\r'}"
		case "${line}" in '' | '#'*) continue ;; esac
		key="${line%%=*}"
		value="${line#*=}"
		[[ "${key}" =~ ^[A-Z_][A-Z0-9_]*$ ]] || die "${file}: bad line: ${line}"
		export "${key}=${value}"
	done <"${file}"
}

# arch_vars ARCH: sets GOARCH/GOARM/MEDIAMTX_PLATFORM/MEDIAMTX_SHA256 for a
# pi-gen architecture (arm64 or armhf).
arch_vars() {
	case "$1" in
	arm64)
		GOARCH=arm64 GOARM="" MEDIAMTX_PLATFORM=linux_arm64 MEDIAMTX_SHA256="${MEDIAMTX_SHA256_ARM64}"
		;;
	armhf)
		# Raspberry Pi OS 32-bit targets ARMv6 so it runs on every Pi (Zero/1 too).
		GOARCH=arm GOARM=6 MEDIAMTX_PLATFORM=linux_armv6 MEDIAMTX_SHA256="${MEDIAMTX_SHA256_ARMV6}"
		;;
	amd64)
		GOARCH=amd64 GOARM="" MEDIAMTX_PLATFORM=linux_amd64 MEDIAMTX_SHA256="${MEDIAMTX_SHA256_AMD64}"
		;;
	darwin-arm64)
		GOARCH=arm64 GOARM="" MEDIAMTX_PLATFORM=darwin_arm64 MEDIAMTX_SHA256="${MEDIAMTX_SHA256_DARWIN_ARM64}"
		;;
	darwin-amd64)
		GOARCH=amd64 GOARM="" MEDIAMTX_PLATFORM=darwin_amd64 MEDIAMTX_SHA256="${MEDIAMTX_SHA256_DARWIN_AMD64}"
		;;
	*)
		die "unknown ARCH '$1' (use arm64 or armhf)"
		;;
	esac
	export GOARCH GOARM MEDIAMTX_PLATFORM MEDIAMTX_SHA256
	export MEDIAMTX_ASSET="mediamtx_${MEDIAMTX_VERSION}_${MEDIAMTX_PLATFORM}.tar.gz"
}

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	else
		shasum -a 256 "$1" | cut -d' ' -f1
	fi
}

# repo_url: best-effort https URL of this repository (for docs links).
repo_url() {
	if [ -n "${REPO_URL:-}" ]; then
		echo "${REPO_URL}"
	elif [ -n "${GITHUB_REPOSITORY:-}" ]; then
		echo "${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY}"
	else
		local origin
		origin="$(git -C "${REPO_ROOT}" remote get-url origin 2>/dev/null || true)"
		origin="${origin%.git}"
		case "${origin}" in
		git@*:*)
			origin="${origin#git@}"
			origin="https://${origin/://}"
			;;
		esac
		case "${origin}" in https://*) echo "${origin}" ;; *) echo "" ;; esac
	fi
}

# version_string: git describe, or "dev".
version_string() {
	if [ -n "${VERSION:-}" ]; then
		echo "${VERSION}"
	else
		git -C "${REPO_ROOT}" describe --tags --always --dirty 2>/dev/null || echo dev
	fi
}
