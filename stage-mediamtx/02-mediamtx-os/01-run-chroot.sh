#!/bin/bash -e
# Runs inside the image (fed to on_chroot on stdin).
# The wifi-country service is WantedBy the wlan0 device unit. Device units only
# exist at runtime, so systemctl warns that the unit is "non-existent" here; the
# .wants symlink is still created and takes effect when wlan0 appears.

systemctl enable \
	mediamtx-os-apply.service \
	mediamtx-os-agent.socket \
	mediamtx-os-web.socket \
	mediamtx-os-web.service \
	mediamtx-os-wifi-country.service \
	mediamtx-os-status.service
