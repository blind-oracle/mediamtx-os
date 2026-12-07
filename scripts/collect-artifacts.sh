#!/usr/bin/env bash
# collect-artifacts.sh IMAGE_XZ ARCH OUT_DIR
# Copy a pi-gen image and its metadata (.os.json, .info, .bmap) to OUT_DIR
# under release names: mediamtx-os-<version>-<arch>.*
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
for ext in info bmap os.json; do
	f="${src_dir}/${src_base#image_}.${ext}"
	[ -f "${f}" ] || f="$(find "${src_dir}" -maxdepth 1 -name "*.${ext}" | head -n1)"
	if [ -n "${f}" ] && [ -f "${f}" ]; then
		cp "${f}" "${out}/${base}.${ext}"
	else
		echo "warning: no .${ext} next to ${img}" >&2
	fi
done

if [ -f "${out}/${base}.os.json" ] && command -v jq >/dev/null; then
	tmp="$(mktemp)"
	jq --arg f "${base}.img.xz" '.image_filename = $f' "${out}/${base}.os.json" >"${tmp}"
	mv "${tmp}" "${out}/${base}.os.json"
fi
(cd "${out}" && sha256sum "${base}.img.xz" >"${base}.img.xz.sha256")
ls -la "${out}"
