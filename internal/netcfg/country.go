package netcfg

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mediamtx-os/internal/execx"
	"mediamtx-os/internal/fsutil"
)

// Radio controls the Wi-Fi regulatory domain and rfkill state.
type Radio struct {
	Run execx.Runner
	// NMStateFile is /var/lib/NetworkManager/NetworkManager.state.
	NMStateFile string
	// RfkillStateDir is /var/lib/systemd/rfkill.
	RfkillStateDir string
}

// SetCountry sets the Wi-Fi regulatory domain persistently (kernel command
// line, via raspi-config) and for the running kernel, then unblocks Wi-Fi.
func (r *Radio) SetCountry(ctx context.Context, cc string) error {
	_, err := r.Run.Run(ctx, nil, "raspi-config", "nonint", "do_wifi_country", cc)
	// raspi-config only rewrites an existing WirelessEnabled line; make sure
	// the radio is enabled whatever happened above.
	if eerr := r.EnableWireless(ctx); err == nil {
		err = eerr
	}
	return err
}

// SetRuntimeCountry sets the regulatory domain of the running kernel only
// (used once wlan0 has appeared).
func (r *Radio) SetRuntimeCountry(ctx context.Context, cc string) error {
	_, err := r.Run.Run(ctx, nil, "iw", "reg", "set", cc)
	return err
}

var reWirelessEnabled = regexp.MustCompile(`(?m)^WirelessEnabled=.*$`)

// EnableWireless clears persistent and current Wi-Fi soft blocks. pi-gen
// writes WirelessEnabled=false when the image is built without a country.
func (r *Radio) EnableWireless(ctx context.Context) error {
	if err := r.fixNMState(); err != nil {
		return err
	}
	if matches, _ := filepath.Glob(filepath.Join(r.RfkillStateDir, "*:wlan")); len(matches) > 0 {
		for _, m := range matches {
			_ = os.WriteFile(m, []byte("0\n"), 0o644)
		}
	}
	_, _ = r.Run.Run(ctx, nil, "rfkill", "unblock", "wifi")
	return nil
}

func (r *Radio) fixNMState() error {
	b, err := fsutil.ReadFileIfExists(r.NMStateFile)
	if err != nil {
		return err
	}
	s := string(b)
	switch {
	case reWirelessEnabled.MatchString(s):
		s = reWirelessEnabled.ReplaceAllString(s, "WirelessEnabled=true")
	case strings.Contains(s, "[main]"):
		s = strings.Replace(s, "[main]", "[main]\nWirelessEnabled=true", 1)
	default:
		s = "[main]\nWirelessEnabled=true\n" + s
	}
	if s == string(b) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(r.NMStateFile), 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(r.NMStateFile, []byte(s), 0o644, fsutil.Owner{})
}
