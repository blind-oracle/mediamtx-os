#!/usr/bin/env bash
# fetch-mediamtx.sh ARCH [DEST_DIR]
# Download the pinned MediaMTX release for ARCH into .cache/, verify its
# SHA-256 against versions.env (fail closed) and optionally copy it to DEST_DIR.
# Prints the path of the verified tarball.
set -euo pipefail
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

arch="${1:?usage: fetch-mediamtx.sh ARCH [DEST_DIR]}"
dest="${2:-}"
load_env "${REPO_ROOT}/versions.env"
arch_vars "${arch}"
[ -n "${MEDIAMTX_SHA256}" ] || die "no SHA-256 pinned for ${MEDIAMTX_PLATFORM} in versions.env"

cache="${REPO_ROOT}/.cache"
mkdir -p "${cache}"
file="${cache}/${MEDIAMTX_ASSET}"
url="https://github.com/bluenviron/mediamtx/releases/download/${MEDIAMTX_VERSION}/${MEDIAMTX_ASSET}"

if [ ! -f "${file}" ] || [ "$(sha256_of "${file}")" != "${MEDIAMTX_SHA256}" ]; then
	log "downloading ${url}"
	curl -fsSL --retry 3 -o "${file}.part" "${url}"
	mv "${file}.part" "${file}"
fi
actual="$(sha256_of "${file}")"
if [ "${actual}" != "${MEDIAMTX_SHA256}" ]; then
	rm -f "${file}"
	die "checksum mismatch for ${MEDIAMTX_ASSET}: expected ${MEDIAMTX_SHA256}, got ${actual}"
fi

if [ -n "${dest}" ]; then
	mkdir -p "${dest}"
	cp "${file}" "${dest}/"
	echo "${dest}/${MEDIAMTX_ASSET}"
else
	echo "${file}"
fi
