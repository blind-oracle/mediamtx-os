# Development

## Requirements

- Go (the version in `go.mod`).
- To build images locally: a Linux host with Docker. For armhf on x86 you also need `qemu-user-static` and `binfmt-support`.
- Optional: `shellcheck`, `golangci-lint`, `ffmpeg` (test pattern for `make dev`), and `nmcli` (keyfile round-trip tests).

## Everyday loop

```sh
make test       # unit tests (macOS and Linux)
make lint       # gofmt, go vet, pi-gen stage checks, shellcheck/golangci-lint if installed
make dev        # web UI at http://127.0.0.1:8080 with an in-memory fake agent and a
                # local MediaMTX publishing an ffmpeg test pattern as "cam"
```

`make dev` runs `mediamtx-os web --agent=fake`. The fake agent keeps settings in memory, so you can work on the UI without a Raspberry Pi. The UI is plain HTML, CSS and JS in `internal/web/static/`, embedded into the binary; there is no build step.

## Tests

| Command | What it covers |
|---|---|
| `make test` | All unit tests: parser edge cases (CRLF, BOM, UTF-16, RTF, smart quotes, …), apply planning against a fake system, YAML edits, auth, agent validation, web handlers and proxy |
| `make fuzz` | Fuzzes the `mediamtx-os.txt` parser |
| `make test-integration` | The config writer against the real MediaMTX binary: `--validate-conf`, hot reload with the debounce workaround, stream authentication from a non-loopback address, precheck restore |
| `make test-nmcli` | Generates and re-reads NetworkManager keyfiles for awkward SSIDs and passwords with the real `nmcli --offline` |
| `make smoke` | Loop-mounts a built image and checks files, permissions, enabled units and versions, and runs the shipped binaries in a chroot |
| `make e2e` | Runs the real boot applier, MediaMTX, agent and web UI inside the arm64 image with `systemd-nspawn` (`tests/e2e/inside.sh`) |

CI runs all of these. `smoke` and `e2e` run on the freshly built images.

## Building images

```sh
make stage-files ARCH=arm64   # MediaMTX tarball (checksum-verified) + cross-compiled mediamtx-os
make image ARCH=arm64         # pi-gen in Docker; output in out/
make smoke ARCH=arm64
```

How it fits together:

- `scripts/stage-files.sh` writes the generated inputs into `stage-mediamtx/` (they are git-ignored): the MediaMTX release tarball, the `mediamtx-os` binary and `build-info.env`.
- pi-gen mounts the stage directory into its container, so files are copied, never symlinked.
- `00-run.sh` scripts run on the build host with `${ROOTFS_DIR}`. `01-run-chroot.sh` scripts run inside the image.
- pi-gen silently skips `*-run.sh` files without the executable bit. `make check-stage` catches that; after adding a script, run `git update-index --chmod=+x <file>`.

In CI (`.github/workflows/build-image.yml`):

- Images are built only for `v*` tags, and only if the tagged commit is on `main`. Pushes to `main` and pull requests run the tests only.
- Both images are built with [`usimd/pi-gen-action`](https://github.com/usimd/pi-gen-action) at the pi-gen tag pinned in `versions.env`.
- arm64 runs natively on `ubuntu-24.04-arm`. armhf runs on x86 under QEMU and takes 1.5–2.5 hours.
- GitHub's arm64 runners are free for public repositories. For private ones, change `runner` in `ci.yml`.

## Pinned versions

`versions.env` pins:

- the MediaMTX release, with the SHA-256 of every asset (downloads fail closed on mismatch);
- the pi-gen tags matching the official Raspberry Pi OS release.

`.github/workflows/bump-deps.yml` runs weekly and opens a pull request when either changes. See the workflow file for the optional GitHub App setup that lets those PRs trigger CI. Dependabot keeps the GitHub Actions (pinned by commit SHA) and Go modules current.

## Releasing

1. Make sure the tests on `main` are green.
2. Tag a commit on `main`: `git tag v0.1.0 && git push origin v0.1.0`. To try an image build without a real release, push a pre-release tag such as `v0.1.0-rc.1` and delete its draft release afterwards.
3. CI builds both images and creates a **draft** release with:
   - the images and their `.os.json` (Imager metadata) and `.info` (package list);
   - `rpi-imager.json`;
   - `SHA256SUMS`;
   - standalone `mediamtx-os` binaries;
   - build provenance attestations.
4. Run the hardware checks in [release-checklist.md](release-checklist.md), then publish the draft. Users can then add `https://github.com/<owner>/<repo>/releases/latest/download/rpi-imager.json` as a custom repository in Raspberry Pi Imager.

## Useful commands on a device

```sh
sudo journalctl -u mediamtx-os-apply -b     # what the boot applier did
sudo journalctl -u mediamtx -f              # MediaMTX log
sudo mediamtx-os apply-boot --dry-run       # validate mediamtx-os.txt without applying
sudo mediamtx-os passwd                     # reset the admin password
curl -s http://127.0.0.1:9997/v3/paths/get/cam | jq   # MediaMTX API (localhost only)
```
