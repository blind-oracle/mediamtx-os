package web

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"mediamtx-os/internal/agent"
	"mediamtx-os/internal/auth"
	"mediamtx-os/internal/mtxapi"
	"mediamtx-os/internal/mtxconf"
	"mediamtx-os/internal/system"
)

// ---- status ----------------------------------------------------------------

type trackView struct {
	Codec  string `json:"codec"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

type statusResponse struct {
	Board    system.Board   `json:"board"`
	Release  system.Release `json:"release"`
	Hostname string         `json:"hostname"`
	System   system.Info    `json:"system"`
	MediaMTX struct {
		Running bool       `json:"running"`
		Version string     `json:"version,omitempty"`
		Started *time.Time `json:"started,omitempty"`
	} `json:"mediamtx"`
	Stream struct {
		Online        bool        `json:"online"`
		Available     bool        `json:"available"`
		Readers       int         `json:"readers"`
		Tracks        []trackView `json:"tracks"`
		InboundBytes  uint64      `json:"inboundBytes"`
		OutboundBytes uint64      `json:"outboundBytes"`
	} `json:"stream"`
	Cameras     []system.Camera `json:"cameras"`
	CameraError string          `json:"cameraError,omitempty"`
	Network     struct {
		Devices  any    `json:"devices"`
		WifiSSID string `json:"wifiSsid,omitempty"`
	} `json:"network"`
	StreamAuth agent.StreamAuthView `json:"streamAuth"`
	URLs       struct {
		RTSP   string `json:"rtsp"`
		HLS    string `json:"hls"`
		WebRTC string `json:"webrtc"`
	} `json:"urls"`
}

func requestHost(r *http.Request) string {
	h := r.Host
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	if ip := net.ParseIP(h); ip != nil && ip.To4() == nil {
		return "[" + h + "]"
	}
	return h
}

func (s *Server) getStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var resp statusResponse
	var wg sync.WaitGroup
	var st *agent.State
	var stErr error
	wg.Add(1)
	go func() { defer wg.Done(); st, stErr = s.Agent.State(ctx) }()

	if info, err := s.MTX.Info(ctx); err == nil {
		resp.MediaMTX.Running, resp.MediaMTX.Version = true, info.Version
		started := info.Started
		resp.MediaMTX.Started = &started
	}
	if p, err := s.MTX.Path(ctx, mtxconf.CamPath); err == nil {
		resp.Stream.Online, resp.Stream.Available = p.Online, p.Available
		resp.Stream.Readers = p.ReaderCount
		resp.Stream.InboundBytes, resp.Stream.OutboundBytes = p.InboundBytes, p.OutboundBytes
		for _, t := range p.Tracks2 {
			tv := trackView{Codec: t.Codec}
			var props struct{ Width, Height int }
			if json.Unmarshal(t.CodecProps, &props) == nil {
				tv.Width, tv.Height = props.Width, props.Height
			}
			resp.Stream.Tracks = append(resp.Stream.Tracks, tv)
		}
	} else if !errors.Is(err, mtxapi.ErrUnreachable) && !errors.Is(err, mtxapi.ErrNotFound) {
		resp.CameraError = err.Error()
	}
	resp.System = s.SysInfo()
	wg.Wait()
	if stErr != nil {
		s.agentErr(w, stErr)
		return
	}
	resp.Board, resp.Release, resp.Hostname = st.Board, st.Release, st.Hostname
	resp.Cameras = st.Cameras
	if resp.CameraError == "" {
		resp.CameraError = st.CameraError
	}
	resp.Network.Devices = st.Devices
	if st.Wifi != nil {
		resp.Network.WifiSSID = st.Wifi.SSID
	}
	resp.StreamAuth = st.StreamAuth
	host := requestHost(r)
	resp.URLs.RTSP = "rtsp://" + host + ":8554/cam"
	resp.URLs.HLS = "http://" + host + ":8888/cam/"
	resp.URLs.WebRTC = "http://" + host + ":8889/cam/"
	writeJSON(w, http.StatusOK, resp)
}

// ---- camera ----------------------------------------------------------------

func (s *Server) getCamera(w http.ResponseWriter, r *http.Request) {
	resp, err := s.Agent.Camera(r.Context())
	if err != nil {
		s.agentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) putCamera(w http.ResponseWriter, r *http.Request) {
	var c mtxconf.Camera
	if err := decode(r, &c); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	resp, err := s.Agent.SetCamera(r.Context(), c)
	if err != nil {
		s.agentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---- network ---------------------------------------------------------------

type networkResponse struct {
	Devices     any               `json:"devices"`
	Wifi        *agent.WifiConfig `json:"wifi"`
	Eth         *agent.EthConfig  `json:"eth"`
	WifiCountry string            `json:"wifiCountry"`
	Addresses   []system.Address  `json:"addresses"`
}

func (s *Server) getNetwork(w http.ResponseWriter, r *http.Request) {
	st, err := s.Agent.State(r.Context())
	if err != nil {
		s.agentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, networkResponse{
		Devices: st.Devices, Wifi: st.Wifi, Eth: st.Eth, WifiCountry: st.WifiCountry, Addresses: s.SysInfo().Addresses,
	})
}

func (s *Server) getScan(w http.ResponseWriter, r *http.Request) {
	aps, err := s.Agent.Scan(r.Context())
	if err != nil {
		s.agentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, aps)
}

func (s *Server) putWifi(w http.ResponseWriter, r *http.Request) {
	var req agent.WifiRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	job, err := s.Agent.SetWifi(r.Context(), req)
	if err != nil {
		s.agentErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) putEth(w http.ResponseWriter, r *http.Request) {
	var req agent.EthRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	job, err := s.Agent.SetEth(r.Context(), req)
	if err != nil {
		s.agentErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	job, err := s.Agent.Job(r.Context(), r.PathValue("id"))
	if err != nil {
		s.agentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// ---- system ----------------------------------------------------------------

type systemResponse struct {
	Hostname   string               `json:"hostname"`
	Timezone   string               `json:"timezone"`
	StreamAuth agent.StreamAuthView `json:"streamAuth"`
	Release    system.Release       `json:"release"`
	Board      system.Board         `json:"board"`
}

func (s *Server) getSystem(w http.ResponseWriter, r *http.Request) {
	st, err := s.Agent.State(r.Context())
	if err != nil {
		s.agentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, systemResponse{Hostname: st.Hostname, Timezone: st.Timezone, StreamAuth: st.StreamAuth, Release: st.Release, Board: st.Board})
}

func (s *Server) putHostname(w http.ResponseWriter, r *http.Request) {
	var req agent.HostnameRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.Agent.SetHostname(r.Context(), req.Hostname); err != nil {
		s.agentErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) putTimezone(w http.ResponseWriter, r *http.Request) {
	var req agent.TimezoneRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.Agent.SetTimezone(r.Context(), req.Timezone); err != nil {
		s.agentErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type changePasswordBody struct {
	Current string `json:"current"`
	New     string `json:"new"`
}

func (s *Server) postPassword(w http.ResponseWriter, r *http.Request) {
	var body changePasswordBody
	if err := decode(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	admin, err := s.Admin.Load()
	if err != nil {
		s.agentErr(w, err)
		return
	}
	ip := auth.ClientIP(r)
	if ok, _ := s.Limiter.Allow(ip); !ok {
		writeErr(w, http.StatusTooManyRequests, errors.New("too many failed attempts; try again later"))
		return
	}
	if ok, err := auth.VerifyPassword(body.Current, admin.Hash); err != nil || !ok {
		s.Limiter.Failure(ip)
		writeErr(w, http.StatusBadRequest, errors.New("the current password is wrong"))
		return
	}
	if err := s.Agent.SetAdminPassword(r.Context(), agent.PasswordRequest{Password: body.New}); err != nil {
		s.agentErr(w, err)
		return
	}
	// The epoch changed: every other session is now invalid; renew ours.
	csrf, err := s.startSession(w)
	if err != nil {
		s.agentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sessionResponse{Authenticated: true, CSRF: csrf, Hostname: s.Hostname()})
}

func (s *Server) putStreamAuth(w http.ResponseWriter, r *http.Request) {
	var req agent.StreamAuthRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.Agent.SetStreamAuth(r.Context(), req); err != nil {
		s.agentErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) postReboot(w http.ResponseWriter, r *http.Request) {
	if err := s.Agent.Reboot(r.Context()); err != nil {
		s.agentErr(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) postShutdown(w http.ResponseWriter, r *http.Request) {
	if err := s.Agent.Shutdown(r.Context()); err != nil {
		s.agentErr(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) postRestartMediaMTX(w http.ResponseWriter, r *http.Request) {
	if err := s.Agent.RestartMediaMTX(r.Context()); err != nil {
		s.agentErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getLogs(w http.ResponseWriter, r *http.Request) {
	resp, err := s.Agent.Logs(r.Context(), r.URL.Query().Get("unit"))
	if err != nil {
		s.agentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
