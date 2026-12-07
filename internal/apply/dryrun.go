package apply

import (
	"context"
	"fmt"

	"mediamtx-os/internal/mtxconf"
	"mediamtx-os/internal/netcfg"
	"mediamtx-os/internal/system"
)

// Recorder is a System that changes nothing and records what would be done.
// It backs `apply-boot --dry-run` and the unit tests.
type Recorder struct {
	BoardInfo system.Board
	Hostname  string
	DefHost   string
	Zoneinfo  string
	Cam       mtxconf.Camera
	// Fail makes the named action return an error (tests).
	Fail map[string]error

	Actions []string
}

func (r *Recorder) rec(action, format string, args ...any) error {
	r.Actions = append(r.Actions, action+": "+fmt.Sprintf(format, args...))
	return r.Fail[action]
}

// SetCountry implements System.
func (r *Recorder) SetCountry(_ context.Context, cc string) error {
	return r.rec("country", "%q", cc)
}

// WriteWifi implements System.
func (r *Recorder) WriteWifi(_ context.Context, w *netcfg.Wifi) error {
	if w == nil {
		return r.rec("wifi", "remove")
	}
	return r.rec("wifi", "ssid=%q security=%s hidden=%v psk=%v ipv4=%s", w.SSID, w.Security, w.Hidden, w.PSK != "", describeIPv4(w.IPv4))
}

// WriteEth implements System.
func (r *Recorder) WriteEth(_ context.Context, e *netcfg.Eth) error {
	if e == nil {
		return r.rec("eth", "remove")
	}
	return r.rec("eth", "ipv4=%s gw=%v dns=%v", describeIPv4(e.IPv4), e.IPv4.Gateway, e.IPv4.DNS)
}

// SetHostname implements System.
func (r *Recorder) SetHostname(_ context.Context, name string) error {
	if err := r.rec("hostname", "%s", name); err != nil {
		return err
	}
	r.Hostname = name
	return nil
}

// SetTimezone implements System.
func (r *Recorder) SetTimezone(_ context.Context, tz string) error {
	return r.rec("timezone", "%s", tz)
}

// SetAdminPassword implements System.
func (r *Recorder) SetAdminPassword(_ context.Context, _ string, initial bool) error {
	return r.rec("admin", "set (initial=%v)", initial)
}

// SetStreamAccess implements System.
func (r *Recorder) SetStreamAccess(_ context.Context, public bool, user, _ string) error {
	return r.rec("stream", "public=%v viewer=%q", public, user)
}

// UpdateCamera implements System.
func (r *Recorder) UpdateCamera(_ context.Context, fn func(*mtxconf.Camera) error) error {
	c := r.Cam
	if c.Width == 0 {
		c = mtxconf.DefaultCamera()
	}
	if err := fn(&c); err != nil {
		return err
	}
	if err := c.Validate(r.BoardInfo.SoC); err != nil {
		return err
	}
	if err := r.rec("camera", "%dx%d@%g %dbps codec=%s hflip=%v vflip=%v", c.Width, c.Height, c.FPS, c.Bitrate, c.Codec, c.HFlip, c.VFlip); err != nil {
		return err
	}
	r.Cam = c
	return nil
}

// ConfigureSSH implements System.
func (r *Recorder) ConfigureSSH(_ context.Context, cfg *system.SSH) error {
	if cfg == nil {
		return r.rec("ssh", "disable")
	}
	return r.rec("ssh", "user=%s keys=%d password=%v", cfg.User, len(cfg.Keys), cfg.Password != "")
}

// Board implements System.
func (r *Recorder) Board() system.Board { return r.BoardInfo }

// CurrentHostname implements System.
func (r *Recorder) CurrentHostname() string { return r.Hostname }

// DefaultHostname implements System.
func (r *Recorder) DefaultHostname() string { return r.DefHost }

// ZoneinfoDir implements System.
func (r *Recorder) ZoneinfoDir() string { return r.Zoneinfo }
