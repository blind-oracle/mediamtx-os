#!/bin/bash -e
# Appliance tuning: hardware watchdog, bounded logs, no surprise CPU spikes.

install -D -m 0644 files/watchdog.conf "${ROOTFS_DIR}/etc/systemd/system.conf.d/50-mediamtx-os-watchdog.conf"
install -D -m 0644 files/journald.conf "${ROOTFS_DIR}/etc/systemd/journald.conf.d/50-mediamtx-os.conf"
install -D -m 0644 files/sysctl.conf "${ROOTFS_DIR}/etc/sysctl.d/50-mediamtx-os.conf"
