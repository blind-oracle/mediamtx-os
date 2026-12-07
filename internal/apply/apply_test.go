package apply

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"mediamtx-os/internal/system"
)

type env struct {
	t     *testing.T
	boot  string
	state string
	sys   *Recorder
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	zi := filepath.Join(dir, "zoneinfo")
	_ = os.MkdirAll(filepath.Join(zi, "Europe"), 0o755)
	_ = os.WriteFile(filepath.Join(zi, "Europe", "Berlin"), []byte("TZif"), 0o644)
	boot := filepath.Join(dir, "boot")
	_ = os.MkdirAll(boot, 0o755)
	return &env{t: t, boot: boot, state: filepath.Join(dir, "state", "state.json"), sys: &Recorder{
		BoardInfo: system.Board{Model: "Raspberry Pi 4 Model B", SoC: "bcm2711", Serial: "10000000deadbeef"},
		Hostname:  "mediamtx", DefHost: "mediamtx", Zoneinfo: zi,
	}}
}

func (e *env) write(content string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.boot, "mediamtx-os.txt"), []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) run() *Result {
	e.t.Helper()
	e.sys.Actions = nil
	r, err := Run(context.Background(), Options{BootDir: e.boot, StateFile: e.state, Sys: e.sys, Now: func() time.Time { return time.Unix(0, 0) }})
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func template(t *testing.T) string {
	_, file, _, _ := runtime.Caller(0)
	b, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "stage-mediamtx", "02-mediamtx-os", "files", "mediamtx-os.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func set(tmpl string, kv ...string) string {
	for i := 0; i+1 < len(kv); i += 2 {
		key := kv[i]
		lines := strings.Split(tmpl, "\n")
		found := false
		for j, l := range lines {
			if strings.HasPrefix(l, key+"=") && !found {
				lines[j] = key + "=" + kv[i+1]
				found = true
			}
		}
		if !found {
			lines = append(lines, key+"="+kv[i+1])
		}
		tmpl = strings.Join(lines, "\n")
	}
	return tmpl
}

func TestFirstBootTemplateOnlySeeds(t *testing.T) {
	e := newEnv(t)
	e.write(template(t))
	r := e.run()
	want := []string{
		"camera: 1920x1080@30 5000000bps codec=auto hflip=false vflip=false",
		"hostname: mediamtx-beef",
	}
	if !reflect.DeepEqual(e.sys.Actions, want) {
		t.Errorf("actions = %q\nwant %q", e.sys.Actions, want)
	}
	if r.Errors != 0 {
		t.Errorf("errors: %+v", r.Lines)
	}
	// Second boot: nothing at all.
	e.run()
	if len(e.sys.Actions) != 0 {
		t.Errorf("second boot actions = %q", e.sys.Actions)
	}
}

func TestSeedKeepsCustomHostname(t *testing.T) {
	e := newEnv(t)
	e.sys.Hostname = "custom" // e.g. set by Raspberry Pi Imager
	e.run()
	for _, a := range e.sys.Actions {
		if strings.HasPrefix(a, "hostname") {
			t.Errorf("must not rename a non-default host name: %q", a)
		}
	}
}

func TestPi5Seed(t *testing.T) {
	e := newEnv(t)
	e.sys.BoardInfo.SoC = "bcm2712"
	e.run()
	if e.sys.Actions[0] != "camera: 1280x720@30 3000000bps codec=auto hflip=false vflip=false" {
		t.Errorf("pi5 seed = %q", e.sys.Actions[0])
	}
}

func TestWifiAndCountry(t *testing.T) {
	e := newEnv(t)
	e.write(template(t))
	e.run()
	e.write(set(template(t), "WIFI_SSID", "My Home", "WIFI_PASSWORD", "pa#ss word!", "WIFI_COUNTRY", "de"))
	r := e.run()
	want := []string{
		`country: "DE"`,
		`wifi: ssid="My Home" security=auto hidden=false psk=true ipv4=DHCP`,
	}
	if !reflect.DeepEqual(e.sys.Actions, want) {
		t.Errorf("actions = %q\nwant %q", e.sys.Actions, want)
	}
	if !reflect.DeepEqual(r.Changed, []string{"country", "wifi"}) {
		t.Errorf("changed = %v", r.Changed)
	}
	// Changing only the host name must not re-apply Wi-Fi.
	e.write(set(template(t), "WIFI_SSID", "My Home", "WIFI_PASSWORD", "pa#ss word!", "WIFI_COUNTRY", "de", "HOSTNAME", "Garage-Cam"))
	e.run()
	if !reflect.DeepEqual(e.sys.Actions, []string{"hostname: garage-cam"}) {
		t.Errorf("actions = %q", e.sys.Actions)
	}
	// Removing the SSID removes the profile.
	e.write(set(template(t), "WIFI_COUNTRY", "de", "HOSTNAME", "Garage-Cam"))
	e.run()
	if !reflect.DeepEqual(e.sys.Actions, []string{"wifi: remove"}) {
		t.Errorf("actions = %q", e.sys.Actions)
	}
}

func TestWifiWithoutCountryWarns(t *testing.T) {
	e := newEnv(t)
	e.write(set(template(t), "WIFI_SSID", "Net", "WIFI_PASSWORD", "12345678"))
	r := e.run()
	if !contains(e.sys.Actions, `country: ""`) {
		t.Errorf("radio not enabled: %q", e.sys.Actions)
	}
	if !hasLine(r, LevelWarn, "WIFI_COUNTRY is not set") {
		t.Errorf("no warning: %+v", r.Lines)
	}
}

func TestStaticEthAndErrorsIsolated(t *testing.T) {
	e := newEnv(t)
	e.write(set(template(t),
		"ETH_ADDRESS", "192.168.1.300/24", // invalid
		"TIMEZONE", "Europe/Berlin",
		"WIFI_SSID", "Net", "WIFI_PASSWORD", "short", "WIFI_COUNTRY", "US"))
	r := e.run()
	if r.Errors != 2 {
		t.Fatalf("errors = %d: %+v", r.Errors, r.Lines)
	}
	if !contains(e.sys.Actions, "timezone: Europe/Berlin") || !contains(e.sys.Actions, `country: "US"`) {
		t.Errorf("valid groups not applied: %q", e.sys.Actions)
	}
	// Fix the errors: only the failed groups run next time.
	e.write(set(template(t),
		"ETH_ADDRESS", "192.168.1.30/24", "ETH_GATEWAY", "192.168.1.1", "ETH_DNS", "1.1.1.1, 8.8.8.8",
		"TIMEZONE", "Europe/Berlin",
		"WIFI_SSID", "Net", "WIFI_PASSWORD", "long enough", "WIFI_COUNTRY", "US"))
	r = e.run()
	want := []string{
		`wifi: ssid="Net" security=auto hidden=false psk=true ipv4=DHCP`,
		"eth: ipv4=static 192.168.1.30/24 gw=192.168.1.1 dns=[1.1.1.1 8.8.8.8]",
	}
	if !reflect.DeepEqual(e.sys.Actions, want) || r.Errors != 0 {
		t.Errorf("actions = %q errors=%d %+v", e.sys.Actions, r.Errors, r.Lines)
	}
}

func TestTransientFailureRetried(t *testing.T) {
	e := newEnv(t)
	e.sys.Fail = map[string]error{"timezone": errors.New("disk full")}
	e.write(set(template(t), "TIMEZONE", "Europe/Berlin"))
	if r := e.run(); r.Errors != 1 {
		t.Fatalf("expected an error: %+v", r.Lines)
	}
	e.sys.Fail = nil
	e.run()
	if !contains(e.sys.Actions, "timezone: Europe/Berlin") {
		t.Errorf("not retried: %q", e.sys.Actions)
	}
}

func TestResetFile(t *testing.T) {
	e := newEnv(t)
	e.write(set(template(t), "TIMEZONE", "Europe/Berlin"))
	e.run()
	e.run()
	if len(e.sys.Actions) != 0 {
		t.Fatalf("unexpected actions %q", e.sys.Actions)
	}
	_ = os.WriteFile(filepath.Join(e.boot, "mediamtx-os.reset"), nil, 0o644)
	e.run()
	if !contains(e.sys.Actions, "timezone: Europe/Berlin") {
		t.Errorf("reset did not re-apply: %q", e.sys.Actions)
	}
	if _, err := os.Stat(filepath.Join(e.boot, "mediamtx-os.reset")); !os.IsNotExist(err) {
		t.Error("reset file not removed")
	}
}

func TestAdminStreamCameraSSH(t *testing.T) {
	e := newEnv(t)
	e.write(set(template(t),
		"ADMIN_PASSWORD", "super secret",
		"STREAM_USER", "nvr", "STREAM_PASSWORD", "nvr-password",
		"CAMERA_RESOLUTION", "1280 x 720", "CAMERA_FPS", "25", "CAMERA_BITRATE", "2500", "CAMERA_ROTATION", "180",
		"SSH", "yes", "SSH_AUTHORIZED_KEY", "ssh-ed25519 AAAAC3Nza me@laptop"))
	r := e.run()
	for _, want := range []string{
		"admin: set (initial=false)",
		`stream: public=false viewer="nvr"`,
		"camera: 1280x720@25 2500000bps codec=auto hflip=true vflip=true",
		"ssh: user=admin keys=1 password=false",
	} {
		if !contains(e.sys.Actions, want) {
			t.Errorf("missing %q in %q", want, e.sys.Actions)
		}
	}
	for _, l := range r.Lines {
		if strings.Contains(l.Msg, "super secret") || strings.Contains(l.Msg, "nvr-password") {
			t.Errorf("secret leaked into status: %q", l.Msg)
		}
	}
	// Turning SSH off disables it; removing the stream user resets streams.
	e.write(set(template(t),
		"ADMIN_PASSWORD", "super secret",
		"CAMERA_RESOLUTION", "1280 x 720", "CAMERA_FPS", "25", "CAMERA_BITRATE", "2500", "CAMERA_ROTATION", "180",
		"SSH", "no", "SSH_AUTHORIZED_KEY", "ssh-ed25519 AAAAC3Nza me@laptop"))
	e.run()
	want := []string{`stream: public=false viewer=""`, "ssh: disable"}
	if !reflect.DeepEqual(e.sys.Actions, want) {
		t.Errorf("actions = %q, want %q", e.sys.Actions, want)
	}
}

func TestValidationErrors(t *testing.T) {
	cases := map[string][]string{
		"short admin":       {"ADMIN_PASSWORD", "short"},
		"ssh without creds": {"SSH", "yes"},
		"bad country":       {"WIFI_COUNTRY", "XX"},
		"bad tz":            {"TIMEZONE", "Mars/Olympus"},
		"bad resolution":    {"CAMERA_RESOLUTION", "big"},
		"odd resolution":    {"CAMERA_RESOLUTION", "1281x721"},
		"stream pass only":  {"STREAM_PASSWORD", "something"},
		"gw outside":        {"ETH_ADDRESS", "10.0.0.5/24", "ETH_GATEWAY", "192.168.1.1"},
		"dns without addr":  {"ETH_DNS", "1.1.1.1"},
		"bad hostname":      {"HOSTNAME", "-bad-"},
		"bad security":      {"WIFI_SSID", "x", "WIFI_SECURITY", "wep", "WIFI_COUNTRY", "US"},
		"wpa3 without pass": {"WIFI_SSID", "x", "WIFI_SECURITY", "wpa3", "WIFI_COUNTRY", "US"},
	}
	for name, kv := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.write(set(template(t), kv...))
			if r := e.run(); r.Errors == 0 {
				t.Errorf("expected an error, lines: %+v actions: %q", r.Lines, e.sys.Actions)
			}
		})
	}
}

