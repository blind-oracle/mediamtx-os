#!/usr/bin/env bash
# bump-deps.sh: update versions.env to the latest MediaMTX release (with
# checksums from its checksums.sha256) and to the pi-gen tags of the current
# official Raspberry Pi OS Lite release. Prints a summary of the changes.
set -euo pipefail
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

command -v jq >/dev/null || die "jq is required"
file="${REPO_ROOT}/versions.env"
load_env "${file}"

auth=()
[ -n "${GITHUB_TOKEN:-}" ] && auth=(-H "Authorization: Bearer ${GITHUB_TOKEN}")

latest="$(curl -fsSL ${auth[@]+"${auth[@]}"} https://api.github.com/repos/bluenviron/mediamtx/releases/latest | jq -r .tag_name)"
[[ "${latest}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "unexpected MediaMTX tag '${latest}'"
sums="$(curl -fsSL "https://github.com/bluenviron/mediamtx/releases/download/${latest}/checksums.sha256")"
sum_of() {
	local s
	s="$(echo "${sums}" | awk -v f="mediamtx_${latest}_$1.tar.gz" '{n=$2; sub(/^\*/, "", n); if (n == f) print $1}')"
	[[ "${s}" =~ ^[0-9a-f]{64}$ ]] || die "no checksum for $1 in ${latest}"
	echo "${s}"
}

# Official Raspberry Pi OS Lite release (date and Debian code name), from the
# Imager OS list, e.g. .../2026-12-05-raspios-trixie-arm64-lite.img.xz
lite="$(curl -fsSL https://downloads.raspberrypi.com/os_list_imagingutility_v4.json |
	jq -c '[.. | objects | select(.name? == "Raspberry Pi OS Lite (64-bit)")][0]')"
release_date="$(jq -r .release_date <<<"${lite}")"
[[ "${release_date}" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]] || die "cannot determine the Raspberry Pi OS release date"
release="$(jq -r .url <<<"${lite}" | grep -o 'raspios-[a-z]*' | head -n1 | sed 's/raspios-//')"
[ -n "${release}" ] || die "cannot determine the Raspberry Pi OS release name"
tags="$(git ls-remote --tags https://github.com/RPi-Distro/pi-gen.git "refs/tags/${release_date}-raspios-${release}-*" | awk '{print $2}' | sed 's|refs/tags/||')"
ref_arm64="$(grep -x "${release_date}-raspios-${release}-arm64" <<<"${tags}" || true)"
ref_armhf="$(grep -x "${release_date}-raspios-${release}-armhf" <<<"${tags}" || true)"
[ -n "${ref_arm64}" ] || ref_arm64="${PIGEN_REF_ARM64}"
[ -n "${ref_armhf}" ] || ref_armhf="${PIGEN_REF_ARMHF}"

cat >"${file}" <<ENV
# Pinned upstream versions. Updated by .github/workflows/bump-deps.yml
# (scripts/bump-deps.sh). Sourced by scripts and CI; keep it KEY=value only.

# MediaMTX release and SHA-256 of each release asset (from upstream checksums.sha256)
MEDIAMTX_VERSION=${latest}
MEDIAMTX_SHA256_ARM64=$(sum_of linux_arm64)
MEDIAMTX_SHA256_ARMV6=$(sum_of linux_armv6)
MEDIAMTX_SHA256_AMD64=$(sum_of linux_amd64)
MEDIAMTX_SHA256_DARWIN_ARM64=$(sum_of darwin_arm64)
MEDIAMTX_SHA256_DARWIN_AMD64=$(sum_of darwin_amd64)

# pi-gen tags matching the official Raspberry Pi OS release we build on
PIGEN_REF_ARM64=${ref_arm64}
PIGEN_REF_ARMHF=${ref_armhf}
ENV

echo "MediaMTX: ${MEDIAMTX_VERSION} -> ${latest}"
echo "pi-gen arm64: ${PIGEN_REF_ARM64} -> ${ref_arm64}"
echo "pi-gen armhf: ${PIGEN_REF_ARMHF} -> ${ref_armhf}"
