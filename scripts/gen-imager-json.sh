#!/usr/bin/env bash
# gen-imager-json.sh DIST_DIR TAG OWNER/REPO
# Print a Raspberry Pi Imager repository JSON (os_list) for the images in
# DIST_DIR, using the metadata pi-gen wrote next to each image (*.os.json).
# Users add .../releases/latest/download/rpi-imager.json as a custom repository.
set -euo pipefail
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

dist="${1:?usage: gen-imager-json.sh DIST_DIR TAG OWNER/REPO}"
tag="${2:?}"
repo="${3:?}"
load_env "${REPO_ROOT}/versions.env"
command -v jq >/dev/null || die "jq is required"

base_url="https://github.com/${repo}/releases/download/${tag}"
icon="https://raw.githubusercontent.com/${repo}/${tag}/docs/icon.png"

entries=()
for meta in "${dist}"/*.os.json; do
	[ -f "${meta}" ] || continue
	name="$(basename "${meta}" .os.json)"
	case "${name}" in
	*-arm64)
		title="MediaMTX OS ${tag} (64-bit)"
		desc="IP camera: MediaMTX ${MEDIAMTX_VERSION} with web admin. Raspberry Pi 3/4/5, Zero 2 W, CM3/4/5."
		devices='["pi5-64bit","pi4-64bit","pi3-64bit"]'
		arch=arm64
		;;
	*-armhf)
		title="MediaMTX OS ${tag} (32-bit, older boards)"
		desc="IP camera: MediaMTX ${MEDIAMTX_VERSION} with web admin. Raspberry Pi 1, 2, Zero and Zero W."
		devices='["pi1-32bit","pi2-32bit"]'
		arch=armhf
		;;
	*) continue ;;
	esac
	entries+=("$(jq -c \
		--arg name "${title}" --arg desc "${desc}" --arg icon "${icon}" \
		--arg url "${base_url}/${name}.img.xz" --argjson devices "${devices}" --arg arch "${arch}" \
		'{name: $name, description: $desc, icon: $icon, url: $url,
		  extract_size, extract_sha256, image_download_size, image_download_sha256, release_date,
		  init_format: "cloudinit-rpi", devices: $devices, architecture: $arch,
		  website: ($url | sub("/releases/download/.*"; ""))}' "${meta}")")
done
[ "${#entries[@]}" -gt 0 ] || die "no *.os.json files in ${dist}"
printf '%s\n' "${entries[@]}" | jq -s '{os_list: .}'
