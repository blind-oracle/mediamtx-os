// Package web is the MediaMTX OS admin UI. It runs unprivileged (user
// mtxweb), serves a small embedded single-page app and a JSON API, proxies
// MediaMTX's WebRTC/HLS players for the live view, and delegates every change
// to the root agent.
package web

import (
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"mediamtx-os/internal/agent"
	"mediamtx-os/internal/auth"
	"mediamtx-os/internal/mtxapi"
	"mediamtx-os/internal/system"
)

//go:embed static
var staticFS embed.FS

// Server is the web UI.
type Server struct {
	Agent    agent.API
	Admin    *auth.Store
	Sessions *auth.Sessions
	Limiter  *auth.RateLimiter
	MTX      *mtxapi.Client
	// WebRTC/HLS are MediaMTX's HTTP servers (loopback).
	WebRTC *url.URL
	HLS    *url.URL
	// Hostname returns the current host name (for the Host header check).
	Hostname func() string
	// SysInfo returns system health (replaceable in tests).
	SysInfo func() system.Info
	// NoHostCheck disables the DNS-rebinding protection (development).
	NoHostCheck bool
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	if s.SysInfo == nil {
		s.SysInfo = system.Collect
	}
	if s.Hostname == nil {
		s.Hostname = CurrentHostname
	}
	mux := http.NewServeMux()

	static, _ := fs.Sub(staticFS, "static")
	fileServer := http.FileServerFS(static)
	mux.Handle("GET /static/", withCSP(http.StripPrefix("/static/", noStore(fileServer))))
	mux.Handle("GET /{$}", withCSP(http.HandlerFunc(s.index)))

	mux.HandleFunc("GET /api/session", s.getSession)
	mux.HandleFunc("POST /api/setup", s.postSetup)
	mux.HandleFunc("POST /api/login", s.postLogin)
	mux.HandleFunc("POST /api/logout", s.postLogout)

	mux.Handle("GET /api/status", s.authed(s.getStatus))
	mux.Handle("GET /api/camera", s.authed(s.getCamera))
	mux.Handle("PUT /api/camera", s.authed(s.putCamera))
	mux.Handle("GET /api/network", s.authed(s.getNetwork))
	mux.Handle("GET /api/network/scan", s.authed(s.getScan))
	mux.Handle("PUT /api/network/wifi", s.authed(s.putWifi))
	mux.Handle("PUT /api/network/eth", s.authed(s.putEth))
	mux.Handle("GET /api/network/jobs/{id}", s.authed(s.getJob))
	mux.Handle("GET /api/system", s.authed(s.getSystem))
	mux.Handle("PUT /api/system/hostname", s.authed(s.putHostname))
	mux.Handle("PUT /api/system/timezone", s.authed(s.putTimezone))
	mux.Handle("POST /api/system/password", s.authed(s.postPassword))
	mux.Handle("PUT /api/system/stream-auth", s.authed(s.putStreamAuth))
	mux.Handle("POST /api/system/reboot", s.authed(s.postReboot))
	mux.Handle("POST /api/system/shutdown", s.authed(s.postShutdown))
	mux.Handle("POST /api/system/restart-mediamtx", s.authed(s.postRestartMediaMTX))
	mux.Handle("GET /api/system/logs", s.authed(s.getLogs))

	mux.Handle("/webrtc/", s.authed(s.proxy("/webrtc", s.WebRTC).ServeHTTP))
	mux.Handle("/hls/", s.authed(s.proxy("/hls", s.HLS).ServeHTTP))

	return s.middleware(mux)
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.NoHostCheck && !auth.HostAllowed(r.Host, s.Hostname()) {
			http.Error(w, "Unknown host name. Open this camera by its IP address or http://<name>.local/.", http.StatusMisdirectedRequest)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		}
		next.ServeHTTP(w, r)
	})
}

func withCSP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; media-src 'self' blob:; frame-src 'self'; frame-ancestors 'self'; base-uri 'none'; form-action 'self'")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		next.ServeHTTP(w, r)
	})
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Assets are tiny; never serve a stale UI after a firmware update.
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	b, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "missing UI", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}

// CurrentHostname reads /etc/hostname (always current, even if the service
// runs in its own UTS namespace), falling back to the kernel host name.
func CurrentHostname() string {
	if b, err := os.ReadFile("/etc/hostname"); err == nil {
		if h := strings.TrimSpace(string(b)); h != "" {
			return h
		}
	}
	h, _ := os.Hostname()
	return h
}

// ---- sessions --------------------------------------------------------------

