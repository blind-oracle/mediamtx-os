#!/bin/bash -e
# Install the MediaMTX OS binary, its systemd units and the boot-partition
# configuration template.

# shellcheck source=/dev/null
. "${STAGE_DIR}/build-info.env"

install -D -m 0755 files/mediamtx-os "${ROOTFS_DIR}/usr/local/bin/mediamtx-os"

for unit in mediamtx-os-apply.service mediamtx-os-agent.socket mediamtx-os-agent.service \
	mediamtx-os-web.socket mediamtx-os-web.service mediamtx-os-wifi-country.service \
	mediamtx-os-status.service; do
	install -D -m 0644 "files/${unit}" "${ROOTFS_DIR}/etc/systemd/system/${unit}"
done

# Boot partition: the user-editable configuration (pi-gen copies
# /boot/firmware onto the FAT partition when exporting the image).
if [ -n "${REPO_URL}" ]; then
	sed "s|@REPO_URL@|${REPO_URL}|g" files/mediamtx-os.txt >"${ROOTFS_DIR}/boot/firmware/mediamtx-os.txt"
else
	sed "/@REPO_URL@/d" files/mediamtx-os.txt >"${ROOTFS_DIR}/boot/firmware/mediamtx-os.txt"
fi
install -D -m 0644 "${ROOTFS_DIR}/boot/firmware/mediamtx-os.txt" "${ROOTFS_DIR}/usr/share/mediamtx-os/mediamtx-os.txt.default"

install -D -m 0644 files/nm-50-mediamtx-os.conf "${ROOTFS_DIR}/etc/NetworkManager/conf.d/50-mediamtx-os.conf"
install -D -m 0644 files/avahi-http.service "${ROOTFS_DIR}/etc/avahi/services/mediamtx-os-http.service"
install -D -m 0644 files/avahi-rtsp.service "${ROOTFS_DIR}/etc/avahi/services/mediamtx-os-rtsp.service"
install -D -m 0644 files/issue "${ROOTFS_DIR}/etc/issue.d/50-mediamtx-os.issue"

cat > "${ROOTFS_DIR}/etc/mediamtx-os-release" <<RELEASE
NAME="MediaMTX OS"
VERSION="${MEDIAMTX_OS_VERSION}"
MEDIAMTX_VERSION="${MEDIAMTX_VERSION}"
ARCH="${TARGET_ARCH}"
GIT_SHA="${GIT_SHA}"
BUILD_DATE="${BUILD_DATE}"
DEFAULT_HOSTNAME="${TARGET_HOSTNAME:-mediamtx}"
REPO_URL="${REPO_URL}"
PIGEN_REF="${PIGEN_REF}"
RELEASE
chmod 0644 "${ROOTFS_DIR}/etc/mediamtx-os-release"
