#!/bin/bash -e
# Install the pinned MediaMTX release (downloaded and verified beforehand by
# `make stage-files`, which also writes build-info.env).

# shellcheck source=/dev/null
. "${STAGE_DIR}/build-info.env"

if [ "${TARGET_ARCH}" != "${ARCH}" ]; then
	echo "stage files were built for ${TARGET_ARCH}, but pi-gen builds ${ARCH}; run: make stage-files ARCH=${ARCH}" >&2
	exit 1
fi

echo "${MEDIAMTX_SHA256}  files/${MEDIAMTX_ASSET}" | sha256sum -c -

tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT
tar -xzf "files/${MEDIAMTX_ASSET}" -C "${tmp}" mediamtx LICENSE

install -D -m 0755 "${tmp}/mediamtx" "${ROOTFS_DIR}/usr/local/bin/mediamtx"
install -D -m 0644 "${tmp}/LICENSE" "${ROOTFS_DIR}/usr/share/doc/mediamtx/LICENSE"
install -D -m 0640 files/mediamtx.yml "${ROOTFS_DIR}/etc/mediamtx/mediamtx.yml"
install -D -m 0644 files/mediamtx.yml "${ROOTFS_DIR}/usr/share/mediamtx-os/mediamtx.yml.default"
install -D -m 0644 files/mediamtx.service "${ROOTFS_DIR}/etc/systemd/system/mediamtx.service"
install -D -m 0644 files/sysusers.conf "${ROOTFS_DIR}/usr/lib/sysusers.d/mediamtx-os.conf"
install -D -m 0644 files/tmpfiles.conf "${ROOTFS_DIR}/usr/lib/tmpfiles.d/mediamtx-os.conf"
