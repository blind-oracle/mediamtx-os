package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"mediamtx-os/internal/auth"
	"mediamtx-os/internal/execx"
	"mediamtx-os/internal/mtxconf"
	"mediamtx-os/internal/netcfg"
	"mediamtx-os/internal/ops"
	"mediamtx-os/internal/system"
)

func newTestServer(t *testing.T) (*Server, *execx.Fake, string) {
	t.Helper()
	dir := t.TempDir()
	_, file, _, _ := runtime.Caller(0)
	shipped, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "stage-mediamtx", "01-mediamtx", "files", "mediamtx.yml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "mediamtx.yml")
	_ = os.WriteFile(cfg, shipped, 0o640)
	_ = os.MkdirAll(filepath.Join(dir, "etc"), 0o755)
	zi := filepath.Join(dir, "zoneinfo", "Europe")
	_ = os.MkdirAll(zi, 0o755)
	_ = os.WriteFile(filepath.Join(zi, "Berlin"), []byte("TZif"), 0o644)
	run := &execx.Fake{Handler: func(c execx.Call) ([]byte, error) {
		if c.Name == "nmcli" && len(c.Args) > 0 && c.Args[0] == "--offline" {
			return []byte("[connection]\nid=x\n"), nil
		}
		return nil, nil
	}}
	o := &ops.Ops{
		Run:             run,
		Net:             &netcfg.Manager{Run: run, Dir: filepath.Join(dir, "nm")},
		Radio:           &netcfg.Radio{Run: run, NMStateFile: filepath.Join(dir, "NetworkManager.state"), RfkillStateDir: dir},
		Host:            &system.Host{Root: dir, Run: run},
		MTX:             &mtxconf.Writer{Path: cfg, LastGood: filepath.Join(dir, "lg.yml"), Run: run},
		Admin:           &auth.Store{Path: filepath.Join(dir, "admin.json")},
		StreamAuthPath:  filepath.Join(dir, "stream-auth.json"),
		WifiCountryPath: filepath.Join(dir, "wifi-country"),
		ZoneinfoDirPath: filepath.Join(dir, "zoneinfo"),
		BoardInfo:       system.Board{SoC: "bcm2712", Model: "Raspberry Pi 5"},
	}
	return &Server{Ops: o}, run, dir
}

func call(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, &buf))
	return rec
}

func TestCameraEndpoint(t *testing.T) {
	s, _, _ := newTestServer(t)
	h := s.Handler()
	rec := call(t, h, "GET", "/v1/camera", nil)
	var cr CameraResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &cr)
	if rec.Code != 200 || cr.Camera.Width != 1920 || cr.HWEncoder || cr.Defaults.Width != 1280 {
		t.Fatalf("GET camera: %d %+v", rec.Code, cr)
	}
	c := cr.Camera
	c.Codec = "hardwareH264" // not on a Pi 5
	if rec := call(t, h, "PUT", "/v1/camera", c); rec.Code != 400 {
		t.Errorf("expected 400, got %d %s", rec.Code, rec.Body)
	}
	c.Codec, c.Width, c.Height = "auto", 1280, 720
	if rec := call(t, h, "PUT", "/v1/camera", c); rec.Code != 200 {
		t.Errorf("expected 200, got %d %s", rec.Code, rec.Body)
	}
	got, _ := s.Ops.Camera()
	if got.Width != 1280 {
		t.Errorf("width not saved: %d", got.Width)
	}
	// Unknown fields are rejected (no smuggling of other YAML keys).
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("PUT", "/v1/camera", strings.NewReader(`{"width":1280,"runOnReady":"rm -rf /"}`)))
	if rec.Code != 400 {
		t.Errorf("unknown field accepted: %d", rec.Code)
	}
}

func TestAdminPasswordAndStreamAuth(t *testing.T) {
	s, _, dir := newTestServer(t)
	h := s.Handler()
	if rec := call(t, h, "POST", "/v1/admin-password", PasswordRequest{Password: "short", Initial: true}); rec.Code != 400 {
		t.Errorf("short password: %d", rec.Code)
	}
	if rec := call(t, h, "POST", "/v1/admin-password", PasswordRequest{Password: "long enough", Initial: true}); rec.Code != 204 {
		t.Fatalf("initial: %d %s", rec.Code, rec.Body)
	}
	if rec := call(t, h, "POST", "/v1/admin-password", PasswordRequest{Password: "another one", Initial: true}); rec.Code != 409 {
		t.Errorf("second initial: %d", rec.Code)
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, "mediamtx.yml"))
	if !strings.Contains(string(cfg), "user: admin") || !strings.Contains(string(cfg), auth.MediaMTXHash("long enough")) {
		t.Errorf("admin not in mediamtx.yml:\n%s", cfg)
	}
	if rec := call(t, h, "PUT", "/v1/stream-auth", StreamAuthRequest{ViewerUser: "nvr"}); rec.Code != 400 {
		t.Errorf("viewer without password: %d %s", rec.Code, rec.Body)
	}
	if rec := call(t, h, "PUT", "/v1/stream-auth", StreamAuthRequest{ViewerUser: "nvr", ViewerPassword: "nvr password"}); rec.Code != 204 {
		t.Errorf("viewer: %d %s", rec.Code, rec.Body)
	}
	// Same user, no password: keeps the existing hash.
	if rec := call(t, h, "PUT", "/v1/stream-auth", StreamAuthRequest{Public: true, ViewerUser: "nvr"}); rec.Code != 204 {
		t.Errorf("keep viewer: %d %s", rec.Code, rec.Body)
	}
	a, _ := s.Ops.LoadStreamAuth()
	if !a.Public || a.ViewerHash != auth.MediaMTXHash("nvr password") || a.AdminHash == "" {
		t.Errorf("stream auth = %+v", a)
	}
}

