// Package apply applies mediamtx-os.txt from the boot partition at startup.
//
// It runs before NetworkManager, compares each setting group against the
// state saved at the previous boot and applies only the groups that changed.
// Errors in one group never stop the others, and nothing here may block boot.
package apply

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"mediamtx-os/internal/bootcfg"
	"mediamtx-os/internal/mtxconf"
	"mediamtx-os/internal/netcfg"
	"mediamtx-os/internal/paths"
	"mediamtx-os/internal/system"
	"mediamtx-os/internal/validate"
)

// System is everything the applier needs from the device (ops.Ops in
// production, a fake in tests).
type System interface {
	SetCountry(ctx context.Context, cc string) error
	WriteWifi(ctx context.Context, w *netcfg.Wifi) error
	WriteEth(ctx context.Context, e *netcfg.Eth) error
	SetHostname(ctx context.Context, name string) error
	SetTimezone(ctx context.Context, tz string) error
	SetAdminPassword(ctx context.Context, password string, initial bool) error
	SetStreamAccess(ctx context.Context, public bool, viewerUser, viewerPassword string) error
	UpdateCamera(ctx context.Context, fn func(*mtxconf.Camera) error) error
	ConfigureSSH(ctx context.Context, cfg *system.SSH) error
	Board() system.Board
	CurrentHostname() string
	DefaultHostname() string
	ZoneinfoDir() string
}

// Options configures a run.
type Options struct {
	BootDir   string
	StateFile string
	Sys       System
	DryRun    bool
	Now       func() time.Time
}

// Level of a status line.
type Level string

// Status levels.
const (
	LevelOK    Level = "ok"
	LevelInfo  Level = "info"
	LevelWarn  Level = "warn"
	LevelError Level = "error"
)

// Line is one line of the human-readable result.
type Line struct {
	Level Level  `json:"level"`
	Msg   string `json:"msg"`
}

// Result is the outcome of a run.
type Result struct {
	At     time.Time `json:"at"`
	Lines  []Line    `json:"lines"`
	Errors int       `json:"errors"`
	// Changed lists the groups that were applied.
	Changed []string `json:"changed"`
}

func (r *Result) add(level Level, format string, args ...any) {
	r.Lines = append(r.Lines, Line{Level: level, Msg: fmt.Sprintf(format, args...)})
	if level == LevelError {
		r.Errors++
	}
}

// Run applies the boot configuration.
func Run(ctx context.Context, opt Options) (*Result, error) {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	res := &Result{At: opt.Now().UTC()}
	st, err := LoadState(opt.StateFile)
	if err != nil {
		res.add(LevelWarn, "previous state unreadable (%v); treating this as a first boot", err)
		st = NewState()
	}

	if !st.Seeded {
		seed(ctx, opt.Sys, res)
		st.Seeded = true
		st.SeedProfile = system.ProfileFor(opt.Sys.Board().SoC).Name
	}

	path, raw, err := readBootFile(opt.BootDir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		res.add(LevelInfo, "no %s on the boot partition; nothing to apply", paths.BootConfigName)
		return res, saveUnlessDry(opt, st)
	case err != nil:
		res.add(LevelError, "cannot read %s: %v", paths.BootConfigName, err)
		return res, saveUnlessDry(opt, st)
	}
	if filepath.Base(path) != paths.BootConfigName {
		res.add(LevelWarn, "found %s — the file name has an extra extension (Windows hides it); it works, but consider renaming it", filepath.Base(path))
	}

	f, err := bootcfg.ParseBytes(raw)
	if err != nil {
		res.add(LevelError, "%s: %v", paths.BootConfigName, err)
		return res, saveUnlessDry(opt, st)
	}
	for _, d := range f.Diags {
		lvl := LevelInfo
		switch d.Severity {
		case bootcfg.Warn:
			lvl = LevelWarn
		case bootcfg.Error:
			lvl = LevelError
		}
		res.add(lvl, "%s", d.String())
	}

	resetPath := filepath.Join(opt.BootDir, paths.BootResetName)
	reset := fileExists(resetPath)
	if reset {
		res.add(LevelInfo, "%s found: re-applying every setting", paths.BootResetName)
		st.Groups = map[string]GroupState{}
	}

	sum := sha256.Sum256(raw)
	fileSum := hex.EncodeToString(sum[:])
	if fileSum == st.FileSHA256 && !reset {
		res.add(LevelOK, "no changes since the last boot")
		return res, saveUnlessDry(opt, st)
	}

	a := &applier{ctx: ctx, sys: opt.Sys, f: f, res: res}
	for _, g := range bootcfg.GroupOrder {
		vals := f.GroupValues(g)
		h := hashGroup(vals)
		prev, had := st.Groups[string(g)]
		if had && prev.Hash == h {
			continue
		}
		isDefault := bootcfg.IsDefault(vals)
		if !had && isDefault {
			st.Groups[string(g)] = GroupState{Hash: h}
			continue
		}
		if err := a.apply(g, vals, prev.Active); err != nil {
			res.add(LevelError, "%s: %v — skipped", g, err)
			continue
		}
		res.Changed = append(res.Changed, string(g))
		st.Groups[string(g)] = GroupState{Hash: h, Active: !isDefault}
	}
	if res.Errors == 0 {
		st.FileSHA256 = fileSum
	} else {
		st.FileSHA256 = ""
		res.add(LevelInfo, "settings with errors will be retried at the next boot; fix them in %s", paths.BootConfigName)
	}
	if len(res.Changed) == 0 && res.Errors == 0 {
		res.add(LevelOK, "file changed, but no setting differs from what is applied")
	}
	st.AppliedAt = res.At
	if reset && !opt.DryRun && res.Errors == 0 {
		_ = os.Remove(resetPath)
	}
	return res, saveUnlessDry(opt, st)
}

