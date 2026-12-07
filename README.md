# MediaMTX OS

Turn a Raspberry Pi with a camera module into a network (IP) camera.

MediaMTX OS is Raspberry Pi OS Lite with [MediaMTX](https://github.com/bluenviron/mediamtx) preinstalled, plus a small web interface for setup. Flash it to an SD card, put your Wi-Fi details in a text file, and power on. The camera then streams over **RTSP, WebRTC and HLS**, so you can watch it in a browser, VLC, Home Assistant, Frigate or any NVR.

- **Stock Raspberry Pi OS Lite** (Debian 13 "Trixie"), built with the official `pi-gen` tool. Updates work as usual with `apt`.
- **Set networking before first boot:** edit `mediamtx-os.txt` on the SD card from any computer. Raspberry Pi Imager's OS customisation also works.
- **Web interface** at `http://<name>.local/`: live view, camera settings, Wi-Fi/Ethernet, passwords, logs.
- **Secure defaults:** no default password, SSH off, streams require a password, services sandboxed.

## Supported hardware

| Image | Boards |
|---|---|
| `…-arm64.img.xz` (recommended) | Raspberry Pi 5, 500, 4, 400, 3B/3B+/3A+, Zero 2 W, CM3/CM4/CM5 |
| `…-armhf.img.xz` | Raspberry Pi 1, 2, Zero, Zero W (also boots on newer boards, but runs slower) |

Cameras: the official Raspberry Pi camera modules (v1, v2, v3 with autofocus and HDR, HQ, Global Shutter) and compatible CSI cameras that Raspberry Pi OS supports without extra drivers. USB webcams are not supported.

The Raspberry Pi 5 has no hardware video encoder, so H.264 is encoded by the CPU. It defaults to 720p at 30 fps, and a cooler is recommended. All other models use the hardware encoder.

## Quick start

1. **Download** the image for your board from the [releases](../../releases) page.
2. **Flash** it with [Raspberry Pi Imager](https://www.raspberrypi.com/software/). Choose *Use custom* and select the `.img.xz`, or add the custom repository URL from the release notes to pick it from the list.
   - Imager's OS customisation (Wi-Fi, host name, SSH) works. Alternatively, skip it and use step 3.
3. **Configure** (optional, recommended). Re-insert the SD card. A drive named `bootfs` appears. Open `mediamtx-os.txt` in a text editor and fill in at least:
   ```ini
   WIFI_SSID=My Home Wi-Fi
   WIFI_PASSWORD=my wifi password
   WIFI_COUNTRY=US
   ADMIN_PASSWORD=choose a password
   ```
   Ethernet works without any configuration.
4. **Boot** the Pi with the camera attached. The first boot takes a minute or two.
5. **Open** `http://mediamtx-XXXX.local/` in a browser. `XXXX` is the last four characters of the board's serial number; the SD card's `mediamtx-os-status.txt` shows the exact name and IP address. If you set `HOSTNAME=garage`, use `http://garage.local/`. If you did not set `ADMIN_PASSWORD`, the page first asks you to choose a password.

## Watching the stream

Log in as user `admin`, or as the optional read-only stream user set on the *System* page.

| Protocol | URL | Use with |
|---|---|---|
| RTSP | `rtsp://<camera>:8554/cam` | VLC, NVRs, Frigate, Home Assistant, ffmpeg |
| WebRTC | `http://<camera>:8889/cam/` | browsers (lowest latency) |
| HLS | `http://<camera>:8888/cam/` | browsers, Apple devices |

The web interface's *Live* page plays the stream without a separate login. To let anyone on your network watch without a password, set `STREAM_AUTH=no` or untick the option on the *System* page.

> Home Assistant: add a *Generic Camera* with stream source `rtsp://admin:PASSWORD@garage.local:8554/cam`. Frigate: use the same URL as an `ffmpeg` input.

## Changing settings later

- **Web interface:** camera (resolution, frame rate, bitrate, orientation, exposure, focus, text overlay), network, host name, time zone, passwords, reboot, shutdown and logs.
- **SD card:** edit `mediamtx-os.txt` again and reboot. Only the settings you changed are applied, so this never undoes changes made in the web interface. `mediamtx-os-status.txt` next to it lists what was applied and any mistakes found.
- **Forgot the password?** Put a new `ADMIN_PASSWORD` in `mediamtx-os.txt` and reboot.

All settings: [docs/configuration.md](docs/configuration.md).

## Security notes

- There is no built-in password. Until you set one, anyone on the network who opens the web page first can choose it. On shared networks, set `ADMIN_PASSWORD` in `mediamtx-os.txt` before the first boot.
- The web interface uses plain HTTP. Use it only on networks you trust, or through a VPN. Don't forward its ports to the internet.
- SSH is off. To enable it, set `SSH=yes` with `SSH_AUTHORIZED_KEY` (or `SSH_PASSWORD`), or use Raspberry Pi Imager.
- Install OS updates with `sudo apt update && sudo apt full-upgrade` over SSH. Automatic background updates are disabled because they cause dropped frames on small boards.

## How it works

On each boot, before the network starts, `mediamtx-os apply-boot` reads `mediamtx-os.txt` and writes NetworkManager profiles, the host name, passwords and camera settings. MediaMTX runs as an unprivileged service. The web interface runs as another unprivileged user and passes every change to a small root helper that validates it. Details: [docs/architecture.md](docs/architecture.md).

## Building

GitHub Actions runs the tests on every push to `main` and on pull requests. Images are built only when a `vX.Y.Z` tag is pushed for a commit on `main`. arm64 builds run natively on arm64 runners; armhf builds run under QEMU. Each image gets a static smoke test, and the arm64 image also gets an end-to-end test in `systemd-nspawn`. Each tag gets a draft release with both images, checksums, build provenance and a Raspberry Pi Imager repository file.

```sh
make test          # unit tests (works on macOS and Linux)
make dev           # web UI on http://127.0.0.1:8080 with a test-pattern stream
make image ARCH=arm64   # local image build (Linux + Docker)
```

More: [docs/development.md](docs/development.md).

## License

MIT, see [LICENSE](LICENSE). Bundled third-party software: [NOTICE.md](NOTICE.md).
