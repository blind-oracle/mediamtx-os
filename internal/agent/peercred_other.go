//go:build !linux

package agent

import "net"

// peerUID is not implemented outside Linux (development only).
func peerUID(net.Conn) (uint32, bool) { return 0, false }
