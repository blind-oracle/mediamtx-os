package netcfg

import (
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Keyfile is a parsed NetworkManager keyfile (INI, GKeyFile escaping).
type Keyfile map[string]map[string]string

// ParseKeyfile parses keyfile content (GLib key-file rules).
func ParseKeyfile(b []byte) Keyfile {
	kf := Keyfile{}
	section := ""
	for _, raw := range strings.Split(string(b), "\n") {
		raw = strings.TrimSuffix(raw, "\r")
		line := strings.TrimSpace(raw)
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' && line[len(line)-1] == ']' {
			section = line[1 : len(line)-1]
			if kf[section] == nil {
				kf[section] = map[string]string{}
			}
			continue
		}
		k, v, ok := strings.Cut(raw, "=")
		if !ok || section == "" {
			continue
		}
		// Like GLib: leading whitespace of a value is dropped (a real
		// leading space is written as \s), trailing whitespace is kept.
		kf[section][strings.TrimSpace(k)] = unescapeGKeyFile(strings.TrimLeft(v, " \t"))
	}
	return kf
}

func unescapeGKeyFile(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 's':
				sb.WriteByte(' ')
			case 'n':
				sb.WriteByte('\n')
			case 't':
				sb.WriteByte('\t')
			case 'r':
				sb.WriteByte('\r')
			default:
				sb.WriteByte(s[i])
			}
			continue
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

var reByteList = regexp.MustCompile(`^(\d{1,3};)+$`)

// decodeSSID undoes NetworkManager's SSID encoding on top of the GLib
// escaping (libnm-core nm-keyfile.c, ssid_writer/get_bytes): SSIDs with
// non-printable or non-ASCII bytes are written as a byte list
// ("72;111;109;101;"); printable ones as a string with each ';' escaped as
// "\;" so that e.g. "16;17;" is not mistaken for a byte list.
func decodeSSID(v string) string {
	if !reByteList.MatchString(v) {
		return strings.ReplaceAll(v, `\;`, ";")
	}
	var b []byte
	for _, part := range strings.Split(strings.TrimSuffix(v, ";"), ";") {
		n, err := strconv.Atoi(part)
		if err != nil || n > 255 {
			return v
		}
		b = append(b, byte(n))
	}
	return string(b)
}

// Get returns section.key.
func (k Keyfile) Get(section, key string) string { return k[section][key] }

// IPv4 extracts the IPv4 settings.
func (k Keyfile) IPv4() IPv4 {
	var c IPv4
	sec := k["ipv4"]
	if sec == nil || sec["method"] != "manual" {
		return c
	}
	addr := sec["address1"]
	if a, gw, ok := strings.Cut(addr, ","); ok {
		addr = a
		if g, err := netip.ParseAddr(gw); err == nil {
			c.Gateway = g
		}
	}
	if p, err := netip.ParsePrefix(addr); err == nil {
		c.Address = p
	}
	if g, err := netip.ParseAddr(sec["gateway"]); err == nil {
		c.Gateway = g
	}
	for _, d := range strings.FieldsFunc(sec["dns"], func(r rune) bool { return r == ';' || r == ',' }) {
		if a, err := netip.ParseAddr(strings.TrimSpace(d)); err == nil {
			c.DNS = append(c.DNS, a)
		}
	}
	return c
}

// ReadWifi reads our Wi-Fi profile (nil if absent). The PSK is included so a
// settings change that keeps the SSID can keep the password.
func (m *Manager) ReadWifi() *Wifi {
	b, err := os.ReadFile(m.KeyfilePath(WifiProfile))
	if err != nil {
		return nil
	}
	kf := ParseKeyfile(b)
	w := &Wifi{
		SSID:   decodeSSID(kf.Get("wifi", "ssid")),
		Hidden: kf.Get("wifi", "hidden") == "true",
		PSK:    kf.Get("wifi-security", "psk"),
		IPv4:   kf.IPv4(),
	}
	switch kf.Get("wifi-security", "key-mgmt") {
	case "sae":
		w.Security = SecurityWPA3
	case "wpa-psk":
		w.Security = SecurityAuto
	default:
		w.Security = SecurityOpen
	}
	return w
}

// ReadEth reads our Ethernet profile (nil if absent = DHCP).
func (m *Manager) ReadEth() *Eth {
	b, err := os.ReadFile(m.KeyfilePath(EthProfile))
	if err != nil {
		return nil
	}
	return &Eth{IPv4: ParseKeyfile(b).IPv4()}
}