// currentSession returns the valid session of r, if any.
func (s *Server) currentSession(r *http.Request) (auth.Session, bool) {
	c, err := r.Cookie(auth.CookieName)
	if err != nil {
		return auth.Session{}, false
	}
	admin, err := s.Admin.Load()
	if err != nil {
		return auth.Session{}, false
	}
	sess, err := s.Sessions.Verify(c.Value, admin.Epoch)
	return sess, err == nil
}

// authed requires a valid session, and a CSRF token for state changes.
func (s *Server) authed(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, ok := s.currentSession(r)
		if !ok {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeErr(w, http.StatusUnauthorized, errors.New("please log in"))
			} else {
				http.Redirect(w, r, "/", http.StatusFound)
			}
			return
		}
		isProxy := strings.HasPrefix(r.URL.Path, "/webrtc/") || strings.HasPrefix(r.URL.Path, "/hls/")
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !isProxy {
			if err := auth.CheckCSRF(r, sess); err != nil {
				writeErr(w, http.StatusForbidden, err)
				return
			}
		}
		h(w, r)
	})
}

type sessionResponse struct {
	Authenticated bool   `json:"authenticated"`
	SetupRequired bool   `json:"setupRequired"`
	CSRF          string `json:"csrf,omitempty"`
	Hostname      string `json:"hostname"`
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	resp := sessionResponse{Hostname: s.Hostname(), SetupRequired: !s.Admin.Exists()}
	if sess, ok := s.currentSession(r); ok {
		resp.Authenticated, resp.CSRF = true, sess.CSRF
	}
	writeJSON(w, http.StatusOK, resp)
}

type passwordBody struct {
	Password string `json:"password"`
}

func (s *Server) startSession(w http.ResponseWriter) (string, error) {
	admin, err := s.Admin.Load()
	if err != nil {
		return "", err
	}
	value, sess := s.Sessions.Issue(admin.Epoch)
	s.Sessions.SetCookie(w, value)
	return sess.CSRF, nil
}

func (s *Server) postSetup(w http.ResponseWriter, r *http.Request) {
	if err := auth.CheckOrigin(r); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	if s.Admin.Exists() {
		writeErr(w, http.StatusConflict, errors.New("an admin password is already set; please log in"))
		return
	}
	var body passwordBody
	if err := decode(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.Agent.SetAdminPassword(r.Context(), agent.PasswordRequest{Password: body.Password, Initial: true}); err != nil {
		s.agentErr(w, err)
		return
	}
	csrf, err := s.startSession(w)
	if err != nil {
		s.agentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sessionResponse{Authenticated: true, CSRF: csrf, Hostname: s.Hostname()})
}

func (s *Server) postLogin(w http.ResponseWriter, r *http.Request) {
	if err := auth.CheckOrigin(r); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	ip := auth.ClientIP(r)
	if ok, wait := s.Limiter.Allow(ip); !ok {
		w.Header().Set("Retry-After", strings.TrimSuffix((wait+time.Second).Truncate(time.Second).String(), "s"))
		writeErr(w, http.StatusTooManyRequests, errors.New("too many failed attempts; wait "+wait.Round(time.Second).String()))
		return
	}
	var body passwordBody
	if err := decode(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	admin, err := s.Admin.Load()
	if errors.Is(err, auth.ErrNoAdmin) {
		writeErr(w, http.StatusConflict, errors.New("no password set yet"))
		return
	}
	if err != nil {
		s.agentErr(w, err)
		return
	}
	ok, err := auth.VerifyPassword(body.Password, admin.Hash)
	if err != nil || !ok {
		s.Limiter.Failure(ip)
		log.Printf("web: failed login from %s", ip)
		writeErr(w, http.StatusUnauthorized, errors.New("wrong password"))
		return
	}
	s.Limiter.Success(ip)
	csrf, err := s.startSession(w)
	if err != nil {
		s.agentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sessionResponse{Authenticated: true, CSRF: csrf, Hostname: s.Hostname()})
}

func (s *Server) postLogout(w http.ResponseWriter, r *http.Request) {
	auth.ClearCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// ---- helpers ---------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, agent.ErrorResponse{Error: err.Error()})
}

// agentErr maps agent errors: 4xx messages are shown to the user, other
// errors are logged and reported generically.
func (s *Server) agentErr(w http.ResponseWriter, err error) {
	var se *agent.StatusError
	if errors.As(err, &se) && se.Code >= 400 && se.Code < 500 {
		writeErr(w, se.Code, err)
		return
	}
	log.Printf("web: %v", err)
	writeErr(w, http.StatusInternalServerError, err)
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.New("invalid request")
	}
	return nil
}
