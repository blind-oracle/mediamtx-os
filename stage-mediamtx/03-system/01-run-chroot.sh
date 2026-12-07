#!/bin/bash -e
# Runs inside the image (fed to on_chroot on stdin).

# Periodic apt and man-db jobs cause long CPU spikes (dropped frames on a
# Pi Zero). Updates are done deliberately: sudo apt update && sudo apt full-upgrade
for unit in apt-daily.timer apt-daily-upgrade.timer man-db.timer; do
	systemctl disable "${unit}" 2>/dev/null || true
	systemctl mask "${unit}" 2>/dev/null || true
done
