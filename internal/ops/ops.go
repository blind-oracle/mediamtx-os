// Package ops implements every state-changing operation of MediaMTX OS. It is
// used by the boot-time applier (Early mode, before NetworkManager starts)
// and by the root agent behind the web UI (runtime mode). Callers validate
// user input before calling in; ops re-checks what protects the system.
package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mediamtx-os/internal/auth"
	"mediamtx-os/internal/execx"
	"mediamtx-os/internal/fsutil"
	"mediamtx-os/internal/mtxapi"
	"mediamtx-os/internal/mtxconf"
	"mediamtx-os/internal/netcfg"
	"mediamtx-os/internal/paths"
	"mediamtx-os/internal/system"
)

// Ops bundles the dependencies of all operations.
type Ops struct {
	Run   execx.Runner
	Net   *netcfg.Manager
	Radio *netcfg.Radio
	Host  *system.Host
	MTX   *mtxconf.Writer
	API   *mtxapi.Client // nil when MediaMTX is not expected to run (boot)
	Admin *auth.Store

	StreamAuthPath  string
	WifiCountryPath string
	ZoneinfoDirPath string
	BoardInfo       system.Board
	Release         system.Release
	Early           bool

	mu sync.Mutex // serialises compound updates (stream auth + config)
}

// New builds Ops with the device's real paths.
func New(early bool) *Ops {
	run := execx.Exec{}
	var api *mtxapi.Client
	if !early {
		api = mtxapi.New(paths.MediaMTXAPI)
	}
	return &Ops{
		Run:   run,
		Net:   &netcfg.Manager{Run: run, Dir: paths.NMConnDir},
		Radio: &netcfg.Radio{Run: run, NMStateFile: paths.NMStateFile, RfkillStateDir: paths.RfkillStateDir},
		Host:  &system.Host{Root: paths.Root, Run: run, Early: early},
		MTX: &mtxconf.Writer{
			Path: paths.MediaMTXConfig, LastGood: paths.LastGoodConfig(), Default: paths.MediaMTXDefault,
			Binary: paths.MediaMTXBinary, Owner: fsutil.Owner{User: "root", Group: "mediamtx"}, Run: run,
		},
		API:             api,
		Admin:           &auth.Store{Path: paths.AdminFile(), Owner: fsutil.Owner{User: "root", Group: "mtxweb"}},
		StreamAuthPath:  paths.StreamAuthFile(),
		WifiCountryPath: filepath.Join(paths.StateDir, "wifi-country"),
		ZoneinfoDirPath: paths.ZoneinfoDir,
		BoardInfo:       system.DetectBoard(paths.DeviceTree),
		Release:         system.ReadRelease(paths.ReleaseFile),
		Early:           early,
	}
}

// Board returns the detected board.
func (o *Ops) Board() system.Board { return o.BoardInfo }

// CurrentHostname returns the configured host name.
func (o *Ops) CurrentHostname() string { return o.Host.CurrentHostname() }

// DefaultHostname is the host name the image was built with.
func (o *Ops) DefaultHostname() string { return o.Release.DefaultHostname }

// ZoneinfoDir returns the tzdata directory.
func (o *Ops) ZoneinfoDir() string { return o.ZoneinfoDirPath }

// ---- Wi-Fi country -----------------------------------------------------

// SetCountry sets the Wi-Fi regulatory domain; "" only unblocks the radio
// (world regulatory domain).
func (o *Ops) SetCountry(ctx context.Context, cc string) error {
	if cc == "" {
		return o.Radio.EnableWireless(ctx)
	}
	if err := o.Radio.SetCountry(ctx, cc); err != nil {
		return err
	}
	_ = os.MkdirAll(filepath.Dir(o.WifiCountryPath), 0o700)
	return fsutil.WriteFileAtomic(o.WifiCountryPath, []byte(cc+"\n"), 0o644, fsutil.Owner{})
}

// WifiCountry returns the stored country code ("" if none).
func (o *Ops) WifiCountry() string {
	b, _ := os.ReadFile(o.WifiCountryPath)
	return strings.TrimSpace(string(b))
}

