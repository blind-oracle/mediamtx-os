package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"mediamtx-os/internal/auth"
	"mediamtx-os/internal/mtxconf"
	"mediamtx-os/internal/netcfg"
	"mediamtx-os/internal/ops"
	"mediamtx-os/internal/system"
	"mediamtx-os/internal/validate"
)

// Server serves the agent API.
type Server struct {
	Ops     *ops.Ops
	Cameras *system.CameraLister
	// AllowedUIDs may connect (root is always allowed). Empty disables the
	// check (development only).
	AllowedUIDs map[uint32]bool

	mu      sync.Mutex // serialises all mutations
	jobsMu  sync.Mutex
	jobs    map[string]*Job
	jobBusy bool
}

// Serve accepts connections on l until it fails.
func (s *Server) Serve(l net.Listener) error {
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ConnContext:       s.connContext,
	}
	return srv.Serve(l)
}

type ctxKey struct{}

func (s *Server) connContext(ctx context.Context, c net.Conn) context.Context {
	uid, ok := peerUID(c)
	if !ok {
		return context.WithValue(ctx, ctxKey{}, int64(-1))
	}
	return context.WithValue(ctx, ctxKey{}, int64(uid))
}

func (s *Server) authorized(r *http.Request) bool {
	if len(s.AllowedUIDs) == 0 {
		return true
	}
	uid, _ := r.Context().Value(ctxKey{}).(int64)
	return uid == 0 || (uid > 0 && s.AllowedUIDs[uint32(uid)])
}

// Handler returns the HTTP handler (exported for tests).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/state", s.getState)
	mux.HandleFunc("GET /v1/camera", s.getCamera)
	mux.HandleFunc("PUT /v1/camera", s.putCamera)
	mux.HandleFunc("PUT /v1/stream-auth", s.putStreamAuth)
	mux.HandleFunc("POST /v1/admin-password", s.postAdminPassword)
	mux.HandleFunc("PUT /v1/network/wifi", s.putWifi)
	mux.HandleFunc("PUT /v1/network/eth", s.putEth)
	mux.HandleFunc("GET /v1/network/scan", s.getScan)
	mux.HandleFunc("GET /v1/jobs/{id}", s.getJob)
	mux.HandleFunc("PUT /v1/hostname", s.putHostname)
	mux.HandleFunc("PUT /v1/timezone", s.putTimezone)
	mux.HandleFunc("POST /v1/reboot", s.postReboot)
	mux.HandleFunc("POST /v1/shutdown", s.postShutdown)
	mux.HandleFunc("POST /v1/restart-mediamtx", s.postRestartMediaMTX)
	mux.HandleFunc("GET /v1/logs", s.getLogs)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r) {
			writeErr(w, http.StatusForbidden, errors.New("not allowed"))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		mux.ServeHTTP(w, r)
	})
}

// ---- helpers -------------------------------------------------------------

// ValidationError marks a client error (400).
type ValidationError struct{ Err error }

func (e ValidationError) Error() string { return e.Err.Error() }
func (e ValidationError) Unwrap() error { return e.Err }

func bad(err error) error { return ValidationError{err} }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, ErrorResponse{Error: err.Error()})
}

func writeResult(w http.ResponseWriter, v any, err error) {
	var ve ValidationError
	switch {
	case errors.As(err, &ve):
		writeErr(w, http.StatusBadRequest, err)
	case errors.Is(err, auth.ErrAdminExists):
		writeErr(w, http.StatusConflict, err)
	case err != nil:
		log.Printf("agent: %v", err)
		writeErr(w, http.StatusInternalServerError, err)
	case v == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusOK, v)
	}
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return bad(fmt.Errorf("invalid request: %v", err))
	}
	if _, err := dec.Token(); err != io.EOF {
		return bad(errors.New("invalid request: trailing data"))
	}
	return nil
}

func ipv4View(c netcfg.IPv4) IPv4Config {
	if !c.Static() {
		return IPv4Config{Method: "dhcp"}
	}
	v := IPv4Config{Method: "static", Address: c.Address.String()}
	if c.Gateway.IsValid() {
		v.Gateway = c.Gateway.String()
	}
	for _, d := range c.DNS {
		v.DNS = append(v.DNS, d.String())
	}
	return v
}

// ParseIPv4 validates an IPv4Config from the UI.
func ParseIPv4(c IPv4Config) (netcfg.IPv4, error) {
	var out netcfg.IPv4
	switch c.Method {
	case "", "dhcp":
		return out, nil
	case "static":
	default:
		return out, fmt.Errorf("method must be dhcp or static")
	}
	p, err := validate.IPv4Prefix(c.Address)
	if err != nil {
		return out, err
	}
	out.Address = p
	if c.Gateway != "" {
		g, err := validate.IPv4Addr(c.Gateway)
		if err != nil {
			return out, err
		}
		if !p.Masked().Contains(g) {
			return out, fmt.Errorf("gateway %s is not inside %s", g, p.Masked())
		}
		out.Gateway = g
	}
	for _, d := range c.DNS {
		if d == "" {
			continue
		}
		list, err := validate.DNSList(d)
		if err != nil {
			return out, err
		}
		out.DNS = append(out.DNS, list...)
	}
	if len(out.DNS) > 4 {
		return out, errors.New("at most 4 DNS servers are supported")
	}
	return out, nil
}

