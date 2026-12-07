// Package paths holds the well-known file locations used on the device.
//
// Every path is a variable (not a constant) so tests and the local dev loop can
// point them at a temporary directory.
package paths

var (
	// BootDir is the FAT boot partition, editable from any computer.
	BootDir = "/boot/firmware"

	// StateDir holds state owned by the root components (boot applier, agent).
	StateDir = "/var/lib/mediamtx-os"
	// EtcDir holds configuration readable by the web UI (group mtxweb).
	EtcDir = "/etc/mediamtx-os"
	// RunDir holds runtime files (agent socket, status).
	RunDir = "/run/mediamtx-os"

	// MediaMTXConfig is the live MediaMTX configuration (hot-reloaded).
	MediaMTXConfig = "/etc/mediamtx/mediamtx.yml"
	// MediaMTXDefault is the pristine configuration shipped in the image.
	MediaMTXDefault = "/usr/share/mediamtx-os/mediamtx.yml.default"
	// MediaMTXBinary is used for --validate-conf.
	MediaMTXBinary = "/usr/local/bin/mediamtx"
	// MediaMTXAPI is the local MediaMTX control API.
	MediaMTXAPI = "http://127.0.0.1:9997"

	// AgentSocket is the root helper's Unix socket.
	AgentSocket = "/run/mediamtx-os/agent.sock"

	// ReleaseFile describes the build (os-release style).
	ReleaseFile = "/etc/mediamtx-os-release"

	// NMConnDir holds NetworkManager keyfiles.
	NMConnDir = "/etc/NetworkManager/system-connections"
	// NMStateFile is NetworkManager's persistent radio state.
	NMStateFile = "/var/lib/NetworkManager/NetworkManager.state"
	// RfkillStateDir is where systemd-rfkill persists soft-block state.
	RfkillStateDir = "/var/lib/systemd/rfkill"

	// DeviceTree is the firmware device tree (model, compatible, serial).
	DeviceTree = "/proc/device-tree"

	// ZoneinfoDir is the tzdata directory.
	ZoneinfoDir = "/usr/share/zoneinfo"

	// Root is prepended to /etc files edited directly (hostname, hosts, timezone).
	Root = "/"
)

// Boot partition file names.
const (
	BootConfigName = "mediamtx-os.txt"
	BootStatusName = "mediamtx-os-status.txt"
	BootResetName  = "mediamtx-os.reset"
)

// File names inside StateDir / EtcDir.
const (
	StateFileName      = "state.json"
	StreamAuthFileName = "stream-auth.json"
	LastGoodName       = "mediamtx.yml.last-good"
	AdminFileName      = "admin.json"
	ApplyStatusName    = "status.json"
)

// Join is a tiny helper so callers do not need path/filepath for the common case.
func Join(dir, name string) string {
	if dir == "" {
		return name
	}
	if dir[len(dir)-1] == '/' {
		return dir + name
	}
	return dir + "/" + name
}

// AdminFile returns the admin credential store path.
func AdminFile() string { return Join(EtcDir, AdminFileName) }

// StateFile returns the boot applier state path.
func StateFile() string { return Join(StateDir, StateFileName) }

// StreamAuthFile returns the stream credential state path.
func StreamAuthFile() string { return Join(StateDir, StreamAuthFileName) }

// LastGoodConfig returns the last known-good MediaMTX config path.
func LastGoodConfig() string { return Join(StateDir, LastGoodName) }

// ApplyStatusFile returns the machine-readable result of the last boot apply.
func ApplyStatusFile() string { return Join(RunDir, ApplyStatusName) }