func TestTxtTxtAndMissingFile(t *testing.T) {
	e := newEnv(t)
	r := e.run()
	if !hasLine(r, LevelInfo, "nothing to apply") {
		t.Errorf("lines = %+v", r.Lines)
	}
	_ = os.WriteFile(filepath.Join(e.boot, "mediamtx-os.txt.txt"), []byte("TIMEZONE=Europe/Berlin\r\n"), 0o644)
	r = e.run()
	if !hasLine(r, LevelWarn, "extra extension") || !contains(e.sys.Actions, "timezone: Europe/Berlin") {
		t.Errorf("lines = %+v actions = %q", r.Lines, e.sys.Actions)
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.write(set(template(t), "TIMEZONE", "Europe/Berlin"))
	_, err := Run(context.Background(), Options{BootDir: e.boot, StateFile: e.state, Sys: e.sys, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.state); !os.IsNotExist(err) {
		t.Error("dry run wrote state")
	}
}

func TestRenderStatus(t *testing.T) {
	r := &Result{At: time.Unix(0, 0), Lines: []Line{{LevelOK, "wifi: ok"}, {LevelError, "eth: bad"}}, Errors: 1}
	s := RenderStatus("v1", r, &NetworkSummary{Hostname: "cam", Addresses: []system.Address{{Iface: "wlan0", IP: "192.168.1.9", CIDR: "192.168.1.9/24"}}})
	for _, want := range []string{"[ok]    wifi: ok\r\n", "[error] eth: bad", "http://cam.local/", "http://192.168.1.9/", "rtsp://192.168.1.9:8554/cam"} {
		if !strings.Contains(s, want) {
			t.Errorf("status missing %q:\n%s", want, s)
		}
	}
}

func TestParseResolution(t *testing.T) {
	for in, want := range map[string][2]int{"1920x1080": {1920, 1080}, "1280X720": {1280, 720}, "640*480": {640, 480}, " 800 x 600 ": {800, 600}} {
		w, h, err := ParseResolution(in)
		if err != nil || w != want[0] || h != want[1] {
			t.Errorf("%q -> %d %d %v", in, w, h, err)
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func hasLine(r *Result, lvl Level, sub string) bool {
	for _, l := range r.Lines {
		if l.Level == lvl && strings.Contains(l.Msg, sub) {
			return true
		}
	}
	return false
}
