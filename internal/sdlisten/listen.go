// Package sdlisten implements the receiving side of systemd socket
// activation (sd_listen_fds) without external dependencies.
package sdlisten

import (
	"net"
	"os"
	"strconv"
	"syscall"
)

const firstFD = 3

// Listeners returns the sockets passed by systemd, or nil if the process was
// not socket-activated. The environment variables are cleared so children do
// not inherit them.
func Listeners() ([]net.Listener, error) {
	defer func() {
		os.Unsetenv("LISTEN_PID")
		os.Unsetenv("LISTEN_FDS")
		os.Unsetenv("LISTEN_FDNAMES")
	}()
	pid, err := strconv.Atoi(os.Getenv("LISTEN_PID"))
	if err != nil || pid != os.Getpid() {
		return nil, nil
	}
	n, err := strconv.Atoi(os.Getenv("LISTEN_FDS"))
	if err != nil || n <= 0 {
		return nil, nil
	}
	var out []net.Listener
	for fd := firstFD; fd < firstFD+n; fd++ {
		syscall.CloseOnExec(fd)
		f := os.NewFile(uintptr(fd), "LISTEN_FD_"+strconv.Itoa(fd))
		l, err := net.FileListener(f)
		f.Close()
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

// Listen returns the first socket-activated listener, or listens on
// network/address itself (development, or running without systemd). The
// boolean reports whether the listener came from systemd.
func Listen(network, address string) (net.Listener, bool, error) {
	ls, err := Listeners()
	if err != nil {
		return nil, false, err
	}
	if len(ls) > 0 {
		for _, extra := range ls[1:] {
			extra.Close()
		}
		return ls[0], true, nil
	}
	if network == "unix" {
		_ = os.Remove(address)
	}
	l, err := net.Listen(network, address)
	return l, false, err
}
