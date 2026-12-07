# Architecture

MediaMTX OS is Raspberry Pi OS Lite built with the official `pi-gen` tool (`stage0`–`stage2`), plus one extra stage, [`stage-mediamtx/`](../stage-mediamtx). The stage installs:

- **MediaMTX**, the release binary pinned in `versions.env`. Its embedded `rpiCamera` source bundles libcamera.
- **`mediamtx-os`**, a single static Go binary with several subcommands, and its systemd units.
- Appliance tuning: hardware watchdog, bounded journal, no periodic apt jobs, Wi-Fi power saving off.

## Components

| Unit | Runs as | Purpose |
|---|---|---|
| `mediamtx-os-apply.service` | root, oneshot, very early | Applies `/boot/firmware/mediamtx-os.txt` before NetworkManager starts |
| `mediamtx.service` | `mediamtx` (groups `video`, `render`) | The streaming server. `ExecStartPre=+mediamtx-os mtx-precheck` restores a valid config if needed |
| `mediamtx-os-web.socket` + `.service` | `mtxweb`, no capabilities | Web UI on port 80. systemd opens the port and hands it over |
| `mediamtx-os-agent.socket` + `.service` | root | Privileged helper, reachable only by root and `mtxweb` on `/run/mediamtx-os/agent.sock` |
| `mediamtx-os-wifi-country.service` | root, oneshot | Re-applies the Wi-Fi regulatory domain once `wlan0` exists (on first boot it can appear after the applier ran) |
| `mediamtx-os-status.service` | root, oneshot | After the network is online, adds IP addresses and URLs to `mediamtx-os-status.txt` |

## Boot sequence

```
local-fs.target
 └─ mediamtx-os-apply          (DefaultDependencies=no, Before=network-pre.target)
      1. first boot: board-specific camera defaults, unique host name mediamtx-XXXX
      2. read mediamtx-os.txt; if its SHA-256 changed, diff every setting group
         against /var/lib/mediamtx-os/state.json (hashes only, no secrets)
      3. apply changed groups: country → wifi → eth → hostname → timezone →
         admin password → stream access → camera → ssh
      4. write /run/mediamtx-os/status.json and /boot/firmware/mediamtx-os-status.txt
 ├─ NetworkManager             reads our keyfiles (+ netplan/cloud-init ones)
 ├─ cloud-init                 Raspberry Pi Imager customisation (first boot)
 ├─ mediamtx                   precheck → serve rtsp/hls/webrtc
 ├─ sockets: web :80, agent    services start on first connection
 └─ network-online → mediamtx-os-status
```

## Privilege model

- **MediaMTX:**
  - Can read `/etc/mediamtx/mediamtx.yml` (0640 `root:mediamtx`) but not write it.
  - Needs the `video` group for the camera and the H.264 encoder. Without it, MediaMTX silently falls back to software encoding.
- **Web UI (`mtxweb`):**
  - Can read `admin.json` (0640 `root:mtxweb`) to check logins, call the agent, and call the MediaMTX API on loopback.
  - Has no device access, no capabilities, and a strict seccomp and filesystem sandbox.
- **Agent (root):**
  - Exposes a small typed JSON API.
  - Verifies the peer with `SO_PEERCRED`, rejects unknown JSON fields, validates every value with the same validators as the boot file, and runs commands as argument lists (never a shell).
  - Writes only fixed paths.
  - If the web process is compromised, the attacker gains only what the administrator could do in the UI: there is no generic file write or command execution, and `runOn*` hooks cannot be injected into MediaMTX.
- **Localhost and the MediaMTX API:**
  - MediaMTX allows anonymous `api`, `read` and `playback` from localhost. The web UI's status calls and its `/webrtc/` and `/hls/` proxies rely on this.
  - Remote clients need the admin password, the optional viewer account, or public access enabled.
  - Nobody may publish.

## Passwords

`SetAdminPassword` (in `internal/ops`) is the only code path that changes the admin password. The boot file, the setup page, the change-password page and `mediamtx-os passwd` all use it. It:

