package system

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mediamtx-os/internal/execx"
)

// Camera is a camera detected by libcamera.
type Camera struct {
	Index     int      `json:"index"`
	Sensor    string   `json:"sensor"`
	MaxWidth  int      `json:"maxWidth"`
	MaxHeight int      `json:"maxHeight"`
	Modes     []string `json:"modes,omitempty"`
}

var (
	reCamLine  = regexp.MustCompile(`^\s*(\d+)\s*:\s*(\S+)\s*\[(\d+)x(\d+)`)
	reModeLine = regexp.MustCompile(`(\d+x\d+) \[([\d.]+) fps`)
)

// ParseCameraList parses `rpicam-hello --list-cameras` output.
func ParseCameraList(out string) []Camera {
	var cams []Camera
	for _, line := range strings.Split(out, "\n") {
		if m := reCamLine.FindStringSubmatch(line); m != nil {
			idx, _ := strconv.Atoi(m[1])
			w, _ := strconv.Atoi(m[3])
			h, _ := strconv.Atoi(m[4])
			cams = append(cams, Camera{Index: idx, Sensor: m[2], MaxWidth: w, MaxHeight: h})
			continue
		}
		if len(cams) == 0 {
			continue
		}
		for _, m := range reModeLine.FindAllStringSubmatch(line, -1) {
			c := &cams[len(cams)-1]
			c.Modes = append(c.Modes, m[1]+"@"+m[2])
		}
	}
	return cams
}

// CameraLister caches camera enumeration (it takes a second or two).
type CameraLister struct {
	Run execx.Runner
	TTL time.Duration

	mu      sync.Mutex
	cached  []Camera
	err     error
	fetched time.Time
}

// List returns the detected cameras.
func (l *CameraLister) List(ctx context.Context) ([]Camera, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ttl := l.TTL
	if ttl == 0 {
		ttl = time.Minute
	}
	if !l.fetched.IsZero() && time.Since(l.fetched) < ttl {
		return l.cached, l.err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := l.Run.Run(ctx, nil, "rpicam-hello", "--list-cameras")
	l.cached, l.err, l.fetched = ParseCameraList(string(out)), err, time.Now()
	if len(l.cached) > 0 {
		l.err = nil
	}
	return l.cached, l.err
}
