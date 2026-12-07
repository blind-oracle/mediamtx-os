package netcfg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mediamtx-os/internal/execx"
	"mediamtx-os/internal/fsutil"
)

// Manager writes and activates our NetworkManager profiles.
type Manager struct {
	Run execx.Runner
	// Dir is the keyfile directory (/etc/NetworkManager/system-connections).
	Dir string
}

// KeyfilePath returns the keyfile path for a profile name.
func (m *Manager) KeyfilePath(name string) string {
	return filepath.Join(m.Dir, name+".nmconnection")
}

// Render runs `nmcli --offline` and returns the keyfile contents.
func (m *Manager) Render(ctx context.Context, args []string) ([]byte, error) {
	out, err := m.Run.Run(ctx, nil, "nmcli", append([]string{"--offline"}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("generate NetworkManager profile: %w", err)
	}
	if !bytes.Contains(out, []byte("[connection]")) {
		return nil, errors.New("generate NetworkManager profile: unexpected nmcli output")
	}
	return out, nil
}

// Write renders and atomically writes a keyfile (0600 root: NetworkManager
// silently ignores keyfiles with other permissions).
func (m *Manager) Write(ctx context.Context, name string, args []string) error {
	content, err := m.Render(ctx, args)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(m.KeyfilePath(name), content, 0o600, fsutil.Owner{User: "root", Group: "root"})
}

// Remove deletes a keyfile; a missing file is not an error. It reports
// whether a file was removed.
func (m *Manager) Remove(name string) (bool, error) {
	err := os.Remove(m.KeyfilePath(name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Load tells a running NetworkManager to (re)read a keyfile. If the file no
// longer exists, NetworkManager drops the profile.
func (m *Manager) Load(ctx context.Context, name string) error {
	_, err := m.Run.Run(ctx, nil, "nmcli", "connection", "load", m.KeyfilePath(name))
	return err
}

// Up activates a profile and waits up to timeout for it to connect.
func (m *Manager) Up(ctx context.Context, name string, timeout time.Duration) error {
	secs := fmt.Sprintf("%d", int(timeout.Seconds()))
	_, err := m.Run.Run(ctx, nil, "nmcli", "-w", secs, "connection", "up", "id", name)
	return err
}

// Down deactivates a profile (best effort).
func (m *Manager) Down(ctx context.Context, name string) {
	_, _ = m.Run.Run(ctx, nil, "nmcli", "connection", "down", "id", name)
}

// ApplyLive replaces a profile on a running system and activates it. If the
// connection does not come up within timeout, the previous keyfile is
// restored (or the new one removed) and re-activated, so a typo in the web UI
// cannot lock the user out.
func (m *Manager) ApplyLive(ctx context.Context, name string, args []string, timeout time.Duration) error {
	prev, err := fsutil.ReadFileIfExists(m.KeyfilePath(name))
	if err != nil {
		return err
	}
	if args == nil {
		if _, err := m.Remove(name); err != nil {
			return err
		}
		return m.Load(ctx, name)
	}
	if err := m.Write(ctx, name, args); err != nil {
		return err
	}
	if err := m.Load(ctx, name); err != nil {
		return m.rollback(ctx, name, prev, err)
	}
	if err := m.Up(ctx, name, timeout); err != nil {
		return m.rollback(ctx, name, prev, err)
	}
	return nil
}

func (m *Manager) rollback(ctx context.Context, name string, prev []byte, cause error) error {
	var rbErr error
	if prev != nil {
		rbErr = fsutil.WriteFileAtomic(m.KeyfilePath(name), prev, 0o600, fsutil.Owner{User: "root", Group: "root"})
	} else {
		_, rbErr = m.Remove(name)
	}
	if rbErr == nil {
		rbErr = m.Load(ctx, name)
	}
	if prev != nil && rbErr == nil {
		// Re-activate the old profile in the background; do not wait.
		_, _ = m.Run.Run(ctx, nil, "nmcli", "-w", "0", "connection", "up", "id", name)
	}
	if rbErr != nil {
		return fmt.Errorf("%w (rollback also failed: %v)", cause, rbErr)
	}
	return &RolledBackError{Cause: cause}
}

// RolledBackError reports that a live change failed and was reverted.
type RolledBackError struct{ Cause error }

func (e *RolledBackError) Error() string {
	return "the new settings did not connect, so the previous settings were restored: " + e.Cause.Error()
}

func (e *RolledBackError) Unwrap() error { return e.Cause }

// AccessPoint is one Wi-Fi scan result.
type AccessPoint struct {
	SSID     string `json:"ssid"`
	Signal   int    `json:"signal"`
	Security string `json:"security"`
	Channel  string `json:"channel"`
	InUse    bool   `json:"inUse"`
}

// Scan lists visible Wi-Fi networks (needs a running NetworkManager).
func (m *Manager) Scan(ctx context.Context) ([]AccessPoint, error) {
	out, err := m.Run.Run(ctx, nil, "nmcli", "-t", "-e", "yes", "-f", "IN-USE,SSID,SIGNAL,SECURITY,CHAN", "device", "wifi", "list", "--rescan", "yes")
	if err != nil {
		return nil, err
	}
	return ParseScan(out), nil
}

// ParseScan parses `nmcli -t -e yes -f IN-USE,SSID,SIGNAL,SECURITY,CHAN dev wifi list`.
// Duplicate SSIDs (multiple BSSIDs) are merged, keeping the strongest.
func ParseScan(out []byte) []AccessPoint {
	var aps []AccessPoint
	index := map[string]int{}
	for _, line := range strings.Split(string(out), "\n") {
		f := SplitTerse(line)
		if len(f) < 5 || f[1] == "" {
			continue
		}
		var sig int
		fmt.Sscanf(f[2], "%d", &sig)
		ap := AccessPoint{InUse: f[0] == "*", SSID: f[1], Signal: sig, Security: f[3], Channel: f[4]}
		if i, ok := index[ap.SSID]; ok {
			if ap.Signal > aps[i].Signal {
				ap.InUse = ap.InUse || aps[i].InUse
				aps[i] = ap
			} else if ap.InUse {
				aps[i].InUse = true
			}
			continue
		}
		index[ap.SSID] = len(aps)
		aps = append(aps, ap)
	}
	return aps
}

// SplitTerse splits one line of `nmcli -t -e yes` output on unescaped colons.
func SplitTerse(line string) []string {
	if line == "" {
		return nil
	}
	var fields []string
	var cur strings.Builder
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '\\' && i+1 < len(line) {
			cur.WriteByte(line[i+1])
			i++
			continue
		}
		if c == ':' {
			fields = append(fields, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	return append(fields, cur.String())
}

// DeviceState is a network interface as seen by NetworkManager.
type DeviceState struct {
	Device     string `json:"device"`
	Type       string `json:"type"`
	State      string `json:"state"`
	Connection string `json:"connection"`
}

// Devices lists network devices (needs a running NetworkManager).
func (m *Manager) Devices(ctx context.Context) ([]DeviceState, error) {
	out, err := m.Run.Run(ctx, nil, "nmcli", "-t", "-e", "yes", "-f", "DEVICE,TYPE,STATE,CONNECTION", "device", "status")
	if err != nil {
		return nil, err
	}
	var devs []DeviceState
	for _, line := range strings.Split(string(out), "\n") {
		f := SplitTerse(line)
		if len(f) < 4 || f[1] == "loopback" {
			continue
		}
		devs = append(devs, DeviceState{Device: f[0], Type: f[1], State: f[2], Connection: f[3]})
	}
	return devs, nil
}
