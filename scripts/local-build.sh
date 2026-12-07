#!/usr/bin/env bash
# local-build.sh [ARCH]
# Build an image locally with pi-gen's Docker build (Linux host with Docker;
# building armhf on an x86 host needs qemu-user-static/binfmt-support).
# The result lands in out/.
set -euo pipefail
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

arch="${1:-arm64}"
load_env "${REPO_ROOT}/versions.env"
load_env "${REPO_ROOT}/image.env"
[ "$(uname -s)" = Linux ] || die "pi-gen needs a Linux host (use GitHub Actions or a Linux VM)"
command -v docker >/dev/null || die "docker is required"

if [ "${arch}" = armhf ]; then ref="${PIGEN_REF_ARMHF}"; else ref="${PIGEN_REF_ARM64}"; fi
version="$(version_string)"
pigen="${REPO_ROOT}/.cache/pi-gen-${arch}"

"${REPO_ROOT}/scripts/stage-files.sh" "${arch}"

if [ ! -d "${pigen}/.git" ]; then
	git clone --quiet https://github.com/RPi-Distro/pi-gen.git "${pigen}"
fi
git -C "${pigen}" fetch --quiet --tags origin
git -C "${pigen}" checkout --quiet --force "${ref}"
git -C "${pigen}" clean --quiet -fdx -e work -e deploy

# Our stage must live inside the pi-gen tree (it is mounted into the container).
rm -rf "${pigen}/stage-mediamtx"
cp -a "${REPO_ROOT}/stage-mediamtx" "${pigen}/stage-mediamtx"
# Only export the final image, not the plain Lite image of stage2.
rm -f "${pigen}/stage2/EXPORT_IMAGE"

{
	printf 'IMG_NAME=%q\n' "mediamtx-os-${version}-${arch}"
	printf 'PI_GEN_RELEASE=%q\n' "MediaMTX OS ${version}"
	printf 'RELEASE=%q\n' trixie
	printf 'DEPLOY_COMPRESSION=%q\n' xz
	printf 'COMPRESSION_LEVEL=%q\n' "${IMG_XZ_LEVEL}"
	printf 'LOCALE_DEFAULT=%q\n' "${IMG_LOCALE}"
	printf 'TARGET_HOSTNAME=%q\n' "${IMG_HOSTNAME}"
	printf 'KEYBOARD_KEYMAP=%q\n' "${IMG_KEYMAP}"
	printf 'KEYBOARD_LAYOUT=%q\n' "${IMG_KEYBOARD_LAYOUT}"
	printf 'TIMEZONE_DEFAULT=%q\n' "${IMG_TIMEZONE}"
	printf 'FIRST_USER_NAME=%q\n' pi
	printf 'ENABLE_SSH=%q\n' 0
	printf 'ENABLE_CLOUD_INIT=%q\n' 1
	printf 'STAGE_LIST=%q\n' "stage0 stage1 stage2 stage-mediamtx"
} >"${pigen}/config"

log "building ${arch} image with pi-gen ${ref} (this takes a while)"
(cd "${pigen}" && CONTINUE="${CONTINUE:-0}" PRESERVE_CONTAINER=0 ./build-docker.sh -c config)

img="$(find "${pigen}/deploy" -maxdepth 1 -name '*.img.xz' -newer "${pigen}/config" | head -n1)"
[ -n "${img}" ] || die "no image produced"
"${REPO_ROOT}/scripts/collect-artifacts.sh" "${img}" "${arch}" "${REPO_ROOT}/out"
