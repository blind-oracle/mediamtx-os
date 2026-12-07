// Package validate holds the input validators shared by the boot-file applier
// and the agent API, so both accept exactly the same values.
package validate

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SSID checks a Wi-Fi network name: 1–32 bytes, no control characters.
func SSID(s string) error {
	if s == "" {
		return errors.New("Wi-Fi network name is empty")
	}
	if len(s) > 32 {
		return fmt.Errorf("Wi-Fi network name is %d bytes long; the maximum is 32", len(s))
	}
	if !utf8.ValidString(s) {
		return errors.New("Wi-Fi network name is not valid UTF-8")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return errors.New("Wi-Fi network name contains control characters")
		}
	}
	return nil
}

var reHex64 = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// PSK checks a WPA passphrase: 8–63 printable ASCII characters, or exactly 64
// hex digits (a raw pre-shared key).
func PSK(s string) error {
	if reHex64.MatchString(s) {
		return nil
	}
	if len(s) < 8 || len(s) > 63 {
		return fmt.Errorf("Wi-Fi password must be 8–63 characters (got %d)", utf8.RuneCountInString(s))
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return errors.New("Wi-Fi password may only contain printable ASCII characters (WPA requirement)")
		}
	}
	return nil
}

// Country normalises and checks an ISO 3166-1 alpha-2 country code.
func Country(cc string) (string, error) {
	cc = strings.ToUpper(strings.TrimSpace(cc))
	if len(cc) != 2 || !strings.Contains(" "+iso3166+" ", " "+cc+" ") {
		return "", fmt.Errorf("%q is not a two-letter ISO 3166 country code (e.g. US, GB, DE)", cc)
	}
	return cc, nil
}

var reHostname = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Hostname normalises (lower-case) and checks a single-label RFC 1123 host name.
func Hostname(h string) (string, error) {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimSuffix(h, ".local")
	if !reHostname.MatchString(h) {
		return "", fmt.Errorf("%q is not a valid host name: use 1–63 letters, digits and '-', not starting or ending with '-'", h)
	}
	if h == "localhost" {
		return "", errors.New("host name 'localhost' is reserved")
	}
	return h, nil
}

var reTimezone = regexp.MustCompile(`^[A-Za-z0-9_+\-]+(/[A-Za-z0-9_+\-]+)*$`)

// Timezone checks an IANA time zone name exists below zoneinfoDir.
func Timezone(tz, zoneinfoDir string) error {
	if !reTimezone.MatchString(tz) || strings.Contains(tz, "..") {
		return fmt.Errorf("%q is not a valid time zone name (e.g. Europe/Berlin)", tz)
	}
	st, err := os.Stat(filepath.Join(zoneinfoDir, tz))
	if err != nil || st.IsDir() {
		return fmt.Errorf("unknown time zone %q (e.g. Europe/Berlin, America/New_York, Etc/UTC)", tz)
	}
	return nil
}

// IPv4Prefix parses a static IPv4 address in CIDR form, e.g. 192.168.1.50/24.
// A bare address is rejected because guessing the prefix length silently
// breaks networks.
func IPv4Prefix(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	p, err := netip.ParsePrefix(s)
	if err != nil {
		if _, aerr := netip.ParseAddr(s); aerr == nil {
			return netip.Prefix{}, fmt.Errorf("%q is missing the network size; write it like %s/24", s, s)
		}
		return netip.Prefix{}, fmt.Errorf("%q is not a valid IPv4 address with prefix (e.g. 192.168.1.50/24)", s)
	}
	if !p.Addr().Is4() {
		return netip.Prefix{}, fmt.Errorf("%q is not an IPv4 address", s)
	}
	if p.Bits() < 1 || p.Bits() > 32 {
		return netip.Prefix{}, fmt.Errorf("%q has an invalid prefix length", s)
	}
	if p.Bits() < 31 && p.Addr() == p.Masked().Addr() {
		return netip.Prefix{}, fmt.Errorf("%q is a network address, not a host address", s)
	}
	return p, nil
}