1. Hashes the password with argon2id and stores it in `/etc/mediamtx-os/admin.json`. It increments the epoch there, which logs out every existing session.
2. Regenerates MediaMTX's `authInternalUsers` with the `sha256:` credential format. MediaMTX checks credentials on every request without caching, so argon2 would be too slow for it on a Pi Zero.

Plaintext passwords are never written to `mediamtx.yml`.

## Editing `mediamtx.yml` safely

MediaMTX hot-reloads its config file, but **exits** if a reload hits an invalid file. Every change goes through `internal/mtxconf.Writer`, which:

1. Edits only the managed keys with the yaml.v3 node API, so comments and hand-added keys are preserved.
2. Validates the result with `mediamtx --validate-conf`.
3. Waits until at least 1.1 s have passed since the previous write. MediaMTX's file watcher ignores changes within 1 s of a reload.
4. Installs the file with an atomic rename.
5. Reads the values back through the API, touching the file again if the reload was missed.
6. Saves a last-good copy, which `mtx-precheck` restores if the live file is ever broken.

## Network ownership

- Profiles are NetworkManager keyfiles `mediamtx-os-wifi` and `mediamtx-os-eth` in `/etc/NetworkManager/system-connections` (0600 root, `autoconnect-priority=10`).
- They are generated by `nmcli --offline`, which needs no daemon (the applier runs before NetworkManager) and handles all escaping.
- We never run `nmcli connection add/modify` against the daemon: on Raspberry Pi OS, profiles created that way are persisted to `/etc/netplan`.
- Profiles that cloud-init/Imager generate via netplan have priority 0 and keep working as a fallback.
- Live changes from the web UI back up the old keyfile and activate the new one with a 45 s timeout. On failure they restore the old keyfile.

## Files

| Path | Owner / mode | Content |
|---|---|---|
| `/boot/firmware/mediamtx-os.txt` | FAT | User configuration |
| `/boot/firmware/mediamtx-os-status.txt` | FAT | Result of the last apply + network info |
| `/etc/mediamtx/mediamtx.yml` | root:mediamtx 0640 | Live MediaMTX config |
| `/usr/share/mediamtx-os/mediamtx.yml.default` | 0644 | Pristine config (last-resort restore) |
| `/etc/mediamtx-os/admin.json` | root:mtxweb 0640 | argon2id hash + session epoch |
| `/var/lib/mediamtx-os/state.json` | root 0600 | Per-group hashes of the applied boot settings |
| `/var/lib/mediamtx-os/stream-auth.json` | root 0600 | Stream policy (sha256 credentials) |
| `/var/lib/mediamtx-os/mediamtx.yml.last-good` | root 0600 | Last validated config |
| `/var/lib/mediamtx-os/wifi-country` | root | Country for the late `iw reg set` |
| `/var/lib/mediamtx-os-web/session.key` | mtxweb 0600 | HMAC key for session cookies |
| `/etc/mediamtx-os-release` | 0644 | Build info (versions, git SHA, repo URL) |

## Source layout

| Package | Responsibility |
|---|---|
| `cmd/mediamtx-os` | Subcommands |
| `internal/bootcfg` | Decoding and parsing `mediamtx-os.txt`, key schema |
| `internal/apply` | Boot-time orchestration, state, status file |
| `internal/ops` | All state-changing operations (shared by applier and agent) |
| `internal/netcfg` | NetworkManager keyfiles, Wi-Fi country / rfkill |
| `internal/mtxconf` | `mediamtx.yml` editing, validation and the safe writer |
| `internal/mtxapi` | MediaMTX API client |
| `internal/system` | Board detection, system info, host name, time zone, SSH, cameras |
| `internal/auth` | Password hashing, admin store, sessions, CSRF, rate limiting, Host check |
| `internal/agent` | Root helper API (server, client, in-memory fake) |
| `internal/web` | Web UI server, live-view proxy, embedded single-page app |
