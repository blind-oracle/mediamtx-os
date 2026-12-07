package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mediamtx-os/internal/agent"
	"mediamtx-os/internal/auth"
	"mediamtx-os/internal/mtxapi"
	"mediamtx-os/internal/system"
)

type harness struct {
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
	fake   *agent.Fake
	csrf   string
	mtx    *httptest.Server
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	// Fake MediaMTX: API + WebRTC server on one mux.
	mtxMux := http.NewServeMux()
	mtxMux.HandleFunc("GET /v3/info", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"version":"v1.22.1","started":"2026-12-06T10:00:00Z"}`)
	})
	mtxMux.HandleFunc("GET /v3/paths/get/cam", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"name":"cam","online":true,"available":true,"readerCount":2,"tracks2":[{"codec":"H264","codecProps":{"width":1920,"height":1080}}]}`)
	})
	mtxMux.HandleFunc("POST /cam/whep", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Errorf("session cookie leaked to MediaMTX")
		}
		w.Header().Set("Location", "/cam/whep/1234-abcd")
		w.WriteHeader(http.StatusCreated)
	})
	mtxMux.HandleFunc("GET /cam", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/cam/")
		w.WriteHeader(http.StatusFound)
	})
	mtx := httptest.NewServer(mtxMux)
	t.Cleanup(mtx.Close)
	mtxURL, _ := url.Parse(mtx.URL)

	store := &auth.Store{Path: filepath.Join(t.TempDir(), "admin.json")}
	fake := agent.NewFake(store)
	s := &Server{
		Agent:    fake,
		Admin:    store,
		Sessions: auth.NewSessions([]byte("0123456789abcdef0123456789abcdef"), time.Hour),
		Limiter:  auth.NewRateLimiter(),
		MTX:      mtxapi.New(mtx.URL),
		WebRTC:   mtxURL,
		HLS:      mtxURL,
		Hostname: func() string { return "cam" },
		SysInfo:  func() system.Info { return system.Info{UptimeSec: 60} },
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return &harness{t: t, srv: srv, client: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, fake: fake, mtx: mtx}
}

func (h *harness) do(method, path string, body any, hdr ...string) (*http.Response, map[string]any) {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.srv.URL+path, rd)
	if h.csrf != "" {
		req.Header.Set("X-CSRF-Token", h.csrf)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		if hdr[i] == "Host" {
			req.Host = hdr[i+1]
		} else {
			req.Header.Set(hdr[i], hdr[i+1])
		}
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return resp, m
}

