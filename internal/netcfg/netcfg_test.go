package netcfg

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mediamtx-os/internal/execx"
)

func TestWifiArgs(t *testing.T) {
	w := Wifi{
		SSID: "My Net; \\ = ok", PSK: "pa#ss\"word", Hidden: true, Security: SecurityAuto,
		IPv4: IPv4{
			Address: netip.MustParsePrefix("192.168.1.50/24"),
			Gateway: netip.MustParseAddr("192.168.1.1"),
			DNS:     []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("9.9.9.9")},
		},
	}
	got := WifiArgs(w)
	want := []string{
		"connection", "add", "type", "wifi", "con-name", "mediamtx-os-wifi", "ifname", "wlan0",
		"ssid", "My Net; \\ = ok",
		"connection.uuid", stableUUID(WifiProfile),
		"connection.autoconnect", "yes", "connection.autoconnect-priority", "10",
		"802-11-wireless.hidden", "yes", "802-11-wireless.powersave", "2",
		"802-11-wireless-security.key-mgmt", "wpa-psk", "802-11-wireless-security.psk", "pa#ss\"word",
		"ipv4.method", "manual", "ipv4.addresses", "192.168.1.50/24", "ipv4.gateway", "192.168.1.1",
		"ipv4.dns", "1.1.1.1,9.9.9.9", "ipv6.method", "auto",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WifiArgs:\n got %q\nwant %q", got, want)
	}
}

func TestWifiArgsSecurityModes(t *testing.T) {
	has := func(args []string, s string) bool {
		for _, a := range args {
			if a == s {
				return true
			}
		}
		return false
	}
	if a := WifiArgs(Wifi{SSID: "x", PSK: "12345678", Security: SecurityWPA3}); !has(a, "sae") {
		t.Errorf("wpa3 should use sae: %q", a)
	}
	if a := WifiArgs(Wifi{SSID: "x", Security: SecurityOpen, PSK: "ignored1"}); has(a, "802-11-wireless-security.key-mgmt") {
		t.Errorf("open must not set key-mgmt: %q", a)
	}
	if a := WifiArgs(Wifi{SSID: "x", Security: SecurityAuto}); has(a, "802-11-wireless-security.key-mgmt") {
		t.Errorf("auto without password is open: %q", a)
	}
	if a := WifiArgs(Wifi{SSID: "x"}); !has(a, "auto") {
		t.Errorf("DHCP expected: %q", a)
	}
}

func TestEthArgsDHCP(t *testing.T) {
	a := EthArgs(Eth{})
	if a[len(a)-3] != "auto" {
		t.Errorf("expected ipv4.method auto: %q", a)
	}
}

func TestStableUUID(t *testing.T) {
	u := stableUUID(WifiProfile)
	if len(u) != 36 || u[14] != '5' || u != stableUUID(WifiProfile) || u == stableUUID(EthProfile) {
		t.Errorf("bad uuid %q", u)
	}
}

