package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHashVerify(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("unexpected format %q", h)
	}
	if ok, err := VerifyPassword("correct horse", h); !ok || err != nil {
		t.Errorf("verify failed: %v", err)
	}
	if ok, _ := VerifyPassword("wrong", h); ok {
		t.Error("wrong password accepted")
	}
	if _, err := VerifyPassword("x", "$argon2id$v=19$m=999999999,t=1,p=1$AAAA$AAAA"); err == nil {
		t.Error("absurd parameters accepted")
	}
	if _, err := VerifyPassword("x", "plain"); err == nil {
		t.Error("garbage accepted")
	}
}

func TestMediaMTXHash(t *testing.T) {
	sum := sha256.Sum256([]byte("mypass"))
	want := "sha256:" + base64.StdEncoding.EncodeToString(sum[:])
	if got := MediaMTXHash("mypass"); got != want {
		t.Errorf("got %q want %q", got, want)
	}
	// Known value from the MediaMTX documentation example
	// (echo -n "testpass" | openssl dgst -binary -sha256 | openssl base64).
	if got := MediaMTXHash("testpass"); got != "sha256:E9JJ8stBJ7QM+nV4ZoUCeHk/gU3tPFh/5YieiJp6n2w=" {
		t.Errorf("got %q", got)
	}
}

func TestStore(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), "etc", "admin.json")}
	if _, err := s.Load(); !errors.Is(err, ErrNoAdmin) {
		t.Fatalf("expected ErrNoAdmin, got %v", err)
	}
	a, err := s.Create("h1")
	if err != nil || a.Epoch != 0 {
		t.Fatalf("create: %v %+v", err, a)
	}
	if _, err := s.Create("h2"); !errors.Is(err, ErrAdminExists) {
		t.Fatalf("second create should fail, got %v", err)
	}
	a, err = s.Set("h3")
	if err != nil || a.Epoch != 1 {
		t.Fatalf("set: %v %+v", err, a)
	}
	got, _ := s.Load()
	if got.Hash != "h3" || got.Epoch != 1 {
		t.Errorf("loaded %+v", got)
	}
}

func TestSessions(t *testing.T) {
	s := NewSessions([]byte("0123456789abcdef0123456789abcdef"), time.Hour)
	v, sess := s.Issue(3)
	got, err := s.Verify(v, 3)
	if err != nil || got.CSRF != sess.CSRF {
		t.Fatalf("verify: %v", err)
	}
	if _, err := s.Verify(v, 4); err == nil {
		t.Error("old epoch accepted")
	}
	tampered := strings.Replace(v, v[2:3], string(rune(v[2]^1)), 1)
	if _, err := s.Verify(tampered, 3); err == nil {
		t.Error("tampered cookie accepted")
	}
	other := NewSessions([]byte("ffffffffffffffffffffffffffffffff"), time.Hour)
	if _, err := other.Verify(v, 3); err == nil {
		t.Error("cookie signed with another key accepted")
	}
	expired := NewSessions([]byte("0123456789abcdef0123456789abcdef"), -time.Minute)
	ev, _ := expired.Issue(3)
	if _, err := s.Verify(ev, 3); err == nil {
		t.Error("expired cookie accepted")
	}
}

func TestCSRF(t *testing.T) {
	sess := Session{CSRF: "tok"}
	r := httptest.NewRequest("POST", "http://cam.local/api/x", nil)
	if err := CheckCSRF(r, sess); err == nil {
		t.Error("missing token accepted")
	}
	r.Header.Set("X-CSRF-Token", "tok")
	if err := CheckCSRF(r, sess); err != nil {
		t.Errorf("valid token rejected: %v", err)
	}
	r.Header.Set("Origin", "http://evil.example")
	if err := CheckCSRF(r, sess); err == nil {
		t.Error("cross origin accepted")
	}
	r.Header.Set("Origin", "http://cam.local")
	if err := CheckCSRF(r, sess); err != nil {
		t.Errorf("same origin rejected: %v", err)
	}
}

func TestRateLimiter(t *testing.T) {
	l := NewRateLimiter()
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	for i := 0; i < 4; i++ {
		l.Failure("1.2.3.4")
	}
	if ok, _ := l.Allow("1.2.3.4"); !ok {
		t.Error("blocked too early")
	}
	l.Failure("1.2.3.4")
	if ok, wait := l.Allow("1.2.3.4"); ok || wait != time.Second {
		t.Errorf("expected 1s block, got ok=%v wait=%v", ok, wait)
	}
	if ok, _ := l.Allow("5.6.7.8"); !ok {
		t.Error("other IP blocked")
	}
	now = now.Add(2 * time.Second)
	if ok, _ := l.Allow("1.2.3.4"); !ok {
		t.Error("still blocked after wait")
	}
	l.Success("1.2.3.4")
	if ok, _ := l.Allow("1.2.3.4"); !ok {
		t.Error("blocked after success")
	}
}

func TestHostAllowed(t *testing.T) {
	cases := map[string]bool{
		"192.168.1.5":       true,
		"192.168.1.5:80":    true,
		"[fe80::1]:80":      true,
		"cam":               true,
		"CAM.local":         true,
		"cam.local.":        true,
		"localhost:8080":    true,
		"evil.example":      false,
		"cam.evil.example":  false,
		"":                  false,
		"cam.local.example": false,
	}
	for host, want := range cases {
		if got := HostAllowed(host, "cam"); got != want {
			t.Errorf("HostAllowed(%q) = %v, want %v", host, got, want)
		}
	}
}