// ApplyRuntimeCountry is run once wlan0 exists: it sets the regulatory domain
// of the running kernel and unblocks Wi-Fi (covers the first-boot race where
// wlan0 appears after the boot applier ran). Without a country or a Wi-Fi
// profile of ours it does nothing: like stock Raspberry Pi OS, the radio
// stays blocked until Wi-Fi is configured.
func (o *Ops) ApplyRuntimeCountry(ctx context.Context) error {
	cc := o.WifiCountry()
	if cc == "" && o.Net.ReadWifi() == nil {
		return nil
	}
	_ = o.Radio.EnableWireless(ctx)
	if cc != "" {
		return o.Radio.SetRuntimeCountry(ctx, cc)
	}
	return nil
}

// ---- Network -----------------------------------------------------------

// LiveTimeout bounds how long a live network change may take to connect.
const LiveTimeout = 45 * time.Second

// WriteWifi installs (or with nil removes) the Wi-Fi profile.
func (o *Ops) WriteWifi(ctx context.Context, w *netcfg.Wifi) error {
	if o.Early {
		if w == nil {
			_, err := o.Net.Remove(netcfg.WifiProfile)
			return err
		}
		return o.Net.Write(ctx, netcfg.WifiProfile, netcfg.WifiArgs(*w))
	}
	if w == nil {
		return o.Net.ApplyLive(ctx, netcfg.WifiProfile, nil, LiveTimeout)
	}
	_ = o.Radio.EnableWireless(ctx)
	return o.Net.ApplyLive(ctx, netcfg.WifiProfile, netcfg.WifiArgs(*w), LiveTimeout)
}

// WriteEth installs (or with nil removes, i.e. back to DHCP) the Ethernet profile.
func (o *Ops) WriteEth(ctx context.Context, e *netcfg.Eth) error {
	if o.Early {
		if e == nil {
			_, err := o.Net.Remove(netcfg.EthProfile)
			return err
		}
		return o.Net.Write(ctx, netcfg.EthProfile, netcfg.EthArgs(*e))
	}
	if e == nil {
		return o.Net.ApplyLive(ctx, netcfg.EthProfile, nil, LiveTimeout)
	}
	return o.Net.ApplyLive(ctx, netcfg.EthProfile, netcfg.EthArgs(*e), LiveTimeout)
}

// ---- Host --------------------------------------------------------------

// SetHostname sets the host name.
func (o *Ops) SetHostname(ctx context.Context, name string) error {
	return o.Host.SetHostname(ctx, name)
}

// SetTimezone sets the time zone.
func (o *Ops) SetTimezone(ctx context.Context, tz string) error { return o.Host.SetTimezone(ctx, tz) }

// ConfigureSSH enables (or with nil disables) SSH access.
func (o *Ops) ConfigureSSH(ctx context.Context, cfg *system.SSH) error {
	return o.Host.ConfigureSSH(ctx, cfg)
}

// ---- Credentials -------------------------------------------------------

// LoadStreamAuth reads the stream access policy.
func (o *Ops) LoadStreamAuth() (mtxconf.StreamAuth, error) {
	var a mtxconf.StreamAuth
	b, err := os.ReadFile(o.StreamAuthPath)
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	return a, json.Unmarshal(b, &a)
}

func (o *Ops) saveStreamAuth(a mtxconf.StreamAuth) error {
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(o.StreamAuthPath), 0o700); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(o.StreamAuthPath, append(b, '\n'), 0o600, fsutil.Owner{})
}

// UpdateStreamAuth changes the stream policy and regenerates MediaMTX's users.
func (o *Ops) UpdateStreamAuth(ctx context.Context, fn func(*mtxconf.StreamAuth) error) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.updateStreamAuthLocked(ctx, fn)
}

func (o *Ops) updateStreamAuthLocked(ctx context.Context, fn func(*mtxconf.StreamAuth) error) error {
	a, err := o.LoadStreamAuth()
	if err != nil {
		return err
	}
	if err := fn(&a); err != nil {
		return err
	}
	if err := o.MTX.Update(ctx, func(d *mtxconf.Doc) error { return d.SetAuth(a) }, nil); err != nil {
		return err
	}
	return o.saveStreamAuth(a)
}

// ErrViewerPassword means a new stream user was given without a password.
var ErrViewerPassword = errors.New("the stream user needs a password")

// SetStreamAccess sets public access and the optional viewer account. An
// empty viewerUser removes the viewer account.
func (o *Ops) SetStreamAccess(ctx context.Context, public bool, viewerUser, viewerPassword string) error {
	return o.UpdateStreamAuth(ctx, func(a *mtxconf.StreamAuth) error {
		a.Public = public
		if viewerUser == "" {
			a.ViewerUser, a.ViewerHash = "", ""
		} else {
			if viewerUser != a.ViewerUser {
				a.ViewerHash = ""
			}
			a.ViewerUser = viewerUser
			if viewerPassword != "" {
				a.ViewerHash = auth.MediaMTXHash(viewerPassword)
			}
			if a.ViewerHash == "" {
				return ErrViewerPassword
			}
		}
		return nil
	})
}

