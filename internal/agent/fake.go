package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"mediamtx-os/internal/auth"
	"mediamtx-os/internal/mtxconf"
	"mediamtx-os/internal/netcfg"
	"mediamtx-os/internal/system"
	"mediamtx-os/internal/validate"
)

// Fake is an in-memory API for tests and for running the web UI on a
// development machine (`mediamtx-os web --agent=fake`).
type Fake struct {
	Admin *auth.Store

	mu       sync.Mutex
	state    State
	camera   mtxconf.Camera
	jobs     map[string]*Job
	Requests []string
}

// NewFake returns a Fake with plausible Raspberry Pi 4 state.
func NewFake(admin *auth.Store) *Fake {
	cam := mtxconf.DefaultCamera()
	return &Fake{
		Admin:  admin,
		camera: cam,
		jobs:   map[string]*Job{},
		state: State{
			Board:       system.Board{Model: "Raspberry Pi 4 Model B Rev 1.5 (fake)", SoC: "bcm2711", Serial: "10000000c0ffee42"},
			Release:     system.Release{Version: "dev", MediaMTXVersion: "v1.22.1", Arch: "arm64", DefaultHostname: "mediamtx"},
			Hostname:    "mediamtx-ee42",
			Timezone:    "Etc/UTC",
			WifiCountry: "",
			Cameras:     []system.Camera{{Index: 0, Sensor: "imx708", MaxWidth: 4608, MaxHeight: 2592}},
			Devices: []netcfg.DeviceState{
				{Device: "eth0", Type: "ethernet", State: "connected", Connection: "Wired connection 1"},
				{Device: "wlan0", Type: "wifi", State: "disconnected"},
			},
			HWEncoder: true,
		},
	}
}

// log records a request; the caller holds f.mu.
func (f *Fake) log(format string, args ...any) {
	f.Requests = append(f.Requests, fmt.Sprintf(format, args...))
}

// logLocked records a request for a method that does not otherwise lock.
func (f *Fake) logLocked(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log(format, args...)
}

// Log returns a copy of the recorded requests.
func (f *Fake) Log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.Requests...)
}

// State implements API.
func (f *Fake) State(context.Context) (*State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.state
	s.StreamAuth.AdminSet = f.Admin.Exists()
	return &s, nil
}

// Camera implements API.
func (f *Fake) Camera(context.Context) (*CameraResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &CameraResponse{Camera: f.camera, Defaults: mtxconf.DefaultCamera(), HWEncoder: true}, nil
}

// SetCamera implements API.
func (f *Fake) SetCamera(_ context.Context, c mtxconf.Camera) (*CameraResponse, error) {
	if err := c.Validate(f.state.Board.SoC); err != nil {
		return nil, &StatusError{Code: 400, Msg: err.Error()}
	}
	f.mu.Lock()
	f.camera = c
	f.log("camera %dx%d", c.Width, c.Height)
	f.mu.Unlock()
	return f.Camera(context.Background())
}