func TestHostnameTimezoneValidation(t *testing.T) {
	s, run, _ := newTestServer(t)
	h := s.Handler()
	if rec := call(t, h, "PUT", "/v1/hostname", HostnameRequest{Hostname: "bad name;rm"}); rec.Code != 400 {
		t.Errorf("bad hostname: %d", rec.Code)
	}
	if rec := call(t, h, "PUT", "/v1/timezone", TimezoneRequest{Timezone: "../../etc/passwd"}); rec.Code != 400 {
		t.Errorf("bad tz: %d", rec.Code)
	}
	if rec := call(t, h, "PUT", "/v1/timezone", TimezoneRequest{Timezone: "Europe/Berlin"}); rec.Code != 204 {
		t.Errorf("tz: %d %s", rec.Code, rec.Body)
	}
	if rec := call(t, h, "PUT", "/v1/hostname", HostnameRequest{Hostname: "Garage"}); rec.Code != 204 {
		t.Errorf("hostname: %d %s", rec.Code, rec.Body)
	}
	cmds := strings.Join(run.Commands(), "\n")
	if !strings.Contains(cmds, "timedatectl set-timezone Europe/Berlin") || !strings.Contains(cmds, "hostnamectl set-hostname garage") {
		t.Errorf("commands:\n%s", cmds)
	}
	if rec := call(t, h, "GET", "/v1/logs?unit=../../shadow", nil); rec.Code != 400 {
		t.Errorf("bad log unit: %d", rec.Code)
	}
}

func TestRebootAndShutdown(t *testing.T) {
	s, run, _ := newTestServer(t)
	h := s.Handler()
	for _, path := range []string{"/v1/reboot", "/v1/shutdown"} {
		if rec := call(t, h, "POST", path, nil); rec.Code != http.StatusAccepted {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	// Both run after a delay, so the HTTP response gets out first.
	want := []string{"systemctl reboot", "systemctl poweroff"}
	deadline := time.Now().Add(5 * time.Second)
	for {
		cmds := strings.Join(run.Commands(), "\n")
		missing := false
		for _, w := range want {
			missing = missing || !strings.Contains(cmds, w)
		}
		if !missing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("commands:\n%s", cmds)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestWifiJob(t *testing.T) {
	s, _, dir := newTestServer(t)
	h := s.Handler()
	if rec := call(t, h, "PUT", "/v1/network/wifi", WifiRequest{SSID: "Net", Password: "short"}); rec.Code != 400 {
		t.Errorf("short psk: %d", rec.Code)
	}
	rec := call(t, h, "PUT", "/v1/network/wifi", WifiRequest{SSID: "Net", Password: "long enough", Country: "de"})
	if rec.Code != 202 {
		t.Fatalf("wifi: %d %s", rec.Code, rec.Body)
	}
	var job Job
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rec = call(t, h, "GET", "/v1/jobs/"+job.ID, nil)
		_ = json.Unmarshal(rec.Body.Bytes(), &job)
		if job.Status != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if job.Status != "ok" {
		t.Fatalf("job = %+v", job)
	}
	if _, err := os.Stat(filepath.Join(dir, "nm", "mediamtx-os-wifi.nmconnection")); err != nil {
		t.Errorf("keyfile missing: %v", err)
	}
	if cc, _ := os.ReadFile(filepath.Join(dir, "wifi-country")); string(cc) != "DE\n" {
		t.Errorf("country = %q", cc)
	}
}

func TestBuildWifiKeepsPassword(t *testing.T) {
	cur := &netcfg.Wifi{SSID: "Net", PSK: "oldpassword"}
	w, err := BuildWifi(WifiRequest{SSID: "Net", Hidden: true}, cur)
	if err != nil || w.PSK != "oldpassword" || !w.Hidden {
		t.Errorf("got %+v %v", w, err)
	}
	if _, err := BuildWifi(WifiRequest{SSID: "Other"}, cur); err == nil {
		t.Error("new SSID without password accepted")
	}
	if w, err := BuildWifi(WifiRequest{SSID: "Open", Security: "open"}, nil); err != nil || w.PSK != "" {
		t.Errorf("open: %+v %v", w, err)
	}
	if w, _ := BuildWifi(WifiRequest{}, cur); w != nil {
		t.Error("empty SSID should remove")
	}
}

func TestPeerCheck(t *testing.T) {
	s, _, _ := newTestServer(t)
	s.AllowedUIDs = map[uint32]bool{4242: true}
	h := s.Handler()
	req := httptest.NewRequest("GET", "/v1/camera", nil)
	req = req.WithContext(context.WithValue(req.Context(), ctxKey{}, int64(1000)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("uid 1000: %d", rec.Code)
	}
	req = req.WithContext(context.WithValue(req.Context(), ctxKey{}, int64(4242)))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("uid 4242: %d", rec.Code)
	}
}

func TestClientOverUnixSocket(t *testing.T) {
	s, _, _ := newTestServer(t)
	sock := filepath.Join(os.TempDir(), "mtxos-test-"+auth.RandomToken(4)+".sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("unix socket unavailable: %v", err)
	}
	defer os.Remove(sock)
	defer l.Close()
	go func() { _ = s.Serve(l) }()
	c := NewClient(sock)
	cr, err := c.Camera(context.Background())
	if err != nil || cr.Camera.Width != 1920 {
		t.Fatalf("camera over socket: %+v %v", cr, err)
	}
	err = c.SetHostname(context.Background(), "-bad-")
	if !IsClientError(err) {
		t.Errorf("expected client error, got %v", err)
	}
}
