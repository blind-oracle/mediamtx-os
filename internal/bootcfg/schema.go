package bootcfg

import (
	"fmt"
	"strings"
)

// Group is a set of keys applied together. A group is re-applied only when one
// of its values changed, so editing HOSTNAME does not undo a Wi-Fi change made
// in the web UI.
type Group string

// Setting groups, in apply order.
const (
	GroupCountry  Group = "country"
	GroupWifi     Group = "wifi"
	GroupEth      Group = "eth"
	GroupHostname Group = "hostname"
	GroupTimezone Group = "timezone"
	GroupAdmin    Group = "admin"
	GroupStream   Group = "stream"
	GroupCamera   Group = "camera"
	GroupSSH      Group = "ssh"
)

// GroupOrder is the order in which groups are applied.
var GroupOrder = []Group{
	GroupCountry, GroupWifi, GroupEth, GroupHostname, GroupTimezone,
	GroupAdmin, GroupStream, GroupCamera, GroupSSH,
}

// Key describes one supported setting.
type Key struct {
	Name    string
	Group   Group
	Secret  bool   // never echoed in status output
	Multi   bool   // may be repeated; values accumulate
	Default string // value that means "nothing to do" (besides empty)
	Example string
	Doc     string
}

// Keys is the registry of supported settings. docs/configuration.md is
// generated from it (mediamtx-os gen-docs).
var Keys = []Key{
	{Name: "WIFI_SSID", Group: GroupWifi, Example: "My Home Wi-Fi", Doc: "Wi-Fi network name. Empty = no Wi-Fi (Ethernet only)."},
	{Name: "WIFI_PASSWORD", Group: GroupWifi, Secret: true, Example: "correct horse battery", Doc: "Wi-Fi password (8–63 characters). Empty = open network."},
	{Name: "WIFI_COUNTRY", Group: GroupCountry, Example: "US", Doc: "Two-letter country code (US, GB, DE, …). Required for Wi-Fi to use all legal channels."},
	{Name: "WIFI_HIDDEN", Group: GroupWifi, Default: "no", Example: "no", Doc: "`yes` if the network does not broadcast its name."},
	{Name: "WIFI_SECURITY", Group: GroupWifi, Default: "auto", Example: "auto", Doc: "`auto` (WPA2, also joins WPA2/WPA3 networks), `wpa2`, `wpa3` or `open`."},
	{Name: "WIFI_ADDRESS", Group: GroupWifi, Example: "192.168.1.50/24", Doc: "Static IPv4 address with prefix length. Empty = DHCP."},
	{Name: "WIFI_GATEWAY", Group: GroupWifi, Example: "192.168.1.1", Doc: "Default gateway for a static Wi-Fi address."},
	{Name: "WIFI_DNS", Group: GroupWifi, Example: "1.1.1.1,9.9.9.9", Doc: "DNS servers for a static Wi-Fi address (comma separated)."},
	{Name: "ETH_ADDRESS", Group: GroupEth, Example: "192.168.1.51/24", Doc: "Static IPv4 address for Ethernet. Empty = DHCP."},
	{Name: "ETH_GATEWAY", Group: GroupEth, Example: "192.168.1.1", Doc: "Default gateway for a static Ethernet address."},
	{Name: "ETH_DNS", Group: GroupEth, Example: "1.1.1.1", Doc: "DNS servers for a static Ethernet address (comma separated)."},
	{Name: "HOSTNAME", Group: GroupHostname, Example: "garage-cam", Doc: "Device name; the web UI is then at http://NAME.local/. Empty = mediamtx-XXXX."},
	{Name: "TIMEZONE", Group: GroupTimezone, Example: "Europe/Berlin", Doc: "IANA time zone used for logs and the text overlay."},
	{Name: "ADMIN_PASSWORD", Group: GroupAdmin, Secret: true, Example: "a-long-secret", Doc: "Password of user `admin` for the web UI and streams. Empty = set it in the browser on first visit."},
	{Name: "STREAM_AUTH", Group: GroupStream, Default: "yes", Example: "yes", Doc: "`no` lets anyone on your network watch the streams without a password."},
	{Name: "STREAM_USER", Group: GroupStream, Example: "nvr", Doc: "Optional extra read-only stream account (e.g. for an NVR)."},
	{Name: "STREAM_PASSWORD", Group: GroupStream, Secret: true, Example: "another-secret", Doc: "Password for STREAM_USER."},
	{Name: "CAMERA_RESOLUTION", Group: GroupCamera, Example: "1920x1080", Doc: "Stream resolution WIDTHxHEIGHT. Empty = board default."},
	{Name: "CAMERA_FPS", Group: GroupCamera, Example: "30", Doc: "Frames per second."},
	{Name: "CAMERA_BITRATE", Group: GroupCamera, Example: "4000", Doc: "H.264 bitrate in kbit/s."},
	{Name: "CAMERA_ROTATION", Group: GroupCamera, Example: "0", Doc: "`0` or `180` (camera mounted upside down)."},
	{Name: "SSH", Group: GroupSSH, Default: "no", Example: "no", Doc: "`yes` enables SSH. Needs SSH_AUTHORIZED_KEY or SSH_PASSWORD."},
	{Name: "SSH_USER", Group: GroupSSH, Default: "admin", Example: "admin", Doc: "Login name for SSH (created if missing; member of sudo)."},
	{Name: "SSH_AUTHORIZED_KEY", Group: GroupSSH, Multi: true, Example: "ssh-ed25519 AAAA… me@laptop", Doc: "Public key allowed to log in. May be repeated."},
	{Name: "SSH_PASSWORD", Group: GroupSSH, Secret: true, Example: "ssh-secret", Doc: "Password for SSH_USER. Empty = key-only login."},
}

var keyIndex = func() map[string]Key {
	m := make(map[string]Key, len(Keys))
	for _, k := range Keys {
		m[k.Name] = k
	}
	return m
}()

// Lookup returns the definition of a key.
func Lookup(name string) (Key, bool) {
	k, ok := keyIndex[name]
	return k, ok
}

// KeysOf returns the keys of a group in registry order.
func KeysOf(g Group) []Key {
	var out []Key
	for _, k := range Keys {
		if k.Group == g {
			out = append(out, k)
		}
	}
	return out
}

// IsDefault reports whether every value in vals is empty or equal to the
// key's default, i.e. the group asks for nothing.
func IsDefault(vals map[string]string) bool {
	for name, v := range vals {
		if v == "" {
			continue
		}
		k, ok := keyIndex[name]
		if !ok || !strings.EqualFold(v, k.Default) {
			return false
		}
	}
	return true
}

// Suggest returns the closest known key within edit distance 2, or "".
func Suggest(name string) string {
	best, bestD := "", 3
	for _, k := range Keys {
		if d := levenshtein(name, k.Name); d < bestD {
			best, bestD = k.Name, d
		}
	}
	return best
}

func levenshtein(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// MarkdownTable renders the key registry as a Markdown table.
func MarkdownTable() string {
	var sb strings.Builder
	sb.WriteString("| Key | Example | Description |\n|---|---|---|\n")
	for _, k := range Keys {
		fmt.Fprintf(&sb, "| `%s` | `%s` | %s |\n", k.Name, k.Example, k.Doc)
	}
	return sb.String()
}