func saveUnlessDry(opt Options, st *State) error {
	if opt.DryRun {
		return nil
	}
	return st.Save(opt.StateFile)
}

// readBootFile finds mediamtx-os.txt (or the common .txt.txt mistake).
func readBootFile(bootDir string) (string, []byte, error) {
	for _, name := range []string{paths.BootConfigName, paths.BootConfigName + ".txt"} {
		p := filepath.Join(bootDir, name)
		b, err := os.ReadFile(p)
		if err == nil {
			return p, b, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return p, nil, err
		}
	}
	return "", nil, os.ErrNotExist
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// hashGroup hashes a group's values (sorted by key), so the state file never
// stores secrets.
func hashGroup(vals map[string]string) string {
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s=%q\n", k, vals[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// seed applies first-boot defaults: a camera profile for the board and a
// unique host name.
func seed(ctx context.Context, sys System, res *Result) {
	b := sys.Board()
	p := system.ProfileFor(b.SoC)
	err := sys.UpdateCamera(ctx, func(c *mtxconf.Camera) error {
		c.Width, c.Height, c.FPS, c.Bitrate, c.Codec = p.Width, p.Height, p.FPS, p.Bitrate, p.Codec
		return nil
	})
	model := b.Model
	if model == "" {
		model = "unknown board"
	}
	if err != nil {
		res.add(LevelError, "first boot: camera defaults for %s: %v", model, err)
	} else {
		res.add(LevelOK, "first boot: camera defaults for %s: %dx%d at %g fps, %d kbit/s", model, p.Width, p.Height, p.FPS, p.Bitrate/1000)
	}
	if def := sys.DefaultHostname(); sys.CurrentHostname() == def {
		if name := system.UniqueHostname(def, b.Serial); name != "" {
			if err := sys.SetHostname(ctx, name); err != nil {
				res.add(LevelError, "first boot: host name %s: %v", name, err)
			} else {
				res.add(LevelOK, "first boot: host name set to %s", name)
			}
		}
	}
}

type applier struct {
	ctx context.Context
	sys System
	f   *bootcfg.File
	res *Result
}

func (a *applier) apply(g bootcfg.Group, v map[string]string, wasActive bool) error {
	switch g {
	case bootcfg.GroupCountry:
		return a.country(v)
	case bootcfg.GroupWifi:
		return a.wifi(v, wasActive)
	case bootcfg.GroupEth:
		return a.eth(v, wasActive)
	case bootcfg.GroupHostname:
		return a.hostname(v)
	case bootcfg.GroupTimezone:
		return a.timezone(v)
	case bootcfg.GroupAdmin:
		return a.admin(v)
	case bootcfg.GroupStream:
		return a.stream(v, wasActive)
	case bootcfg.GroupCamera:
		return a.camera(v)
	case bootcfg.GroupSSH:
		return a.ssh(v, wasActive)
	}
	return fmt.Errorf("unknown group %s", g)
}

func (a *applier) country(v map[string]string) error {
	raw := v["WIFI_COUNTRY"]
	if raw == "" {
		a.res.add(LevelInfo, "country: WIFI_COUNTRY removed; keeping the current regulatory domain")
		return nil
	}
	cc, err := validate.Country(raw)
	if err != nil {
		return err
	}
	if err := a.sys.SetCountry(a.ctx, cc); err != nil {
		return err
	}
	a.res.add(LevelOK, "country: Wi-Fi country set to %s", cc)
	return nil
}

func parseIPv4(addr, gw, dns, prefix string) (netcfg.IPv4, error) {
	var c netcfg.IPv4
	if addr == "" {
		if gw != "" || dns != "" {
			return c, fmt.Errorf("%s_GATEWAY/%s_DNS need %s_ADDRESS (a static address)", prefix, prefix, prefix)
		}
		return c, nil
	}
	p, err := validate.IPv4Prefix(addr)
	if err != nil {
		return c, err
	}
	c.Address = p
	if gw != "" {
		g, err := validate.IPv4Addr(gw)
		if err != nil {
			return c, err
		}
		if !p.Masked().Contains(g) {
			return c, fmt.Errorf("gateway %s is not inside %s", g, p.Masked())
		}
		c.Gateway = g
	}
	if dns != "" {
		d, err := validate.DNSList(dns)
		if err != nil {
			return c, err
		}
		c.DNS = d
	}
	return c, nil
}

func describeIPv4(c netcfg.IPv4) string {
	if !c.Static() {
		return "DHCP"
	}
	return "static " + c.Address.String()
}

func (a *applier) wifi(v map[string]string, wasActive bool) error {
	ssid := v["WIFI_SSID"]
	if ssid == "" {
		if !wasActive {
			return nil
		}
		if err := a.sys.WriteWifi(a.ctx, nil); err != nil {
			return err
		}
		a.res.add(LevelOK, "wifi: WIFI_SSID is empty; removed the Wi-Fi profile")
		return nil
	}
	if err := validate.SSID(ssid); err != nil {
		return err
	}
	w := netcfg.Wifi{SSID: ssid, PSK: v["WIFI_PASSWORD"], Security: strings.ToLower(v["WIFI_SECURITY"])}
	if w.Security == "" {
		w.Security = netcfg.SecurityAuto
	}
	switch w.Security {
	case netcfg.SecurityAuto, netcfg.SecurityWPA2, netcfg.SecurityWPA3:
		if w.PSK == "" {
			if w.Security != netcfg.SecurityAuto {
				return fmt.Errorf("WIFI_SECURITY=%s needs WIFI_PASSWORD", w.Security)
			}
			w.Security = netcfg.SecurityOpen
			a.res.add(LevelInfo, "wifi: no WIFI_PASSWORD; connecting to %q as an open network", ssid)
		} else if err := validate.PSK(w.PSK); err != nil {
			return err
		}
	case netcfg.SecurityOpen:
		w.PSK = ""
	default:
		return fmt.Errorf("WIFI_SECURITY must be auto, wpa2, wpa3 or open (got %q)", v["WIFI_SECURITY"])
	}
	if h := v["WIFI_HIDDEN"]; h != "" {
		b, err := validate.Bool(h)
		if err != nil {
			return fmt.Errorf("WIFI_HIDDEN: %w", err)
		}
		w.Hidden = b
	}
	ip, err := parseIPv4(v["WIFI_ADDRESS"], v["WIFI_GATEWAY"], v["WIFI_DNS"], "WIFI")
	if err != nil {
		return err
	}
	w.IPv4 = ip
	if a.f.Get("WIFI_COUNTRY") == "" {
		a.res.add(LevelWarn, "wifi: WIFI_COUNTRY is not set; Wi-Fi uses the restricted world settings (some 5 GHz networks will not be found)")
		if err := a.sys.SetCountry(a.ctx, ""); err != nil {
			return err
		}
	}
	if err := a.sys.WriteWifi(a.ctx, &w); err != nil {
		return err
	}
	a.res.add(LevelOK, "wifi: network %q (security %s, hidden %v, %s)", ssid, w.Security, w.Hidden, describeIPv4(ip))
	return nil
}

func (a *applier) eth(v map[string]string, wasActive bool) error {
	ip, err := parseIPv4(v["ETH_ADDRESS"], v["ETH_GATEWAY"], v["ETH_DNS"], "ETH")
	if err != nil {
		return err
	}
	if !ip.Static() {
		if !wasActive {
			return nil
		}
		if err := a.sys.WriteEth(a.ctx, nil); err != nil {
			return err
		}
		a.res.add(LevelOK, "eth: back to DHCP")
		return nil
	}
	if err := a.sys.WriteEth(a.ctx, &netcfg.Eth{IPv4: ip}); err != nil {
		return err
	}
	a.res.add(LevelOK, "eth: %s", describeIPv4(ip))
	return nil
}

func (a *applier) hostname(v map[string]string) error {
	raw := v["HOSTNAME"]
	if raw == "" {
		return nil
	}
	name, err := validate.Hostname(raw)
	if err != nil {
		return err
	}
	if err := a.sys.SetHostname(a.ctx, name); err != nil {
		return err
	}
	a.res.add(LevelOK, "hostname: %s (web UI: http://%s.local/)", name, name)
	return nil
}

func (a *applier) timezone(v map[string]string) error {
	tz := v["TIMEZONE"]
	if tz == "" {
		return nil
	}
	if err := validate.Timezone(tz, a.sys.ZoneinfoDir()); err != nil {
		return err
	}
	if err := a.sys.SetTimezone(a.ctx, tz); err != nil {
		return err
	}
	a.res.add(LevelOK, "timezone: %s", tz)
	return nil
}

func (a *applier) admin(v map[string]string) error {
	pw := v["ADMIN_PASSWORD"]
	if pw == "" {
		a.res.add(LevelInfo, "admin: ADMIN_PASSWORD removed from the file; the current password stays")
		return nil
	}
	if err := validate.Password(pw); err != nil {
		return fmt.Errorf("ADMIN_PASSWORD: %w", err)
	}
	if err := a.sys.SetAdminPassword(a.ctx, pw, false); err != nil {
		return err
	}
	a.res.add(LevelOK, "admin: password updated for the web UI and streams (user \"admin\")")
	return nil
}

func (a *applier) stream(v map[string]string, wasActive bool) error {
	public := false
	if s := v["STREAM_AUTH"]; s != "" {
		b, err := validate.Bool(s)
		if err != nil {
			return fmt.Errorf("STREAM_AUTH: %w", err)
		}
		public = !b
	}
	user, pass := v["STREAM_USER"], v["STREAM_PASSWORD"]
	if user != "" {
		if err := validate.StreamUser(user); err != nil {
			return err
		}
		if err := validate.Password(pass); err != nil {
			return fmt.Errorf("STREAM_PASSWORD: %w", err)
		}
	} else if pass != "" {
		return errors.New("STREAM_PASSWORD needs STREAM_USER")
	}
	if err := a.sys.SetStreamAccess(a.ctx, public, user, pass); err != nil {
		return err
	}
	switch {
	case public:
		a.res.add(LevelWarn, "stream: public — anyone on the network can watch without a password")
	case user != "":
		a.res.add(LevelOK, "stream: password required; extra read-only user %q", user)
	default:
		a.res.add(LevelOK, "stream: password required (user \"admin\")")
	}
	return nil
}

// ParseResolution accepts 1920x1080, 1920X1080, 1920*1080 and "1920 x 1080".
func ParseResolution(s string) (int, int, error) {
	s = strings.ReplaceAll(strings.ToLower(s), " ", "")
	ws, hs, ok := strings.Cut(strings.ReplaceAll(s, "*", "x"), "x")
	if !ok {
		return 0, 0, fmt.Errorf("resolution %q must look like 1920x1080", s)
	}
	w, err1 := strconv.Atoi(ws)
	h, err2 := strconv.Atoi(hs)
	if err1 != nil || err2 != nil {
		return 0, 0, fmt.Errorf("resolution %q must look like 1920x1080", s)
	}
	return w, h, nil
}

func (a *applier) camera(v map[string]string) error {
	var parts []string
	err := a.sys.UpdateCamera(a.ctx, func(c *mtxconf.Camera) error {
		if r := v["CAMERA_RESOLUTION"]; r != "" {
			w, h, err := ParseResolution(r)
			if err != nil {
				return err
			}
			c.Width, c.Height = w, h
			parts = append(parts, fmt.Sprintf("%dx%d", w, h))
		}
		if s := v["CAMERA_FPS"]; s != "" {
			fps, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return fmt.Errorf("CAMERA_FPS %q is not a number", s)
			}
			c.FPS = fps
			parts = append(parts, fmt.Sprintf("%g fps", fps))
		}
		if s := v["CAMERA_BITRATE"]; s != "" {
			kbps, err := strconv.Atoi(strings.TrimSuffix(strings.ToLower(s), "k"))
			if err != nil {
				return fmt.Errorf("CAMERA_BITRATE %q must be a number of kbit/s", s)
			}
			c.Bitrate = kbps * 1000
			parts = append(parts, fmt.Sprintf("%d kbit/s", kbps))
		}
		if s := v["CAMERA_ROTATION"]; s != "" {
			deg, err := strconv.Atoi(s)
			if err != nil {
				return fmt.Errorf("CAMERA_ROTATION must be 0 or 180")
			}
			if err := c.SetRotation(deg); err != nil {
				return err
			}
			parts = append(parts, fmt.Sprintf("rotation %d°", deg))
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(parts) > 0 {
		a.res.add(LevelOK, "camera: %s", strings.Join(parts, ", "))
	}
	return nil
}

func (a *applier) ssh(v map[string]string, wasActive bool) error {
	enabled := false
	if s := v["SSH"]; s != "" {
		b, err := validate.Bool(s)
		if err != nil {
			return fmt.Errorf("SSH: %w", err)
		}
		enabled = b
	}
	if !enabled {
		if !wasActive {
			if v["SSH_AUTHORIZED_KEY"] != "" || v["SSH_PASSWORD"] != "" {
				a.res.add(LevelInfo, "ssh: keys/password are set but SSH=no; SSH stays off")
			}
			return nil
		}
		if err := a.sys.ConfigureSSH(a.ctx, nil); err != nil {
			return err
		}
		a.res.add(LevelOK, "ssh: disabled")
		return nil
	}
	cfg := system.SSH{User: v["SSH_USER"], Password: v["SSH_PASSWORD"]}
	if cfg.User == "" {
		cfg.User = "admin"
	}
	if err := validate.LinuxUser(cfg.User); err != nil {
		return err
	}
	for _, k := range a.f.All("SSH_AUTHORIZED_KEY") {
		if err := validate.SSHAuthorizedKey(k); err != nil {
			return fmt.Errorf("SSH_AUTHORIZED_KEY: %w", err)
		}
		cfg.Keys = append(cfg.Keys, k)
	}
	if cfg.Password != "" {
		if err := validate.Password(cfg.Password); err != nil {
			return fmt.Errorf("SSH_PASSWORD: %w", err)
		}
	}
	if len(cfg.Keys) == 0 && cfg.Password == "" {
		return errors.New("SSH=yes needs SSH_AUTHORIZED_KEY or SSH_PASSWORD")
	}
	if err := a.sys.ConfigureSSH(a.ctx, &cfg); err != nil {
		return err
	}
	how := "key"
	if cfg.Password != "" && len(cfg.Keys) > 0 {
		how = "key or password"
	} else if cfg.Password != "" {
		how = "password"
	}
	a.res.add(LevelOK, "ssh: enabled for user %q (%s login)", cfg.User, how)
	return nil
}
