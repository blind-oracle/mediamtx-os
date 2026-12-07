//go:build nmcli

// Round-trip tests with the real nmcli (run in a Debian container in CI:
// make test-nmcli). They prove that awkward SSIDs and passwords survive
// keyfile generation and that we can read them back.
package netcfg

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"mediamtx-os/internal/execx"
)

func TestNmcliRoundTrip(t *testing.T) {
	m := &Manager{Run: execx.Exec{}, Dir: t.TempDir()}
	cases := []Wifi{
		{SSID: "Home", PSK: "simple-password"},
		{SSID: "My Home Network", PSK: "pass with spaces"},
		{SSID: " leading and trailing ", PSK: " spaced password "},
		{SSID: "semi;colon=equals\\back", PSK: `quote"hash#back\slash;semi`},
		{SSID: "Café ☕ 🏠", PSK: "unicode-ssid-ok"},
		{SSID: "exactly-thirty-two-bytes-long-id", PSK: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
		{SSID: "Open Net", Security: SecurityOpen},
		{SSID: "WPA3", PSK: "wpa3-only-pass", Security: SecurityWPA3, Hidden: true},
		{SSID: "Static", PSK: "static-pass", IPv4: IPv4{
			Address: netip.MustParsePrefix("192.168.1.50/24"), Gateway: netip.MustParseAddr("192.168.1.1"),
			DNS: []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("9.9.9.9")}}},
	}
	for _, w := range cases {
		t.Run(w.SSID, func(t *testing.T) {
			if w.Security == "" {
				w.Security = SecurityAuto
			}
			if err := m.Write(context.Background(), WifiProfile, WifiArgs(w)); err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(filepath.Join(m.Dir, WifiProfile+".nmconnection"))
			got := m.ReadWifi()
			if got == nil {
				t.Fatalf("ReadWifi = nil; keyfile:\n%s", b)
			}
			if got.SSID != w.SSID || got.PSK != w.PSK || got.Hidden != w.Hidden {
				t.Errorf("round trip mismatch:\n want %+v\n  got %+v\nkeyfile:\n%s", w, *got, b)
			}
			if w.IPv4.Static() && (got.IPv4.Address != w.IPv4.Address || got.IPv4.Gateway != w.IPv4.Gateway || len(got.IPv4.DNS) != 2) {
				t.Errorf("ipv4 mismatch: %+v\n%s", got.IPv4, b)
			}
		})
	}
	if err := m.Write(context.Background(), EthProfile, EthArgs(Eth{IPv4: IPv4{Address: netip.MustParsePrefix("10.0.0.5/8")}})); err != nil {
		t.Fatal(err)
	}
	if e := m.ReadEth(); e == nil || e.IPv4.Address.String() != "10.0.0.5/8" {
		t.Errorf("eth = %+v", e)
	}
}
