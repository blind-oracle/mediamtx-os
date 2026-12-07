# Third-party software

MediaMTX OS images contain third-party software under its own licenses:

| Component | License | Source |
|---|---|---|
| Raspberry Pi OS (Debian packages) | various; see `/usr/share/doc/*/copyright` in the image and the `.info` package list attached to each release | https://www.raspberrypi.com/software/ |
| pi-gen (build tool, not shipped) | BSD-3-Clause | https://github.com/RPi-Distro/pi-gen |
| MediaMTX | MIT (`/usr/share/doc/mediamtx/LICENSE` in the image) | https://github.com/bluenviron/mediamtx |
| mediamtx-rpicamera (embedded in MediaMTX) | MIT | https://github.com/bluenviron/mediamtx-rpicamera |
| libcamera (embedded in mediamtx-rpicamera) | LGPL-2.1-or-later | https://git.libcamera.org/libcamera/libcamera.git |

The `mediamtx-os` binary is built from this repository (MIT) and uses these Go modules:

| Module | License |
|---|---|
| go.yaml.in/yaml/v3 | MIT and Apache-2.0 |
| golang.org/x/crypto, golang.org/x/sys, golang.org/x/term | BSD-3-Clause |
