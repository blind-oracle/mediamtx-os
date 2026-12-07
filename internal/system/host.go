package system

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mediamtx-os/internal/execx"
	"mediamtx-os/internal/fsutil"
)

// Host changes host-level settings. Root is "/" on the device (a temp dir in
// tests). Early mode edits files directly because D-Bus services are not up
// yet at boot; runtime mode uses hostnamectl/timedatectl.
type Host struct {
	Root  string
	Run   execx.Runner
	Early bool
}

func (h *Host) path(p string) string { return filepath.Join(h.Root, p) }

// CurrentHostname returns the configured host name.
func (h *Host) CurrentHostname() string {
	if b, err := os.ReadFile(h.path("etc/hostname")); err == nil {
		return strings.TrimSpace(string(b))
	}
	n, _ := os.Hostname()
	return n
}

var reHostsLocal = regexp.MustCompile(`(?m)^127\.0\.1\.1\s+.*$`)

// SetHostname sets the host name and the matching /etc/hosts entry.
func (h *Host) SetHostname(ctx context.Context, name string) error {
	if err := h.updateHosts(name); err != nil {
		return err
	}
	if h.Early {
		if err := fsutil.WriteFileAtomic(h.path("etc/hostname"), []byte(name+"\n"), 0o644, fsutil.Owner{}); err != nil {
			return err
		}
		if h.Root == "/" {
			// Best effort: the file above is what counts; the live name
			// matters only until the next boot (and fails in some containers).
			_ = sethostname(name)
		}
		return nil
	}
	if _, err := h.Run.Run(ctx, nil, "hostnamectl", "set-hostname", name); err != nil {
		return err
	}
	// Announce the new name over mDNS.
	_, _ = h.Run.Run(ctx, nil, "systemctl", "try-restart", "avahi-daemon.service")
	return nil
}

func (h *Host) updateHosts(name string) error {
	p := h.path("etc/hosts")
	b, err := fsutil.ReadFileIfExists(p)
	if err != nil {
		return err
	}
	line := "127.0.1.1\t" + name
	s := string(b)
	if reHostsLocal.MatchString(s) {
		s = reHostsLocal.ReplaceAllString(s, line)
	} else {
		if s != "" && !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		s += line + "\n"
	}
	if s == string(b) {
		return nil
	}
	// /etc/hosts may be a single-file bind mount in sandboxed services:
	// rewrite in place instead of renaming over it.
	return os.WriteFile(p, []byte(s), 0o644)
}

// SetTimezone sets the system time zone.
func (h *Host) SetTimezone(ctx context.Context, tz string) error {
	if !h.Early {
		_, err := h.Run.Run(ctx, nil, "timedatectl", "set-timezone", tz)
		return err
	}
	link := h.path("etc/localtime")
	tmp := link + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink("/usr/share/zoneinfo/"+tz, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, link); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(h.path("etc/timezone"), []byte(tz+"\n"), 0o644, fsutil.Owner{})
}

// CurrentTimezone returns the configured time zone name.
func (h *Host) CurrentTimezone() string {
	if b, err := os.ReadFile(h.path("etc/timezone")); err == nil {
		return strings.TrimSpace(string(b))
	}
	if t, err := os.Readlink(h.path("etc/localtime")); err == nil {
		if i := strings.Index(t, "zoneinfo/"); i >= 0 {
			return t[i+len("zoneinfo/"):]
		}
	}
	return "Etc/UTC"
}

// SSH describes the SSH access requested by the user.
type SSH struct {
	User     string
	Password string // empty = key-only
	Keys     []string
}

// ConfigureSSH creates/updates the SSH user and enables the SSH server. A nil
// config disables the SSH server.
func (h *Host) ConfigureSSH(ctx context.Context, cfg *SSH) error {
	if cfg == nil {
		if _, err := h.Run.Run(ctx, nil, "systemctl", "disable", "ssh.service"); err != nil {
			return err
		}
		// Best effort: the unit may not be running.
		_, _ = h.Run.Run(ctx, nil, "systemctl", "stop", "--no-block", "ssh.service")
		return nil
	}
	if _, err := h.Run.Run(ctx, nil, "id", "-u", cfg.User); err != nil {
		if _, err := h.Run.Run(ctx, nil, "useradd", "--create-home", "--shell", "/bin/bash",
			"--groups", "sudo,video,adm,netdev,systemd-journal", "--comment", "MediaMTX OS SSH user", cfg.User); err != nil {
			return fmt.Errorf("create user %s: %w", cfg.User, err)
		}
	}
	if cfg.Password != "" {
		if _, err := h.Run.Run(ctx, []byte(cfg.User+":"+cfg.Password+"\n"), "chpasswd"); err != nil {
			return fmt.Errorf("set password: %w", err)
		}
	} else {
		// No usable password, but not "locked" ('!'), which would also
		// block public-key logins on some PAM setups.
		if _, err := h.Run.Run(ctx, nil, "usermod", "--password", "*", cfg.User); err != nil {
			return err
		}
	}
	if len(cfg.Keys) > 0 {
		if err := h.writeAuthorizedKeys(ctx, cfg.User, cfg.Keys); err != nil {
			return err
		}
	}
	if _, err := h.Run.Run(ctx, nil, "systemctl", "enable", "ssh.service"); err != nil {
		return err
	}
	// Start it in this boot too (the boot transaction was planned before we
	// enabled it). Best effort: enabling is what persists.
	_, _ = h.Run.Run(ctx, nil, "systemctl", "start", "--no-block", "ssh.service")
	return nil
}

func (h *Host) writeAuthorizedKeys(ctx context.Context, user string, keys []string) error {
	home := "/home/" + user
	if out, err := h.Run.Run(ctx, nil, "getent", "passwd", user); err == nil {
		if f := strings.Split(strings.TrimSpace(string(out)), ":"); len(f) >= 6 && f[5] != "" {
			home = f[5]
		}
	}
	dir := h.path(filepath.Join(home, ".ssh"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	content := strings.Join(keys, "\n") + "\n"
	path := filepath.Join(dir, "authorized_keys")
	if err := fsutil.WriteFileAtomic(path, []byte(content), 0o600, fsutil.Owner{User: user, Group: user}); err != nil {
		return err
	}
	return fsutil.Chown(dir, fsutil.Owner{User: user, Group: user})
}