// IPv4Addr parses a single IPv4 address.
func IPv4Addr(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil || !a.Is4() {
		return netip.Addr{}, fmt.Errorf("%q is not a valid IPv4 address", s)
	}
	return a, nil
}

// DNSList parses a comma- or space-separated list of IP addresses (v4 or v6).
func DNSList(s string) ([]netip.Addr, error) {
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' || r == '\t' })
	var out []netip.Addr
	for _, f := range fields {
		a, err := netip.ParseAddr(f)
		if err != nil {
			return nil, fmt.Errorf("%q is not a valid DNS server address", f)
		}
		out = append(out, a)
	}
	if len(out) > 4 {
		return nil, errors.New("at most 4 DNS servers are supported")
	}
	return out, nil
}

// Bool parses yes/no style booleans.
func Bool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "yes", "y", "true", "on", "1", "enable", "enabled":
		return true, nil
	case "no", "n", "false", "off", "0", "disable", "disabled":
		return false, nil
	}
	return false, fmt.Errorf("%q is not yes or no", s)
}

var reLinuxUser = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

var reservedUsers = map[string]bool{
	"root": true, "daemon": true, "bin": true, "sys": true, "sync": true, "games": true,
	"man": true, "lp": true, "mail": true, "news": true, "uucp": true, "proxy": true,
	"www-data": true, "backup": true, "list": true, "irc": true, "nobody": true,
	"mediamtx": true, "mtxweb": true, "systemd-network": true, "systemd-timesync": true,
	"messagebus": true, "avahi": true, "sshd": true, "polkitd": true,
}

// LinuxUser checks a login name for an SSH account.
func LinuxUser(s string) error {
	if !reLinuxUser.MatchString(s) {
		return fmt.Errorf("%q is not a valid user name: use lower-case letters, digits, '_' and '-'", s)
	}
	if reservedUsers[s] {
		return fmt.Errorf("user name %q is reserved", s)
	}
	return nil
}

var reStreamUser = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)

// StreamUser checks a MediaMTX viewer user name.
func StreamUser(s string) error {
	if !reStreamUser.MatchString(s) {
		return fmt.Errorf("%q is not a valid stream user name: use 1–32 letters, digits, '.', '_' or '-'", s)
	}
	if strings.EqualFold(s, "any") {
		return errors.New("stream user name 'any' is reserved")
	}
	return nil
}

// Password checks a password used for the web UI, streams or SSH.
func Password(s string) error {
	n := utf8.RuneCountInString(s)
	if n < 8 {
		return fmt.Errorf("password must be at least 8 characters (got %d)", n)
	}
	if len(s) > 256 {
		return errors.New("password is too long (maximum 256 bytes)")
	}
	if !utf8.ValidString(s) {
		return errors.New("password is not valid UTF-8")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return errors.New("password contains control characters")
		}
	}
	return nil
}

// SSHAuthorizedKey does a light sanity check on an OpenSSH public key line.
func SSHAuthorizedKey(s string) error {
	f := strings.Fields(s)
	if len(f) < 2 {
		return errors.New("SSH key must look like 'ssh-ed25519 AAAA... comment'")
	}
	switch {
	case strings.HasPrefix(f[0], "ssh-"), strings.HasPrefix(f[0], "ecdsa-sha2-"),
		strings.HasPrefix(f[0], "sk-ssh-"), strings.HasPrefix(f[0], "sk-ecdsa-"):
	default:
		return fmt.Errorf("unsupported SSH key type %q", f[0])
	}
	if strings.ContainsAny(s, "\r\n") {
		return errors.New("SSH key must be a single line")
	}
	return nil
}

// iso3166 lists ISO 3166-1 alpha-2 codes (as accepted by raspi-config, which
// checks /usr/share/zoneinfo/iso3166.tab).
const iso3166 = "AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ " +
	"CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR " +
	"GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP " +
	"KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT " +
	"MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW " +
	"SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG " +
	"UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW"