// ---- handlers --------------------------------------------------------------

func (s *Server) getState(w http.ResponseWriter, r *http.Request) {
	o := s.Ops
	st := State{
		Board:       o.Board(),
		Release:     o.Release,
		Hostname:    o.CurrentHostname(),
		Timezone:    o.Host.CurrentTimezone(),
		WifiCountry: o.WifiCountry(),
		HWEncoder:   mtxconf.HasHardwareH264(o.Board().SoC),
	}
	if s.Cameras != nil {
		cams, err := s.Cameras.List(r.Context())
		st.Cameras = cams
		if err != nil {
			st.CameraError = err.Error()
		}
	}
	st.Devices, _ = o.Net.Devices(r.Context())
	if wf := o.Net.ReadWifi(); wf != nil {
		st.Wifi = &WifiConfig{SSID: wf.SSID, Hidden: wf.Hidden, Security: wf.Security, HasPassword: wf.PSK != "", IPv4: ipv4View(wf.IPv4)}
	}
	if e := o.Net.ReadEth(); e != nil {
		st.Eth = &EthConfig{IPv4: ipv4View(e.IPv4)}
	}
	if a, err := o.LoadStreamAuth(); err == nil {
		st.StreamAuth = StreamAuthView{Public: a.Public, AdminSet: o.Admin.Exists(), ViewerUser: a.ViewerUser}
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) cameraResponse() (*CameraResponse, error) {
	c, err := s.Ops.Camera()
	if err != nil {
		return nil, err
	}
	p := system.ProfileFor(s.Ops.Board().SoC)
	def := mtxconf.DefaultCamera()
	def.Width, def.Height, def.FPS, def.Bitrate, def.Codec = p.Width, p.Height, p.FPS, p.Bitrate, p.Codec
	return &CameraResponse{Camera: c, Defaults: def, HWEncoder: mtxconf.HasHardwareH264(s.Ops.Board().SoC)}, nil
}

func (s *Server) getCamera(w http.ResponseWriter, r *http.Request) {
	resp, err := s.cameraResponse()
	writeResult(w, resp, err)
}

func (s *Server) putCamera(w http.ResponseWriter, r *http.Request) {
	var req mtxconf.Camera
	if err := decode(r, &req); err != nil {
		writeResult(w, nil, err)
		return
	}
	if err := req.Validate(s.Ops.Board().SoC); err != nil {
		writeResult(w, nil, bad(err))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.Ops.UpdateCamera(r.Context(), func(c *mtxconf.Camera) error { *c = req; return nil }); err != nil {
		writeResult(w, nil, err)
		return
	}
	resp, err := s.cameraResponse()
	writeResult(w, resp, err)
}

func (s *Server) putStreamAuth(w http.ResponseWriter, r *http.Request) {
	var req StreamAuthRequest
	if err := decode(r, &req); err != nil {
		writeResult(w, nil, err)
		return
	}
	if req.ViewerUser != "" {
		if err := validate.StreamUser(req.ViewerUser); err != nil {
			writeResult(w, nil, bad(err))
			return
		}
		if req.ViewerPassword != "" {
			if err := validate.Password(req.ViewerPassword); err != nil {
				writeResult(w, nil, bad(err))
				return
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.Ops.SetStreamAccess(r.Context(), req.Public, req.ViewerUser, req.ViewerPassword)
	if errors.Is(err, ops.ErrViewerPassword) {
		err = bad(err)
	}
	writeResult(w, nil, err)
}

func (s *Server) postAdminPassword(w http.ResponseWriter, r *http.Request) {
	var req PasswordRequest
	if err := decode(r, &req); err != nil {
		writeResult(w, nil, err)
		return
	}
	if err := validate.Password(req.Password); err != nil {
		writeResult(w, nil, bad(err))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	writeResult(w, nil, s.Ops.SetAdminPassword(r.Context(), req.Password, req.Initial))
}

func (s *Server) putHostname(w http.ResponseWriter, r *http.Request) {
	var req HostnameRequest
	if err := decode(r, &req); err != nil {
		writeResult(w, nil, err)
		return
	}
	name, err := validate.Hostname(req.Hostname)
	if err != nil {
		writeResult(w, nil, bad(err))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	writeResult(w, nil, s.Ops.SetHostname(r.Context(), name))
}

func (s *Server) putTimezone(w http.ResponseWriter, r *http.Request) {
	var req TimezoneRequest
	if err := decode(r, &req); err != nil {
		writeResult(w, nil, err)
		return
	}
	if err := validate.Timezone(req.Timezone, s.Ops.ZoneinfoDir()); err != nil {
		writeResult(w, nil, bad(err))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	writeResult(w, nil, s.Ops.SetTimezone(r.Context(), req.Timezone))
}

func (s *Server) postReboot(w http.ResponseWriter, r *http.Request) {
	s.Ops.Reboot()
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) postShutdown(w http.ResponseWriter, r *http.Request) {
	s.Ops.Shutdown()
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) postRestartMediaMTX(w http.ResponseWriter, r *http.Request) {
	writeResult(w, nil, s.Ops.RestartMediaMTX(r.Context()))
}

func (s *Server) getLogs(w http.ResponseWriter, r *http.Request) {
	unit := r.URL.Query().Get("unit")
	if _, ok := ops.LogUnits[unit]; !ok {
		writeResult(w, nil, bad(fmt.Errorf("unknown log %q", unit)))
		return
	}
	lines, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	text, err := s.Ops.Logs(r.Context(), unit, lines)
	writeResult(w, &LogsResponse{Unit: unit, Text: text}, err)
}

func (s *Server) getScan(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	aps, err := s.Ops.Net.Scan(ctx)
	if aps == nil {
		aps = []netcfg.AccessPoint{}
	}
	writeResult(w, aps, err)
}

// ---- network jobs ------------------------------------------------------------

func (s *Server) startJob(run func(ctx context.Context) error) (*Job, error) {
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	if s.jobBusy {
		return nil, bad(errors.New("another network change is still in progress"))
	}
	if s.jobs == nil {
		s.jobs = map[string]*Job{}
	}
	if len(s.jobs) > 50 {
		s.jobs = map[string]*Job{}
	}
	job := &Job{ID: auth.RandomToken(9), Status: "running"}
	s.jobs[job.ID] = job
	s.jobBusy = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		s.mu.Lock()
		err := run(ctx)
		s.mu.Unlock()
		s.jobsMu.Lock()
		defer s.jobsMu.Unlock()
		s.jobBusy = false
		var rb *netcfg.RolledBackError
		switch {
		case errors.As(err, &rb):
			job.Status, job.Message = "rolled-back", err.Error()
		case err != nil:
			job.Status, job.Message = "failed", err.Error()
		default:
			job.Status = "ok"
		}
	}()
	cp := *job
	return &cp, nil
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	s.jobsMu.Lock()
	job, ok := s.jobs[r.PathValue("id")]
	var cp Job
	if ok {
		cp = *job
	}
	s.jobsMu.Unlock()
	if !ok {
		writeErr(w, http.StatusNotFound, errors.New("no such job"))
		return
	}
	writeJSON(w, http.StatusOK, cp)
}

// BuildWifi validates a Wi-Fi request; current is the existing profile (for
// keeping the password when only other settings change).
func BuildWifi(req WifiRequest, current *netcfg.Wifi) (*netcfg.Wifi, error) {
	if req.SSID == "" {
		return nil, nil
	}
	if err := validate.SSID(req.SSID); err != nil {
		return nil, err
	}
	w := &netcfg.Wifi{SSID: req.SSID, Hidden: req.Hidden, Security: req.Security, PSK: req.Password}
	if w.Security == "" {
		w.Security = netcfg.SecurityAuto
	}
	switch w.Security {
	case netcfg.SecurityOpen:
		w.PSK = ""
	case netcfg.SecurityAuto, netcfg.SecurityWPA2, netcfg.SecurityWPA3:
		if w.PSK == "" && current != nil && current.SSID == req.SSID {
			w.PSK = current.PSK
		}
		if w.PSK == "" {
			return nil, errors.New("enter the Wi-Fi password (or choose security: open)")
		}
		if err := validate.PSK(w.PSK); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("security must be auto, wpa2, wpa3 or open")
	}
	ip, err := ParseIPv4(req.IPv4)
	if err != nil {
		return nil, err
	}
	w.IPv4 = ip
	return w, nil
}

func (s *Server) putWifi(w http.ResponseWriter, r *http.Request) {
	var req WifiRequest
	if err := decode(r, &req); err != nil {
		writeResult(w, nil, err)
		return
	}
	wifi, err := BuildWifi(req, s.Ops.Net.ReadWifi())
	if err != nil {
		writeResult(w, nil, bad(err))
		return
	}
	var cc string
	if req.Country != "" {
		if cc, err = validate.Country(req.Country); err != nil {
			writeResult(w, nil, bad(err))
			return
		}
	}
	job, err := s.startJob(func(ctx context.Context) error {
		if cc != "" && cc != s.Ops.WifiCountry() {
			if err := s.Ops.SetCountry(ctx, cc); err != nil {
				return err
			}
			_ = s.Ops.Radio.SetRuntimeCountry(ctx, cc)
		}
		return s.Ops.WriteWifi(ctx, wifi)
	})
	if err != nil {
		writeResult(w, nil, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) putEth(w http.ResponseWriter, r *http.Request) {
	var req EthRequest
	if err := decode(r, &req); err != nil {
		writeResult(w, nil, err)
		return
	}
	ip, err := ParseIPv4(req.IPv4)
	if err != nil {
		writeResult(w, nil, bad(err))
		return
	}
	var eth *netcfg.Eth
	if ip.Static() {
		eth = &netcfg.Eth{IPv4: ip}
	}
	job, err := s.startJob(func(ctx context.Context) error { return s.Ops.WriteEth(ctx, eth) })
	if err != nil {
		writeResult(w, nil, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}
