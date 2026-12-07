#!/bin/bash -e
# Runs inside the image (fed to on_chroot on stdin).

systemctl enable \
	mediamtx-os-apply.service \
	mediamtx-os-agent.socket \
	mediamtx-os-web.socket \
	mediamtx-os-web.service \
	mediamtx-os-wifi-country.service \
	mediamtx-os-status.service
