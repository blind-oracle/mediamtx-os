package apply

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mediamtx-os/internal/fsutil"
	"mediamtx-os/internal/system"
)

// NetworkSummary is appended to the boot status file once the network is up.
type NetworkSummary struct {
	Hostname  string
	Addresses []system.Address
}

// RenderStatus renders the human-readable status file for the boot partition.
func RenderStatus(version string, r *Result, net *NetworkSummary) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "MediaMTX OS %s — settings applied %s\n", version, r.At.Local().Format("2006-01-02 15:04:05 MST"))
	sb.WriteString("This file is written by the camera at every boot. Edit mediamtx-os.txt, not this file.\n\n")
	for _, l := range r.Lines {
		fmt.Fprintf(&sb, "%-8s%s\n", "["+string(l.Level)+"]", l.Msg)
	}
	if r.Errors > 0 {
		fmt.Fprintf(&sb, "\n%d problem(s) found. Fix them in mediamtx-os.txt and restart the camera.\n", r.Errors)
	}
	if net != nil {
		sb.WriteString("\nNetwork:\n")
		var v4 []string
		for _, a := range net.Addresses {
			fmt.Fprintf(&sb, "  %-6s %s\n", a.Iface, a.CIDR)
			if !a.IPv6 {
				v4 = append(v4, a.IP)
			}
		}
		if len(net.Addresses) == 0 {
			sb.WriteString("  not connected\n")
		}
		sb.WriteString("\nOpen the web UI at:\n")
		if net.Hostname != "" {
			fmt.Fprintf(&sb, "  http://%s.local/\n", net.Hostname)
		}
		for _, ip := range v4 {
			fmt.Fprintf(&sb, "  http://%s/\n", ip)
		}
		if len(v4) > 0 {
			fmt.Fprintf(&sb, "\nStream: rtsp://%s:8554/cam  (user admin)\n", v4[0])
		}
	}
	return strings.ReplaceAll(sb.String(), "\n", "\r\n") // readable in Notepad too
}

// WriteStatus writes status.json (for later re-rendering) and the boot status file.
func WriteStatus(jsonPath, bootPath, version string, r *Result, net *NetworkSummary) error {
	if jsonPath != "" {
		if err := os.MkdirAll(filepath.Dir(jsonPath), 0o755); err == nil {
			b, _ := json.MarshalIndent(r, "", "  ")
			_ = fsutil.WriteFileAtomic(jsonPath, b, 0o644, fsutil.Owner{})
		}
	}
	if bootPath == "" {
		return nil
	}
	return fsutil.WriteFileAtomicBestEffortOwner(bootPath, []byte(RenderStatus(version, r, net)))
}

// ReadStatus reads status.json written by WriteStatus.
func ReadStatus(jsonPath string) (*Result, error) {
	b, err := os.ReadFile(jsonPath)
	if err != nil {
		return nil, err
	}
	var r Result
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	if r.At.IsZero() {
		r.At = time.Now()
	}
	return &r, nil
}
