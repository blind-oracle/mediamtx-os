#!/usr/bin/env bash
# collect-artifacts.sh IMAGE_XZ ARCH OUT_DIR
# Copy a pi-gen image and its metadata (.os.json, .info) to OUT_DIR under
# release names: mediamtx-os-<version>-<arch>.*
# (pi-gen writes a .bmap only if bmaptool is installed, which its build
# container does not have; Raspberry Pi Imager does not use one.)
set -euo pipefail
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

img="${1:?usage: collect-artifacts.sh IMAGE_XZ ARCH OUT_DIR}"
arch="${2:?}"
out="${3:?}"
[ -f "${img}" ] || die "image not found: ${img}"

version="$(version_string)"
base="mediamtx-os-${version}-${arch}"
src_dir="$(dirname "${img}")"
src_base="$(basename "${img}" .img.xz)"
mkdir -p "${out}"

cp "${img}" "${out}/${base}.img.xz"
# pi-gen names the metadata after IMG_FILENAME, i.e. the archive name without
# the "image_" prefix.
# Both are needed for the release (package list, Imager metadata): fail here
# rather than in the release job.
for ext in info os.json; do
	f="${src_dir}/${src_base#image_}.${ext}"
	[ -f "${f}" ] || f="$(find "${src_dir}" -maxdepth 1 -name "*.${ext}" | head -n1)"
	[ -n "${f}" ] && [ -f "${f}" ] || die "no .${ext} next to ${img}"
	cp "${f}" "${out}/${base}.${ext}"
done

if [ -f "${out}/${base}.os.json" ] && command -v jq >/dev/null; then
	tmp="$(mktemp)"
	jq --arg f "${base}.img.xz" '.image_filename = $f' "${out}/${base}.os.json" >"${tmp}"
	mv "${tmp}" "${out}/${base}.os.json"
fi
(cd "${out}" && sha256sum "${base}.img.xz" >"${base}.img.xz.sha256")
ls -la "${out}"