// SetStreamAuth implements API.
func (f *Fake) SetStreamAuth(_ context.Context, req StreamAuthRequest) error {
	if req.ViewerUser != "" {
		if err := validate.StreamUser(req.ViewerUser); err != nil {
			return &StatusError{Code: 400, Msg: err.Error()}
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.StreamAuth.Public = req.Public
	f.state.StreamAuth.ViewerUser = req.ViewerUser
	f.log("stream-auth public=%v viewer=%q", req.Public, req.ViewerUser)
	return nil
}

// SetAdminPassword implements API.
func (f *Fake) SetAdminPassword(_ context.Context, req PasswordRequest) error {
	if err := validate.Password(req.Password); err != nil {
		return &StatusError{Code: 400, Msg: err.Error()}
	}
	h, err := auth.HashPassword(req.Password)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log("admin-password initial=%v", req.Initial)
	if req.Initial {
		if _, err := f.Admin.Create(h); errors.Is(err, auth.ErrAdminExists) {
			return &StatusError{Code: 409, Msg: err.Error()}
		} else if err != nil {
			return err
		}
		return nil
	}
	_, err = f.Admin.Set(h)
	return err
}

func (f *Fake) newJob(desc string) *Job {
	j := &Job{ID: auth.RandomToken(6), Status: "running"}
	f.jobs[j.ID] = j
	f.log("%s", desc)
	go func() {
		time.Sleep(1500 * time.Millisecond)
		f.mu.Lock()
		defer f.mu.Unlock()
		if strings.Contains(desc, "fail") {
			j.Status, j.Message = "rolled-back", "the new settings did not connect, so the previous settings were restored (fake)"
		} else {
			j.Status = "ok"
		}
	}()
	cp := *j
	return &cp
}

// SetWifi implements API.
func (f *Fake) SetWifi(_ context.Context, req WifiRequest) (*Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var cur *netcfg.Wifi
	if f.state.Wifi != nil {
		cur = &netcfg.Wifi{SSID: f.state.Wifi.SSID, PSK: "kept-password"}
	}
	w, err := BuildWifi(req, cur)
	if err != nil {
		return nil, &StatusError{Code: 400, Msg: err.Error()}
	}
	if w == nil {
		f.state.Wifi = nil
		return f.newJob("wifi remove"), nil
	}
	f.state.Wifi = &WifiConfig{SSID: w.SSID, Hidden: w.Hidden, Security: w.Security, HasPassword: w.PSK != "", IPv4: ipv4View(w.IPv4)}
	if req.Country != "" {
		f.state.WifiCountry = strings.ToUpper(req.Country)
	}
	return f.newJob("wifi " + w.SSID), nil
}

// SetEth implements API.
func (f *Fake) SetEth(_ context.Context, req EthRequest) (*Job, error) {
	ip, err := ParseIPv4(req.IPv4)
	if err != nil {
		return nil, &StatusError{Code: 400, Msg: err.Error()}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if ip.Static() {
		f.state.Eth = &EthConfig{IPv4: ipv4View(ip)}
	} else {
		f.state.Eth = nil
	}
	return f.newJob("eth " + ipv4View(ip).Method), nil
}

// Job implements API.
func (f *Fake) Job(_ context.Context, id string) (*Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	j, ok := f.jobs[id]
	if !ok {
		return nil, &StatusError{Code: 404, Msg: "no such job"}
	}
	cp := *j
	return &cp, nil
}

// Scan implements API.
func (f *Fake) Scan(context.Context) ([]netcfg.AccessPoint, error) {
	return []netcfg.AccessPoint{
		{SSID: "Home Network", Signal: 82, Security: "WPA2", Channel: "36"},
		{SSID: "Neighbour 5G", Signal: 41, Security: "WPA2 WPA3", Channel: "100"},
		{SSID: "Cafe Free", Signal: 23, Security: "", Channel: "6"},
	}, nil
}

// SetHostname implements API.
func (f *Fake) SetHostname(_ context.Context, name string) error {
	n, err := validate.Hostname(name)
	if err != nil {
		return &StatusError{Code: 400, Msg: err.Error()}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.Hostname = n
	f.log("hostname %s", n)
	return nil
}

// SetTimezone implements API.
func (f *Fake) SetTimezone(_ context.Context, tz string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.Timezone = tz
	f.log("timezone %s", tz)
	return nil
}

// Reboot implements API.
func (f *Fake) Reboot(context.Context) error { f.logLocked("reboot"); return nil }

// Shutdown implements API.
func (f *Fake) Shutdown(context.Context) error { f.logLocked("shutdown"); return nil }

// RestartMediaMTX implements API.
func (f *Fake) RestartMediaMTX(context.Context) error { f.logLocked("restart-mediamtx"); return nil }

// Logs implements API.
func (f *Fake) Logs(_ context.Context, unit string) (*LogsResponse, error) {
	return &LogsResponse{Unit: unit, Text: time.Now().Format(time.RFC3339) + " fake log line for " + unit + "\n"}, nil
}