func TestSplitTerse(t *testing.T) {
	got := SplitTerse(`*:My\:Net\\x:70:WPA2:6`)
	want := []string{"*", `My:Net\x`, "70", "WPA2", "6"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestParseScan(t *testing.T) {
	out := []byte(" :Home:40:WPA2:1\n*:Home:70:WPA2:36\n :Cafe\\:Free:30::11\n : :10:WPA2:1\n::5:WPA2:6\n")
	aps := ParseScan(out)
	if len(aps) != 3 {
		t.Fatalf("got %d aps: %+v", len(aps), aps)
	}
	if aps[0].SSID != "Home" || aps[0].Signal != 70 || !aps[0].InUse || aps[0].Channel != "36" {
		t.Errorf("merge failed: %+v", aps[0])
	}
	if aps[1].SSID != "Cafe:Free" || aps[1].Security != "" {
		t.Errorf("escape failed: %+v", aps[1])
	}
}

func fakeNM(fail map[string]error) *execx.Fake {
	return &execx.Fake{Handler: func(c execx.Call) ([]byte, error) {
		if c.Name == "nmcli" && len(c.Args) > 0 && c.Args[0] == "--offline" {
			return []byte("[connection]\nid=" + c.Args[6] + "\n"), nil
		}
		key := strings.Join(append([]string{c.Name}, c.Args...), " ")
		for prefix, err := range fail {
			if strings.HasPrefix(key, prefix) {
				return nil, err
			}
		}
		return nil, nil
	}}
}

func TestApplyLiveSuccess(t *testing.T) {
	dir := t.TempDir()
	run := fakeNM(nil)
	m := &Manager{Run: run, Dir: dir}
	if err := m.ApplyLive(context.Background(), WifiProfile, WifiArgs(Wifi{SSID: "x", PSK: "12345678"}), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, "mediamtx-os-wifi.nmconnection"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", st.Mode().Perm())
	}
	cmds := run.Commands()
	if !strings.HasPrefix(cmds[len(cmds)-1], "nmcli -w 5 connection up id mediamtx-os-wifi") {
		t.Errorf("last command = %q", cmds[len(cmds)-1])
	}
}

func TestApplyLiveRollsBack(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mediamtx-os-wifi.nmconnection")
	if err := os.WriteFile(path, []byte("OLD"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Run: fakeNM(map[string]error{"nmcli -w 5 connection up": errors.New("secrets were required")}), Dir: dir}
	err := m.ApplyLive(context.Background(), WifiProfile, WifiArgs(Wifi{SSID: "x", PSK: "wrongpass"}), 5*time.Second)
	var rb *RolledBackError
	if !errors.As(err, &rb) {
		t.Fatalf("expected RolledBackError, got %v", err)
	}
	b, _ := os.ReadFile(path)
	if string(b) != "OLD" {
		t.Errorf("previous keyfile not restored: %q", b)
	}
}

func TestApplyLiveRollbackRemovesNew(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{Run: fakeNM(map[string]error{"nmcli -w 5 connection up": errors.New("timeout")}), Dir: dir}
	_ = m.ApplyLive(context.Background(), EthProfile, EthArgs(Eth{}), 5*time.Second)
	if _, err := os.Stat(filepath.Join(dir, "mediamtx-os-eth.nmconnection")); !os.IsNotExist(err) {
		t.Errorf("new keyfile should have been removed, stat err = %v", err)
	}
}

func TestEnableWireless(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ in, want string }{
		{"[main]\nWirelessEnabled=false\nNetworkingEnabled=true\n", "[main]\nWirelessEnabled=true\nNetworkingEnabled=true\n"},
		{"[main]\nNetworkingEnabled=true\n", "[main]\nWirelessEnabled=true\nNetworkingEnabled=true\n"},
		{"", "[main]\nWirelessEnabled=true\n"},
	} {
		state := filepath.Join(dir, "nm", "NetworkManager.state")
		_ = os.MkdirAll(filepath.Dir(state), 0o755)
		if tc.in != "" {
			_ = os.WriteFile(state, []byte(tc.in), 0o644)
		} else {
			_ = os.Remove(state)
		}
		rfdir := filepath.Join(dir, "rfkill")
		_ = os.MkdirAll(rfdir, 0o755)
		_ = os.WriteFile(filepath.Join(rfdir, "platform-x:wlan"), []byte("1\n"), 0o644)
		run := &execx.Fake{}
		r := &Radio{Run: run, NMStateFile: state, RfkillStateDir: rfdir}
		if err := r.EnableWireless(context.Background()); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(state)
		if string(b) != tc.want {
			t.Errorf("state = %q, want %q", b, tc.want)
		}
		rf, _ := os.ReadFile(filepath.Join(rfdir, "platform-x:wlan"))
		if string(rf) != "0\n" {
			t.Errorf("rfkill state = %q", rf)
		}
		if got := run.Commands(); len(got) != 1 || got[0] != "rfkill unblock wifi" {
			t.Errorf("commands = %q", got)
		}
	}
}

func TestParseKeyfile(t *testing.T) {
	// As nmcli writes it: NM escapes ';' in the SSID as "\;", then GLib
	// escapes the backslash and the leading space.
	kf := ParseKeyfile([]byte("[connection]\nid=x\n\n[wifi]\nssid=\\sMy\\\\;Net \nhidden=true\n\n[wifi-security]\nkey-mgmt=wpa-psk\npsk=a\\\\b \n\n[ipv4]\naddress1=192.168.1.5/24,192.168.1.1\ndns=1.1.1.1;9.9.9.9;\nmethod=manual\n"))
	if got := decodeSSID(kf.Get("wifi", "ssid")); got != " My;Net " {
		t.Errorf("ssid = %q", got)
	}
	if got := kf.Get("wifi-security", "psk"); got != "a\\b " {
		t.Errorf("psk = %q", got)
	}
	ip := kf.IPv4()
	if ip.Address.String() != "192.168.1.5/24" || ip.Gateway.String() != "192.168.1.1" || len(ip.DNS) != 2 {
		t.Errorf("ipv4 = %+v", ip)
	}
	for in, want := range map[string]string{
		"72;111;109;101;":    "Home",
		`16\;17\;`:           "16;17;", // text that looks like a byte list
		`a\\;b`:              `a\;b`,   // backslash before a semicolon
		`back\slash`:         `back\slash`,
		"67;97;102;195;169;": "Caf\u00e9",
		"300;":               "300;", // not a byte
	} {
		if got := decodeSSID(in); got != want {
			t.Errorf("decodeSSID(%q) = %q, want %q", in, got, want)
		}
	}
}
