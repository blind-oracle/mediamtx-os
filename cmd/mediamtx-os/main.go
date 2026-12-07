// Command mediamtx-os is the single binary of MediaMTX OS. Subcommands:
//
//	apply-boot     apply /boot/firmware/mediamtx-os.txt (boot, root)
//	agent          root helper for the web UI (socket-activated)
//	web            admin web UI (socket-activated, user mtxweb)
//	wifi-country   re-apply the Wi-Fi regulatory domain once wlan0 exists
//	mtx-precheck   make sure mediamtx.yml is valid before MediaMTX starts
//	status         refresh the status file on the boot partition
//	passwd         set the admin password from the console
//	gen-docs       print the mediamtx-os.txt reference table (Markdown)
//	version        print version information
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"mediamtx-os/internal/agent"
	"mediamtx-os/internal/apply"
	"mediamtx-os/internal/auth"
	"mediamtx-os/internal/bootcfg"
	"mediamtx-os/internal/execx"
	"mediamtx-os/internal/mtxapi"
	"mediamtx-os/internal/ops"
	"mediamtx-os/internal/paths"
	"mediamtx-os/internal/sdlisten"
	"mediamtx-os/internal/system"
	"mediamtx-os/internal/validate"
	"mediamtx-os/internal/web"
)

// Set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "apply-boot":
		err = cmdApplyBoot(args)
	case "agent":
		err = cmdAgent(args)
	case "web":
		err = cmdWeb(args)
	case "wifi-country":
		err = cmdWifiCountry(args)
	case "mtx-precheck":
		err = cmdPrecheck(args)
	case "status":
		err = cmdStatus(args)
	case "passwd":
		err = cmdPasswd(args)
	case "gen-docs":
		fmt.Print(bootcfg.MarkdownTable())
	case "version", "--version", "-v":
		fmt.Printf("mediamtx-os %s\n", version)
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		var ec exitCode
		if errors.As(err, &ec) {
			os.Exit(int(ec))
		}
		log.Printf("mediamtx-os %s: %v", cmd, err)
		os.Exit(1)
	}
}

type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit %d", int(e)) }

func usage() {
	fmt.Fprintf(os.Stderr, `usage: mediamtx-os <command> [flags]

commands:
  apply-boot     apply mediamtx-os.txt from the boot partition
  agent          run the privileged helper (systemd socket-activated)
  web            run the admin web UI
  wifi-country   re-apply the Wi-Fi country once wlan0 exists
  mtx-precheck   validate (and if needed restore) mediamtx.yml
  status         refresh mediamtx-os-status.txt on the boot partition
  passwd         set the admin password
  gen-docs       print the configuration reference (Markdown)
  version        print the version
`)
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
}

// ---- apply-boot --------------------------------------------------------------

func cmdApplyBoot(args []string) error {
	fs := flag.NewFlagSet("apply-boot", flag.ExitOnError)
	dry := fs.Bool("dry-run", false, "only show what would be done")
	bootDir := fs.String("boot-dir", paths.BootDir, "boot partition directory")
	_ = fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	defer cancel()

	var sys apply.System
	var rec *apply.Recorder
	if *dry {
		host := &system.Host{Root: paths.Root}
		rec = &apply.Recorder{
			BoardInfo: system.DetectBoard(paths.DeviceTree),
			Hostname:  host.CurrentHostname(),
			DefHost:   system.ReadRelease(paths.ReleaseFile).DefaultHostname,
			Zoneinfo:  paths.ZoneinfoDir,
		}
		sys = rec
	} else {
		sys = ops.New(true)
	}
	res, err := apply.Run(ctx, apply.Options{
		BootDir: *bootDir, StateFile: paths.StateFile(), Sys: sys, DryRun: *dry,
	})
	if err != nil {
		log.Printf("saving state: %v", err)
	}
	for _, l := range res.Lines {
		log.Printf("[%s] %s", l.Level, l.Msg)
	}
	if *dry {
		for _, a := range rec.Actions {
			fmt.Printf("would apply: %s\n", a)
		}
		if res.Errors > 0 {
			return exitCode(2)
		}
		return nil
	}
	if werr := apply.WriteStatus(paths.ApplyStatusFile(), filepath.Join(*bootDir, paths.BootStatusName), version, res, nil); werr != nil {
		log.Printf("writing status file: %v", werr)
	}
	if res.Errors > 0 {
		return exitCode(2) // SuccessExitStatus=2 in the unit: never blocks boot
	}
	return nil
}

// ---- status ----------------------------------------------------------------

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	update := fs.Bool("update-boot-file", false, "rewrite mediamtx-os-status.txt with network information")
	wait := fs.Duration("wait-address", 0, "wait up to this long for an IPv4 address")
	_ = fs.Parse(args)

	res, err := apply.ReadStatus(paths.ApplyStatusFile())
	if err != nil {
		res = &apply.Result{At: time.Now()}
	}
	deadline := time.Now().Add(*wait)
	addrs := system.Addresses()
	for !hasIPv4(addrs) && time.Now().Before(deadline) {
		time.Sleep(2 * time.Second)
		addrs = system.Addresses()
	}
	host, _ := os.Hostname()
	net := &apply.NetworkSummary{Hostname: host, Addresses: addrs}
	if *update {
		return apply.WriteStatus("", filepath.Join(paths.BootDir, paths.BootStatusName), version, res, net)
	}
	fmt.Print(strings.ReplaceAll(apply.RenderStatus(version, res, net), "\r\n", "\n"))
	return nil
}

