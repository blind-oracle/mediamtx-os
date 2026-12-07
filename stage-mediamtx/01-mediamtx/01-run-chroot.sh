#!/bin/bash -e
# Runs inside the image (fed to on_chroot on stdin).

systemd-sysusers
systemd-tmpfiles --create --exclude-prefix=/run --exclude-prefix=/dev --exclude-prefix=/proc --exclude-prefix=/sys
chown root:mediamtx /etc/mediamtx /etc/mediamtx/mediamtx.yml
chmod 0750 /etc/mediamtx
chmod 0640 /etc/mediamtx/mediamtx.yml
systemctl enable mediamtx.service
