package auth

import (
	"net"
	"net/netip"
	"strings"
)

// HostAllowed protects against DNS rebinding: a malicious web page could make
// a browser resolve its own domain to the camera's IP and talk to the web UI.
// Only IP literals, the device's host name (with or without .local) and
// localhost are accepted.
func HostAllowed(hostHeader, hostname string) bool {
	h := hostHeader
	if host, _, err := net.SplitHostPort(hostHeader); err == nil {
		h = host
	}
	h = strings.TrimSuffix(strings.Trim(h, "[]"), ".")
	if h == "" {
		return false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	h = strings.ToLower(h)
	hostname = strings.ToLower(hostname)
	switch h {
	case "localhost", hostname, hostname + ".local":
		return hostname != "" || h == "localhost"
	}
	return false
}
