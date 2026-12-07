# Release checklist (hardware)

CI cannot test the camera, Wi-Fi or real boots. Before publishing a draft release, flash both images and work through this list. Record results in the release PR or issue.

## Boards and cameras

| Board | Image | Camera | Boot | Live view | Encoder (from MediaMTX log) |
|---|---|---|---|---|---|
| Pi Zero W | armhf | Camera Module v2 | ☐ | ☐ | hardware ☐ |
| Pi Zero 2 W | arm64 | Camera Module v2 | ☐ | ☐ | hardware ☐ |
| Pi 3B+ | arm64 | Camera Module v2 | ☐ | ☐ | hardware ☐ |
| Pi 4 | arm64 | Camera Module 3 (autofocus, HDR) | ☐ | ☐ | hardware ☐ |
| Pi 5 (active cooler) | arm64 | Camera Module 3 / HQ | ☐ | ☐ | software, CPU < 70 % at 720p30 ☐ |

## First boot and `mediamtx-os.txt`

- ☐ Ethernet only, no configuration: reachable at `http://mediamtx-XXXX.local/` and by IP; setup page asks for a password.
- ☐ WPA2 Wi-Fi with `WIFI_COUNTRY`: connects; status file shows the IP.
- ☐ Hidden SSID (`WIFI_HIDDEN=yes`).
- ☐ Static Ethernet address.
- ☐ File saved by Windows Notepad (CRLF; also try "Unicode"/UTF-16) is applied.
- ☐ File saved by macOS TextEdit in rich-text mode: clear error in the status file.
- ☐ Typo in a key: "did you mean" hint in the status file; other settings applied.
- ☐ Imager OS customisation only (Wi-Fi, user, SSH) works.
- ☐ Imager customisation plus `mediamtx-os.txt`: both applied, no conflict.
- ☐ Change only `HOSTNAME` in the file after changing Wi-Fi in the web UI: the Wi-Fi change survives.
- ☐ `ADMIN_PASSWORD` changed in the file resets a forgotten password.
- ☐ `mediamtx-os.reset` re-applies everything and is deleted.

## Web UI

- ☐ Dashboard: stream "Live", sensor name, temperature, IPs, URLs copy correctly.
- ☐ Live view starts within 2 s (WebRTC); the HLS link works.
- ☐ Camera: resolution, fps, bitrate, rotation 180°, text overlay, autofocus mode all take effect; invalid values are rejected with a message.
- ☐ Network: Wi-Fi with a **wrong password** rolls back within ~45 s and the UI stays reachable.
- ☐ Network: switch to static IP and back to DHCP.
- ☐ System: host name change (new `.local` name works), time zone, stream user, password change logs out other browsers.
- ☐ Reboot from the UI; the page comes back.
- ☐ Shut down from the UI; the green light goes out and stays out, and the camera starts again when its power is reconnected (Pi 5: also with the power button).

## Streams

- ☐ VLC: `rtsp://admin:PASSWORD@<cam>:8554/cam`; without credentials it is rejected.
- ☐ Stream user can watch; cannot log in to the web UI.
- ☐ `STREAM_AUTH=no`: watch without credentials.
- ☐ Home Assistant generic camera / Frigate input works.

## Robustness

- ☐ Power cut while saving camera settings: next boot MediaMTX starts (config restored if needed).
- ☐ 24 h soak on a Pi Zero 2 W and a Pi 4: no memory growth, no throttling warnings, stream still live.
- ☐ Glass-to-glass latency over WebRTC below 500 ms on a LAN.
- ☐ `sudo apt update && sudo apt full-upgrade` works and the camera still streams after a reboot.
