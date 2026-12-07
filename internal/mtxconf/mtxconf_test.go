package mtxconf

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"mediamtx-os/internal/execx"
)

func shippedConfig(t *testing.T) []byte {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	b, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "stage-mediamtx", "01-mediamtx", "files", "mediamtx.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The shipped file must already be in the canonical form our encoder
// produces, otherwise the first edit would reformat the whole file.
func TestShippedConfigIsCanonical(t *testing.T) {
	in := shippedConfig(t)
	d, err := Parse(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(in, out) {
		t.Errorf("shipped mediamtx.yml is not canonical; re-encoded form:\n%s", out)
	}
}

func TestShippedCameraEqualsDefaults(t *testing.T) {
	d, err := Parse(shippedConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	c, err := d.Camera(CamPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c, DefaultCamera()) {
		t.Errorf("shipped camera = %+v\nwant %+v", c, DefaultCamera())
	}
	// Setting the defaults again must be a byte-for-byte no-op.
	d.SetCamera(CamPath, c)
	out, _ := d.Bytes()
	if !bytes.Equal(out, shippedConfig(t)) {
		t.Errorf("SetCamera(defaults) changed the file:\n%s", out)
	}
}

func TestSetCameraPreservesOtherKeys(t *testing.T) {
	in := []byte("# top comment\nlogLevel: debug # keep me\ncustomKey: 1\npaths:\n  cam:\n    source: rpiCamera\n    rpiCameraWidth: 640 # width comment\n    rpiCameraROI: 0,0,1,1\n  other:\n    source: publisher\n")
	d, err := Parse(in)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := d.Camera(CamPath)
	if c.Width != 640 {
		t.Fatalf("width = %d", c.Width)
	}
	c.Width, c.Height, c.Denoise, c.H264Level = 1280, 720, "off", "4.2"
	d.SetCamera(CamPath, c)
	out, _ := d.Bytes()
	s := string(out)
	for _, want := range []string{"# top comment", "logLevel: debug # keep me", "customKey: 1", "rpiCameraWidth: 1280 # width comment",
		"rpiCameraROI: 0,0,1,1", "other:", `rpiCameraDenoise: "off"`, `rpiCameraH264Level: "4.2"`, "rpiCameraHeight: 720"} {
		if !strings.Contains(s, want) {
			t.Errorf("output missing %q:\n%s", want, s)
		}
	}
	d2, _ := Parse(out)
	c2, _ := d2.Camera(CamPath)
	if !reflect.DeepEqual(c, c2) {
		t.Errorf("round trip mismatch:\n%+v\n%+v", c, c2)
	}
}

func TestSetCameraCreatesPath(t *testing.T) {
	d, _ := Parse([]byte("paths:\n  cam:\n"))
	d.SetCamera(CamPath, DefaultCamera())
	out, _ := d.Bytes()
	if !strings.Contains(string(out), "source: rpiCamera") {
		t.Errorf("source not set:\n%s", out)
	}
	d, _ = Parse(nil)
	d.SetCamera(CamPath, DefaultCamera())
	if _, err := d.Bytes(); err != nil {
		t.Fatal(err)
	}
}

func TestCameraValidate(t *testing.T) {
	ok := DefaultCamera()
	if err := ok.Validate("bcm2711"); err != nil {
		t.Errorf("defaults invalid: %v", err)
	}
	cases := map[string]func(c *Camera){
		"odd width":       func(c *Camera) { c.Width = 1921 },
		"hw on pi5":       func(c *Camera) { c.Codec = "hardwareH264" },
		"mjpeg not mul 8": func(c *Camera) { c.Codec = "mjpeg"; c.Width = 1922 },
		"bad level":       func(c *Camera) { c.H264Level = "5.0" },
		"bad awb":         func(c *Camera) { c.AWB = "custom" },
		"huge hw":         func(c *Camera) { c.Width, c.Height = 2304, 1296 },
		"overlay newline": func(c *Camera) { c.TextOverlay = "a\nb" },
		"fps":             func(c *Camera) { c.FPS = 0 },
	}
	for name, mut := range cases {
		c := DefaultCamera()
		mut(&c)
		if err := c.Validate("bcm2712"); err == nil && name != "huge hw" {
			t.Errorf("%s: expected error", name)
		}
		if name == "huge hw" {
			if err := c.Validate("bcm2711"); err == nil {
				t.Errorf("huge hw on pi4: expected error")
			}
			if err := c.Validate("bcm2712"); err != nil {
				t.Errorf("huge on pi5 (software) should be ok: %v", err)
			}
		}
	}
}

func TestRotation(t *testing.T) {
	c := DefaultCamera()
	if err := c.SetRotation(180); err != nil || c.Rotation() != 180 {
		t.Errorf("rotation 180 failed")
	}
	if err := c.SetRotation(90); err == nil {
		t.Errorf("90 should fail")
	}
}

func TestSetAuth(t *testing.T) {
	d, _ := Parse(shippedConfig(t))
	if err := d.SetAuth(StreamAuth{AdminHash: "sha256:abc=", ViewerUser: "nvr", ViewerHash: "sha256:def="}); err != nil {
		t.Fatal(err)
	}
	if got := d.AuthUserNames(); !reflect.DeepEqual(got, []string{"any", "admin", "nvr"}) {
		t.Errorf("users = %v", got)
	}
	out, _ := d.Bytes()
	s := string(out)
	for _, want := range []string{`pass: "sha256:abc="`, `ips: ["127.0.0.1", "::1"]`, "ips: []", "action: playback"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "publish") {
		t.Error("nobody may publish")
	}
	// The default policy (no admin yet) must reproduce the shipped file.
	d2, _ := Parse(shippedConfig(t))
	_ = d2.SetAuth(StreamAuth{})
	out2, _ := d2.Bytes()
	if !bytes.Equal(out2, shippedConfig(t)) {
		t.Errorf("SetAuth(default) changed the shipped file:\n%s", out2)
	}
	d3, _ := Parse(shippedConfig(t))
	_ = d3.SetAuth(StreamAuth{Public: true})
	if got := d3.AuthUserNames(); !reflect.DeepEqual(got, []string{"any", "any"}) {
		t.Errorf("public users = %v", got)
	}
}

func newTestWriter(t *testing.T, validate func(path string) error) (*Writer, string) {
	t.Helper()
	dir := t.TempDir()
	live := filepath.Join(dir, "etc", "mediamtx.yml")
	_ = os.MkdirAll(filepath.Dir(live), 0o755)
	if err := os.WriteFile(live, shippedConfig(t), 0o640); err != nil {
		t.Fatal(err)
	}
	def := filepath.Join(dir, "default.yml")
	_ = os.WriteFile(def, shippedConfig(t), 0o644)
	bin := filepath.Join(dir, "mediamtx")
	_ = os.WriteFile(bin, []byte("#!/bin/false\n"), 0o755)
	run := &execx.Fake{Handler: func(c execx.Call) ([]byte, error) {
		if validate != nil {
			return nil, validate(c.Args[1])
		}
		return nil, nil
	}}
	return &Writer{Path: live, LastGood: filepath.Join(dir, "state", "last-good.yml"), Default: def, Binary: bin, Run: run}, dir
}

func TestWriterUpdate(t *testing.T) {
	w, _ := newTestWriter(t, nil)
	err := w.Update(context.Background(), func(d *Doc) error {
		c, _ := d.Camera(CamPath)
		c.Width = 1280
		d.SetCamera(CamPath, c)
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := w.Load()
	c, _ := d.Camera(CamPath)
	if c.Width != 1280 {
		t.Errorf("width = %d", c.Width)
	}
	lg, err := os.ReadFile(w.LastGood)
	if err != nil || !bytes.Contains(lg, []byte("rpiCameraWidth: 1280")) {
		t.Errorf("last-good not saved: %v", err)
	}
	// A rejected config must leave the live file untouched.
	w.Run = &execx.Fake{Handler: func(execx.Call) ([]byte, error) { return []byte("ERR: bad"), errors.New("exit status 1") }}
	before, _ := os.ReadFile(w.Path)
	err = w.Update(context.Background(), func(d *Doc) error {
		c, _ := d.Camera(CamPath)
		c.Width = 640
		d.SetCamera(CamPath, c)
		return nil
	}, nil)
	if err == nil {
		t.Fatal("expected validation error")
	}
	after, _ := os.ReadFile(w.Path)
	if !bytes.Equal(before, after) {
		t.Error("live file changed despite failed validation")
	}
}

func TestWriterSpacing(t *testing.T) {
	w, _ := newTestWriter(t, nil)
	start := time.Now()
	for _, width := range []int{1280, 640} {
		if err := w.Update(context.Background(), func(d *Doc) error {
			c, _ := d.Camera(CamPath)
			c.Width = width
			d.SetCamera(CamPath, c)
			return nil
		}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if el := time.Since(start); el < minReloadSpacing {
		t.Errorf("two writes took %v; expected at least %v", el, minReloadSpacing)
	}
}

func TestWriterVerifyRetouch(t *testing.T) {
	w, _ := newTestWriter(t, nil)
	calls := 0
	verify := func(ctx context.Context, d *Doc) error {
		calls++
		if calls < 3 {
			return errors.New("not yet")
		}
		return nil
	}
	if err := w.Update(context.Background(), func(d *Doc) error {
		c, _ := d.Camera(CamPath)
		c.FPS = 25
		d.SetCamera(CamPath, c)
		return nil
	}, verify); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Errorf("verify calls = %d", calls)
	}
	notRunning := func(context.Context, *Doc) error { return ErrNotRunning }
	if err := w.Update(context.Background(), func(d *Doc) error {
		c, _ := d.Camera(CamPath)
		c.FPS = 24
		d.SetCamera(CamPath, c)
		return nil
	}, notRunning); err != nil {
		t.Errorf("not running must not fail: %v", err)
	}
}

func TestPrecheck(t *testing.T) {
	broken := []byte("this: [is: not valid")
	w, _ := newTestWriter(t, func(path string) error {
		b, _ := os.ReadFile(path)
		if bytes.Equal(b, broken) {
			return errors.New("invalid")
		}
		return nil
	})
	// Valid file: nothing to do, last-good seeded.
	msg, err := w.Precheck(context.Background())
	if err != nil || msg != "" {
		t.Fatalf("precheck on valid file: %q %v", msg, err)
	}
	if _, err := os.Stat(w.LastGood); err != nil {
		t.Errorf("last-good not seeded: %v", err)
	}
	// Broken file: restored from last-good.
	_ = os.WriteFile(w.Path, broken, 0o640)
	msg, err = w.Precheck(context.Background())
	if err != nil || msg == "" {
		t.Fatalf("precheck on broken file: %q %v", msg, err)
	}
	b, _ := os.ReadFile(w.Path)
	if !bytes.Equal(b, shippedConfig(t)) {
		t.Error("file not restored")
	}
	if _, err := os.Stat(w.Path + ".broken"); err != nil {
		t.Error("broken copy not kept")
	}
	// Missing file and missing last-good: restored from default.
	_ = os.Remove(w.Path)
	_ = os.Remove(w.LastGood)
	if _, err := w.Precheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(w.Path); err != nil {
		t.Error("not restored from default")
	}
}