func TestSetupLoginFlow(t *testing.T) {
	h := newHarness(t)
	_, m := h.do("GET", "/api/session", nil)
	if m["setupRequired"] != true || m["authenticated"] != false {
		t.Fatalf("session = %v", m)
	}
	if resp, _ := h.do("GET", "/api/status", nil); resp.StatusCode != 401 {
		t.Errorf("status without session: %d", resp.StatusCode)
	}
	resp, m := h.do("POST", "/api/setup", map[string]string{"password": "first password"})
	if resp.StatusCode != 200 || m["csrf"] == "" {
		t.Fatalf("setup: %d %v", resp.StatusCode, m)
	}
	h.csrf = m["csrf"].(string)
	if resp, _ := h.do("POST", "/api/setup", map[string]string{"password": "second password"}); resp.StatusCode != 409 {
		t.Errorf("second setup: %d", resp.StatusCode)
	}
	resp, m = h.do("GET", "/api/status", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status: %d %v", resp.StatusCode, m)
	}
	stream := m["stream"].(map[string]any)
	if stream["online"] != true || stream["readers"].(float64) != 2 {
		t.Errorf("stream = %v", stream)
	}
	urls := m["urls"].(map[string]any)
	if !strings.HasPrefix(urls["rtsp"].(string), "rtsp://127.0.0.1:8554/cam") {
		t.Errorf("urls = %v", urls)
	}

	// Log out, then log in again with the wrong and right password.
	h.do("POST", "/api/logout", nil)
	h.client.Jar, _ = cookiejar.New(nil)
	h.csrf = ""
	if resp, _ := h.do("POST", "/api/login", map[string]string{"password": "nope nope"}); resp.StatusCode != 401 {
		t.Errorf("wrong password: %d", resp.StatusCode)
	}
	resp, m = h.do("POST", "/api/login", map[string]string{"password": "first password"})
	if resp.StatusCode != 200 {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	h.csrf = m["csrf"].(string)

	// Password change invalidates other sessions.
	other := newClientWithCookies(h)
	resp, m = h.do("POST", "/api/system/password", map[string]string{"current": "first password", "new": "second password"})
	if resp.StatusCode != 200 {
		t.Fatalf("change password: %d %v", resp.StatusCode, m)
	}
	h.csrf = m["csrf"].(string)
	if resp, _ := h.do("GET", "/api/system", nil); resp.StatusCode != 200 {
		t.Errorf("own session should survive: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("GET", h.srv.URL+"/api/system", nil)
	r2, _ := other.Do(req)
	if r2.StatusCode != 401 {
		t.Errorf("old session still valid: %d", r2.StatusCode)
	}
}

func newClientWithCookies(h *harness) *http.Client {
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(h.srv.URL)
	jar.SetCookies(u, h.client.Jar.Cookies(u))
	return &http.Client{Jar: jar}
}

func loggedIn(t *testing.T) *harness {
	h := newHarness(t)
	_, m := h.do("POST", "/api/setup", map[string]string{"password": "first password"})
	h.csrf = m["csrf"].(string)
	return h
}

func TestCSRFRequired(t *testing.T) {
	h := loggedIn(t)
	tok := h.csrf
	h.csrf = ""
	if resp, _ := h.do("PUT", "/api/system/hostname", map[string]string{"hostname": "x"}); resp.StatusCode != 403 {
		t.Errorf("no csrf: %d", resp.StatusCode)
	}
	h.csrf = tok
	if resp, _ := h.do("PUT", "/api/system/hostname", map[string]string{"hostname": "garage"}, "Origin", "http://evil.example"); resp.StatusCode != 403 {
		t.Errorf("cross origin: %d", resp.StatusCode)
	}
	if resp, _ := h.do("PUT", "/api/system/hostname", map[string]string{"hostname": "garage"}); resp.StatusCode != 204 {
		t.Errorf("valid: %d", resp.StatusCode)
	}
	if resp, m := h.do("PUT", "/api/system/hostname", map[string]string{"hostname": "-bad-"}); resp.StatusCode != 400 || m["error"] == nil {
		t.Errorf("invalid hostname: %d %v", resp.StatusCode, m)
	}
}

func TestHostHeaderCheck(t *testing.T) {
	h := newHarness(t)
	if resp, _ := h.do("GET", "/api/session", nil, "Host", "evil.example"); resp.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("rebinding host: %d", resp.StatusCode)
	}
	if resp, _ := h.do("GET", "/api/session", nil, "Host", "cam.local"); resp.StatusCode != 200 {
		t.Errorf("mdns host: %d", resp.StatusCode)
	}
}

func TestLoginRateLimit(t *testing.T) {
	h := newHarness(t)
	h.do("POST", "/api/setup", map[string]string{"password": "first password"})
	h.client.Jar, _ = cookiejar.New(nil)
	var last int
	for i := 0; i < 7; i++ {
		resp, _ := h.do("POST", "/api/login", map[string]string{"password": "wrong wrong"})
		last = resp.StatusCode
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("expected 429 after repeated failures, got %d", last)
	}
}

func TestProxy(t *testing.T) {
	h := newHarness(t)
	if resp, _ := h.do("POST", "/webrtc/cam/whep", nil); resp.StatusCode != http.StatusFound && resp.StatusCode != 401 {
		t.Errorf("unauthenticated proxy: %d", resp.StatusCode)
	}
	h = loggedIn(t)
	resp, _ := h.do("POST", "/webrtc/cam/whep", nil)
	if resp.StatusCode != 201 || resp.Header.Get("Location") != "/webrtc/cam/whep/1234-abcd" {
		t.Errorf("whep: %d Location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, _ = h.do("GET", "/webrtc/cam", nil)
	if resp.Header.Get("Location") != "/webrtc/cam/" {
		t.Errorf("redirect Location=%q", resp.Header.Get("Location"))
	}
	for _, p := range []string{"/webrtc/cam/publish", "/webrtc/cam/whip", "/hls/cam/whip/x"} {
		if resp, _ := h.do("POST", p, nil); resp.StatusCode != 403 {
			t.Errorf("%s: %d", p, resp.StatusCode)
		}
	}
}

func TestCameraAndNetwork(t *testing.T) {
	h := loggedIn(t)
	resp, m := h.do("GET", "/api/camera", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("camera: %d", resp.StatusCode)
	}
	cam := m["camera"].(map[string]any)
	cam["width"], cam["height"] = 1280.0, 720.0
	if resp, m := h.do("PUT", "/api/camera", cam); resp.StatusCode != 200 {
		t.Errorf("put camera: %d %v", resp.StatusCode, m)
	}
	cam["width"] = 1281.0
	if resp, _ := h.do("PUT", "/api/camera", cam); resp.StatusCode != 400 {
		t.Errorf("odd width: %d", resp.StatusCode)
	}
	resp, m = h.do("PUT", "/api/network/wifi", map[string]any{"ssid": "Home", "password": "long enough", "security": "auto", "country": "GB", "ipv4": map[string]any{"method": "dhcp"}})
	if resp.StatusCode != 202 || m["id"] == nil {
		t.Fatalf("wifi: %d %v", resp.StatusCode, m)
	}
	resp, m = h.do("GET", "/api/network/jobs/"+m["id"].(string), nil)
	if resp.StatusCode != 200 || m["status"] == nil {
		t.Errorf("job: %d %v", resp.StatusCode, m)
	}
}

func TestShutdown(t *testing.T) {
	h := loggedIn(t)
	tok := h.csrf
	h.csrf = ""
	if resp, _ := h.do("POST", "/api/system/shutdown", nil); resp.StatusCode != 403 {
		t.Errorf("no csrf: %d", resp.StatusCode)
	}
	h.csrf = tok
	if resp, m := h.do("POST", "/api/system/shutdown", nil); resp.StatusCode != 202 {
		t.Fatalf("shutdown: %d %v", resp.StatusCode, m)
	}
	if got := strings.Join(h.fake.Log(), "\n"); strings.Count(got, "shutdown") != 1 {
		t.Errorf("agent requests:\n%s", got)
	}
}

func TestStaticAssets(t *testing.T) {
	h := newHarness(t)
	for _, p := range []string{"/", "/static/app.js", "/static/style.css", "/static/icon.svg"} {
		resp, _ := h.do("GET", p, nil)
		if resp.StatusCode != 200 {
			t.Errorf("%s: %d", p, resp.StatusCode)
		}
		if resp.Header.Get("Content-Security-Policy") == "" {
			t.Errorf("%s: missing CSP", p)
		}
	}
}
