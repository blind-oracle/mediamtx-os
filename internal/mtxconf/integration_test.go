//go:build integration

// Integration tests against a real MediaMTX binary (set MEDIAMTX_BIN; CI uses
// the pinned linux_amd64 release). rpiCamera configurations validate on any
// platform; the camera itself just fails to start, which is fine here.
package mtxconf

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"mediamtx-os/internal/execx"
	"mediamtx-os/internal/mtxapi"
)

func mediamtxBin(t *testing.T) string {
	bin := os.Getenv("MEDIAMTX_BIN")
	if bin == "" {
		t.Skip("MEDIAMTX_BIN not set")
	}
	return bin
}

// sha256Cred builds a MediaMTX hashed credential, like auth.MediaMTXHash
// (not imported, to keep the packages independent).
func sha256Cred(pw string) string {
	sum := sha256.Sum256([]byte(pw))
	return "sha256:" + base64.StdEncoding.EncodeToString(sum[:])
}

func TestRealValidateVariants(t *testing.T) {
	bin := mediamtxBin(t)
	w, _ := newTestWriter(t, nil)
	w.Binary, w.Run = bin, execx.Exec{}
	ctx := context.Background()
	if err := w.Validate(ctx, w.Path); err != nil {
		t.Fatalf("shipped config rejected: %v", err)
	}
	variants := map[string]func(d *Doc) error{
		"admin": func(d *Doc) error { return d.SetAuth(StreamAuth{AdminHash: sha256Cred("pw1 with spaces & symbols!")}) },
		"viewer": func(d *Doc) error {
			return d.SetAuth(StreamAuth{AdminHash: sha256Cred("a"), ViewerUser: "nvr", ViewerHash: sha256Cred("b")})
		},
		"public": func(d *Doc) error { return d.SetAuth(StreamAuth{Public: true}) },
		"camera": func(d *Doc) error {
			c := DefaultCamera()
			c.Width, c.Height, c.FPS, c.Codec, c.Denoise, c.H264Level, c.HFlip, c.VFlip = 1280, 720, 25, "softwareH264", "cdn_fast", "4.2", true, true
			c.TextOverlayEnable, c.TextOverlay = true, `"quoted" %H:%M: text # with hash`
			d.SetCamera(CamPath, c)
			return nil
		},
		"mjpeg": func(d *Doc) error {
			c := DefaultCamera()
			c.Codec, c.Width, c.Height = "mjpeg", 1280, 720
			d.SetCamera(CamPath, c)
			return nil
		},
	}
	for name, fn := range variants {
		t.Run(name, func(t *testing.T) {
			if err := w.Update(ctx, fn, nil); err != nil {
				t.Fatalf("rejected: %v", err)
			}
		})
	}
	// An invalid edit must be rejected by MediaMTX and leave the file alone.
	before, _ := os.ReadFile(w.Path)
	err := w.Update(ctx, func(d *Doc) error {
		c := DefaultCamera()
		c.Codec, c.Width = "mjpeg", 1922 // not a multiple of 8
		d.SetCamera(CamPath, c)
		return nil
	}, nil)
	if err == nil {
		t.Fatal("invalid MJPEG size accepted")
	}
	after, _ := os.ReadFile(w.Path)
	if string(before) != string(after) {
		t.Error("file changed after rejected edit")
	}
}

func nonLoopbackIP(t *testing.T) string {
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				return ipn.IP.String()
			}
		}
	}
	t.Skip("no non-loopback IPv4 address")
	return ""
}

func TestRealHotReloadAndAuth(t *testing.T) {
	bin := mediamtxBin(t)
	w, dir := newTestWriter(t, nil)
	w.Binary, w.Run = bin, execx.Exec{}
	ctx := context.Background()

	cmd := exec.Command(bin, w.Path)
	cmd.Dir = dir
	logf, _ := os.Create(filepath.Join(dir, "mediamtx.log"))
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		if t.Failed() {
			b, _ := os.ReadFile(filepath.Join(dir, "mediamtx.log"))
			t.Logf("mediamtx log:\n%s", b)
		}
	})
	api := mtxapi.New("http://127.0.0.1:9997")
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := api.Info(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("MediaMTX API did not come up")
		}
		time.Sleep(200 * time.Millisecond)
	}

	verify := func(ctx context.Context, d *Doc) error {
		conf, err := api.PathConf(ctx, CamPath)
		if errors.Is(err, mtxapi.ErrUnreachable) {
			return ErrNotRunning
		}
		if err != nil {
			return err
		}
		c, _ := d.Camera(CamPath)
		return CameraMatches(c, conf)
	}
	for _, width := range []int{1280, 640, 1920} { // back-to-back writes exercise the debounce handling
		if err := w.Update(ctx, func(d *Doc) error {
			c, _ := d.Camera(CamPath)
			c.Width = width
			c.Height = width * 9 / 16
			d.SetCamera(CamPath, c)
			return nil
		}, verify); err != nil {
			t.Fatalf("width %d: %v", width, err)
		}
	}

	// Stream auth: from a non-loopback address a password is required.
	if err := w.Update(ctx, func(d *Doc) error {
		return d.SetAuth(StreamAuth{AdminHash: sha256Cred("secret password")})
	}, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond) // reload
	ip := nonLoopbackIP(t)
	url := "http://" + ip + ":8888/cam/index.m3u8"
	get := func(user, pass string) int {
		req, _ := http.NewRequest("GET", url, nil)
		if user != "" {
			req.SetBasicAuth(user, pass)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := get("", ""); code != http.StatusUnauthorized {
		t.Errorf("anonymous remote read: %d, want 401", code)
	}
	if code := get("admin", "wrong"); code != http.StatusUnauthorized {
		t.Errorf("wrong password: %d, want 401", code)
	}
	if code := get("admin", "secret password"); code == http.StatusUnauthorized {
		t.Errorf("correct password rejected (%d)", code)
	}
	// Loopback stays anonymous (the web UI proxy relies on it).
	req, _ := http.NewRequest("GET", "http://127.0.0.1:8888/cam/index.m3u8", nil)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized {
			t.Error("loopback read requires a password")
		}
	}
}

func TestRealPrecheckRestores(t *testing.T) {
	bin := mediamtxBin(t)
	w, _ := newTestWriter(t, nil)
	w.Binary, w.Run = bin, execx.Exec{}
	ctx := context.Background()
	if _, err := w.Precheck(ctx); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(w.Path, []byte("rtspAddress: [this is not valid"), 0o640)
	msg, err := w.Precheck(ctx)
	if err != nil || msg == "" {
		t.Fatalf("precheck: %q %v", msg, err)
	}
	if err := w.Validate(ctx, w.Path); err != nil {
		t.Errorf("restored file invalid: %v", err)
	}
}