// SetAdminPassword sets the admin password for the web UI and streams. With
// initial, it fails if a password already exists (first-run setup).
func (o *Ops) SetAdminPassword(ctx context.Context, password string, initial bool) error {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if initial && o.Admin.Exists() {
		return auth.ErrAdminExists
	}
	// Streams first: if MediaMTX rejects the config we keep the old password.
	if err := o.updateStreamAuthLocked(ctx, func(a *mtxconf.StreamAuth) error {
		a.AdminHash = auth.MediaMTXHash(password)
		return nil
	}); err != nil {
		return err
	}
	if initial {
		_, err = o.Admin.Create(hash)
	} else {
		_, err = o.Admin.Set(hash)
	}
	return err
}

// ---- Camera ------------------------------------------------------------

// Camera returns the current camera settings.
func (o *Ops) Camera() (mtxconf.Camera, error) {
	d, err := o.MTX.Load()
	if err != nil {
		return mtxconf.Camera{}, err
	}
	return d.Camera(mtxconf.CamPath)
}

// UpdateCamera applies fn to the camera settings, validates the result for
// this board and installs it (verified against the running MediaMTX).
func (o *Ops) UpdateCamera(ctx context.Context, fn func(*mtxconf.Camera) error) error {
	return o.MTX.Update(ctx, func(d *mtxconf.Doc) error {
		c, err := d.Camera(mtxconf.CamPath)
		if err != nil {
			return err
		}
		if err := fn(&c); err != nil {
			return err
		}
		if err := c.Validate(o.BoardInfo.SoC); err != nil {
			return err
		}
		d.SetCamera(mtxconf.CamPath, c)
		return nil
	}, o.verifyCamera)
}

func (o *Ops) verifyCamera(ctx context.Context, d *mtxconf.Doc) error {
	if o.API == nil {
		return mtxconf.ErrNotRunning
	}
	conf, err := o.API.PathConf(ctx, mtxconf.CamPath)
	if errors.Is(err, mtxapi.ErrUnreachable) {
		return mtxconf.ErrNotRunning
	}
	if err != nil {
		return err
	}
	c, err := d.Camera(mtxconf.CamPath)
	if err != nil {
		return err
	}
	return mtxconf.CameraMatches(c, conf)
}

// ---- System ------------------------------------------------------------

// Reboot reboots after a short delay (so the HTTP response gets out).
func (o *Ops) Reboot() { o.power("reboot") }

// Shutdown powers the board off after a short delay (so the HTTP response
// gets out). It stays off until its power is reconnected (a Pi 5 or 500 can
// also be started with its power button).
func (o *Ops) Shutdown() { o.power("poweroff") }

func (o *Ops) power(verb string) {
	go func() {
		time.Sleep(time.Second)
		if _, err := o.Run.Run(context.Background(), nil, "systemctl", verb); err != nil {
			log.Printf("systemctl %s: %v", verb, err)
		}
	}()
}

// RestartMediaMTX restarts the MediaMTX service.
func (o *Ops) RestartMediaMTX(ctx context.Context) error {
	_, err := o.Run.Run(ctx, nil, "systemctl", "restart", "--no-block", "mediamtx.service")
	return err
}

// LogUnits are the units whose logs the web UI may show.
var LogUnits = map[string]string{
	"mediamtx":  "mediamtx.service",
	"apply":     "mediamtx-os-apply.service",
	"web":       "mediamtx-os-web.service",
	"agent":     "mediamtx-os-agent.service",
	"network":   "NetworkManager.service",
	"cloudinit": "cloud-init*", // journalctl matches the glob (unit names vary by version)
}

// Logs returns the last lines of an allow-listed unit's journal.
func (o *Ops) Logs(ctx context.Context, unit string, lines int) (string, error) {
	u, ok := LogUnits[unit]
	if !ok {
		return "", fmt.Errorf("unknown log %q", unit)
	}
	if lines <= 0 || lines > 2000 {
		lines = 300
	}
	out, err := o.Run.Run(ctx, nil, "journalctl", "--no-pager", "-o", "short-iso", "-n", fmt.Sprint(lines), "-u", u)
	return string(out), err
}
