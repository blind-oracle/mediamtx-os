package validate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSSIDAndPSK(t *testing.T) {
	ok := []string{"Home", "🏠 Net", strings.Repeat("a", 32), "with;semi=colon\\"}
	for _, s := range ok {
		if err := SSID(s); err != nil {
			t.Errorf("SSID(%q): %v", s, err)
		}
	}
	for _, s := range []string{"", strings.Repeat("a", 33), "bad\nline", "tab\there"} {
		if err := SSID(s); err == nil {
			t.Errorf("SSID(%q) accepted", s)
		}
	}
	for _, p := range []string{"12345678", "pa#ss \"word\"", strings.Repeat("x", 63), strings.Repeat("ab", 32)} {
		if err := PSK(p); err != nil {
			t.Errorf("PSK(%q): %v", p, err)
		}
	}
	for _, p := range []string{"short", strings.Repeat("x", 64), "café-password"} {
		if err := PSK(p); err == nil {
			t.Errorf("PSK(%q) accepted", p)
		}
	}
}

func TestCountryHostname(t *testing.T) {
	if cc, err := Country(" de "); err != nil || cc != "DE" {
		t.Errorf("Country: %q %v", cc, err)
	}
	for _, c := range []string{"XX", "USA", "", "00"} {
		if _, err := Country(c); err == nil {
			t.Errorf("Country(%q) accepted", c)
		}
	}
	if h, err := Hostname("Garage-Cam.local"); err != nil || h != "garage-cam" {
		t.Errorf("Hostname: %q %v", h, err)
	}
	for _, h := range []string{"-x", "x-", "a b", "a_b", "localhost", strings.Repeat("a", 64), "a.b"} {
		if _, err := Hostname(h); err == nil {
			t.Errorf("Hostname(%q) accepted", h)
		}
	}
}

func TestTimezone(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "Europe"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "Europe", "Berlin"), []byte("TZif"), 0o644)
	if err := Timezone("Europe/Berlin", dir); err != nil {
		t.Error(err)
	}
	for _, tz := range []string{"Europe", "../etc/passwd", "Europe/../../x", "Mars/Base", ""} {
		if err := Timezone(tz, dir); err == nil {
			t.Errorf("Timezone(%q) accepted", tz)
		}
	}
}

func TestIPv4(t *testing.T) {
	if p, err := IPv4Prefix("192.168.1.50/24"); err != nil || p.Bits() != 24 {
		t.Errorf("IPv4Prefix: %v %v", p, err)
	}
	for _, s := range []string{"192.168.1.50", "192.168.1.0/24", "::1/64", "300.1.1.1/24", "10.0.0.1/0"} {
		if _, err := IPv4Prefix(s); err == nil {
			t.Errorf("IPv4Prefix(%q) accepted", s)
		}
	}
	if _, err := IPv4Prefix("192.168.1.50"); err == nil || !strings.Contains(err.Error(), "/24") {
		t.Errorf("missing prefix should suggest /24: %v", err)
	}
	if d, err := DNSList("1.1.1.1, 9.9.9.9;2606:4700::1111"); err != nil || len(d) != 3 {
		t.Errorf("DNSList: %v %v", d, err)
	}
	if _, err := DNSList("1.1.1.1,dns.google"); err == nil {
		t.Error("DNS name accepted")
	}
}

func TestUsersPasswordsKeys(t *testing.T) {
	if err := LinuxUser("admin"); err != nil {
		t.Error(err)
	}
	for _, u := range []string{"root", "Admin", "1abc", "mediamtx", "a b"} {
		if err := LinuxUser(u); err == nil {
			t.Errorf("LinuxUser(%q) accepted", u)
		}
	}
	if err := StreamUser("nvr.1"); err != nil {
		t.Error(err)
	}
	for _, u := range []string{"any", "ANY", "a:b", ""} {
		if err := StreamUser(u); err == nil {
			t.Errorf("StreamUser(%q) accepted", u)
		}
	}
	if err := Password("eight ch"); err != nil {
		t.Error(err)
	}
	for _, p := range []string{"short", "has\nnewline!"} {
		if err := Password(p); err == nil {
			t.Errorf("Password(%q) accepted", p)
		}
	}
	if err := SSHAuthorizedKey("ssh-ed25519 AAAAC3Nz me@host"); err != nil {
		t.Error(err)
	}
	for _, k := range []string{"AAAAC3Nz", "rsa AAAA x", "ssh-rsa"} {
		if err := SSHAuthorizedKey(k); err == nil {
			t.Errorf("SSHAuthorizedKey(%q) accepted", k)
		}
	}
	for in, want := range map[string]bool{"YES": true, "on": true, "0": false, "No": false} {
		if got, err := Bool(in); err != nil || got != want {
			t.Errorf("Bool(%q) = %v %v", in, got, err)
		}
	}
	if _, err := Bool("maybe"); err == nil {
		t.Error("Bool(maybe) accepted")
	}
}
