// Package system wraps the operating-system facts and actions MediaMTX OS
// needs: board detection, system information, host name, time zone, SSH and
// camera enumeration.
package system

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

// Board identifies the Raspberry Pi model.
type Board struct {
	Model  string `json:"model"`  // e.g. "Raspberry Pi 4 Model B Rev 1.4"
	SoC    string `json:"soc"`    // e.g. "bcm2711"
	Serial string `json:"serial"` // board serial number (hex)
}

// DetectBoard reads the firmware device tree (normally /proc/device-tree).
func DetectBoard(dtDir string) Board {
	var b Board
	if m, err := os.ReadFile(filepath.Join(dtDir, "model")); err == nil {
		b.Model = strings.TrimSpace(string(bytes.TrimRight(m, "\x00")))
	}
	if s, err := os.ReadFile(filepath.Join(dtDir, "serial-number")); err == nil {
		b.Serial = strings.TrimSpace(string(bytes.TrimRight(s, "\x00")))
	}
	if c, err := os.ReadFile(filepath.Join(dtDir, "compatible")); err == nil {
		b.SoC = socFromCompatible(c)
	}
	return b
}

// socFromCompatible picks the Broadcom SoC from the NUL-separated
// "compatible" list, e.g. "raspberrypi,4-model-b\0brcm,bcm2711\0".
func socFromCompatible(c []byte) string {
	for _, entry := range bytes.Split(c, []byte{0}) {
		s := string(entry)
		if strings.HasPrefix(s, "brcm,bcm") {
			soc := strings.TrimPrefix(s, "brcm,")
			// The Zero 2 W reports bcm2837 (via rp3a0 / bcm2710 aliases).
			if soc == "bcm2710" {
				soc = "bcm2837"
			}
			return soc
		}
	}
	return ""
}

// CameraProfile is a sensible default stream for a board.
type CameraProfile struct {
	Name    string
	Width   int
	Height  int
	FPS     float64
	Bitrate int // bits per second
	Codec   string
}

// ProfileFor returns the default camera profile for a SoC.
func ProfileFor(soc string) CameraProfile {
	switch soc {
	case "bcm2712": // Pi 5 / 500 / CM5: no hardware encoder, software H.264
		return CameraProfile{Name: soc, Width: 1280, Height: 720, FPS: 30, Bitrate: 3_000_000, Codec: "auto"}
	case "bcm2711": // Pi 4 / 400 / CM4
		return CameraProfile{Name: soc, Width: 1920, Height: 1080, FPS: 30, Bitrate: 5_000_000, Codec: "auto"}
	case "bcm2837": // Pi 3, 3+, Zero 2 W, CM3
		return CameraProfile{Name: soc, Width: 1920, Height: 1080, FPS: 30, Bitrate: 4_000_000, Codec: "auto"}
	case "bcm2835", "bcm2836": // Pi 1, Zero, Zero W, Pi 2
		return CameraProfile{Name: soc, Width: 1280, Height: 720, FPS: 30, Bitrate: 2_500_000, Codec: "auto"}
	}
	return CameraProfile{Name: "generic", Width: 1280, Height: 720, FPS: 30, Bitrate: 3_000_000, Codec: "auto"}
}

// UniqueHostname returns "<prefix>-xxxx" using the last four hex digits of
// the board serial number (or "" if unknown).
func UniqueHostname(prefix, serial string) string {
	s := strings.ToLower(strings.TrimLeft(serial, "0"))
	var hex strings.Builder
	for _, r := range s {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') {
			hex.WriteRune(r)
		}
	}
	h := hex.String()
	if len(h) < 4 {
		return ""
	}
	return prefix + "-" + h[len(h)-4:]
}