func hasIPv4(addrs []system.Address) bool {
	for _, a := range addrs {
		if !a.IPv6 {
			return true
		}
	}
	return false
}

// ---- agent -------------------------------------------------------------------

func cmdAgent(args []string) error {
	fs := flag.NewFlagSet("agent", flag.ExitOnError)
	socket := fs.String("socket", paths.AgentSocket, "Unix socket path (when not socket-activated)")
	webUser := fs.String("web-user", "mtxweb", "user allowed to connect besides root")
	_ = fs.Parse(args)

	o := ops.New(false)
	allowed := map[uint32]bool{}
	webGID := -1
	if u, err := user.Lookup(*webUser); err == nil {
		if uid, err := strconv.ParseUint(u.Uid, 10, 32); err == nil {
			allowed[uint32(uid)] = true
		}
		webGID, _ = strconv.Atoi(u.Gid)
	} else {
		log.Printf("agent: user %s not found; only root may connect", *webUser)
		// A non-empty map keeps the peer check enabled (only root passes).
		allowed[^uint32(0)] = false
	}
	l, activated, err := sdlisten.Listen("unix", *socket)
	if err != nil {
		return err
	}
	if !activated {
		// Same permissions systemd gives the socket (SocketMode=0660, group mtxweb).
		if webGID >= 0 {
			_ = os.Chown(*socket, 0, webGID)
		}
		if err := os.Chmod(*socket, 0o660); err != nil {
			return err
		}
	}
	srv := &agent.Server{Ops: o, Cameras: &system.CameraLister{Run: execx.Exec{}}, AllowedUIDs: allowed}
	log.Printf("agent: listening on %s", l.Addr())
	return srv.Serve(l)
}

// ---- web ---------------------------------------------------------------------

func cmdWeb(args []string) error {
	fs := flag.NewFlagSet("web", flag.ExitOnError)
	listen := fs.String("listen", ":80", "listen address (when not socket-activated)")
	agentSock := fs.String("agent", paths.AgentSocket, "agent socket path, or \"fake\" for development")
	mtxAPI := fs.String("mtx-api", paths.MediaMTXAPI, "MediaMTX API URL")
	webrtcURL := fs.String("webrtc", "http://127.0.0.1:8889", "MediaMTX WebRTC server URL")
	hlsURL := fs.String("hls", "http://127.0.0.1:8888", "MediaMTX HLS server URL")
	etcDir := fs.String("etc-dir", paths.EtcDir, "directory with admin.json")
	stateDir := fs.String("state-dir", envOr("STATE_DIRECTORY", "/var/lib/mediamtx-os-web"), "directory for the session key")
	noHostCheck := fs.Bool("no-host-check", false, "disable the Host header check (development)")
	_ = fs.Parse(args)

	store := &auth.Store{Path: filepath.Join(*etcDir, paths.AdminFileName)}
	var api agent.API
	if *agentSock == "fake" {
		_ = os.MkdirAll(*etcDir, 0o755)
		api = agent.NewFake(store)
		log.Printf("web: using the in-memory fake agent (development mode)")
	} else {
		api = agent.NewClient(*agentSock)
	}
	key, err := auth.LoadOrCreateKey(filepath.Join(*stateDir, "session.key"))
	if err != nil {
		return fmt.Errorf("session key: %w", err)
	}
	wu, err := url.Parse(*webrtcURL)
	if err != nil {
		return err
	}
	hu, err := url.Parse(*hlsURL)
	if err != nil {
		return err
	}
	s := &web.Server{
		Agent:       api,
		Admin:       store,
		Sessions:    auth.NewSessions(key, 30*24*time.Hour),
		Limiter:     auth.NewRateLimiter(),
		MTX:         mtxapi.New(*mtxAPI),
		WebRTC:      wu,
		HLS:         hu,
		NoHostCheck: *noHostCheck,
	}
	l, _, err := sdlisten.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	log.Printf("web: listening on %s", l.Addr())
	return serveHTTP(l, s.Handler())
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		// STATE_DIRECTORY may list several directories separated by ':'.
		return strings.Split(v, ":")[0]
	}
	return def
}

// ---- wifi-country --------------------------------------------------------------

func cmdWifiCountry(args []string) error {
	fs := flag.NewFlagSet("wifi-country", flag.ExitOnError)
	_ = fs.Bool("from-state", true, "use the country saved by apply-boot")
	_ = fs.Parse(args)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return ops.New(false).ApplyRuntimeCountry(ctx)
}

// ---- mtx-precheck --------------------------------------------------------------

func cmdPrecheck(args []string) error {
	fs := flag.NewFlagSet("mtx-precheck", flag.ExitOnError)
	_ = fs.Parse(args)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	w := ops.New(true).MTX
	msg, err := w.Precheck(ctx)
	if msg != "" {
		log.Print(msg)
	}
	return err
}

// ---- passwd ------------------------------------------------------------------

func cmdPasswd(args []string) error {
	fs := flag.NewFlagSet("passwd", flag.ExitOnError)
	_ = fs.Parse(args)
	pw, err := readPassword()
	if err != nil {
		return err
	}
	if err := validate.Password(pw); err != nil {
		return err
	}
	ctx, cancel := signalContext()
	defer cancel()
	if err := ops.New(false).SetAdminPassword(ctx, pw, false); err != nil {
		return err
	}
	fmt.Println("Admin password updated (web UI and streams, user \"admin\").")
	return nil
}

func readPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprint(os.Stderr, "New admin password: ")
	a, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Repeat: ")
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(a) != string(b) {
		return "", errors.New("the passwords do not match")
	}
	return string(a), nil
}
