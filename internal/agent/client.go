package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"mediamtx-os/internal/mtxconf"
	"mediamtx-os/internal/netcfg"
)

// API is what the web UI needs from the agent. Client implements it over the
// Unix socket; Fake implements it in memory for tests and development.
type API interface {
	State(ctx context.Context) (*State, error)
	Camera(ctx context.Context) (*CameraResponse, error)
	SetCamera(ctx context.Context, c mtxconf.Camera) (*CameraResponse, error)
	SetStreamAuth(ctx context.Context, req StreamAuthRequest) error
	SetAdminPassword(ctx context.Context, req PasswordRequest) error
	SetWifi(ctx context.Context, req WifiRequest) (*Job, error)
	SetEth(ctx context.Context, req EthRequest) (*Job, error)
	Job(ctx context.Context, id string) (*Job, error)
	Scan(ctx context.Context) ([]netcfg.AccessPoint, error)
	SetHostname(ctx context.Context, name string) error
	SetTimezone(ctx context.Context, tz string) error
	Reboot(ctx context.Context) error
	Shutdown(ctx context.Context) error
	RestartMediaMTX(ctx context.Context) error
	Logs(ctx context.Context, unit string) (*LogsResponse, error)
}

// StatusError is a non-2xx agent response.
type StatusError struct {
	Code int
	Msg  string
}

func (e *StatusError) Error() string { return e.Msg }

// IsClientError reports whether err is a 4xx from the agent (the message is
// safe and useful to show to the user).
func IsClientError(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Code >= 400 && se.Code < 500
}

// Client talks to the agent over its Unix socket.
type Client struct {
	http *http.Client
}

// NewClient returns a client for the socket at path.
func NewClient(socket string) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns: 4,
	}
	return &Client{http: &http.Client{Transport: tr, Timeout: 90 * time.Second}}
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://agent"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("agent unavailable: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		var e ErrorResponse
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return &StatusError{Code: resp.StatusCode, Msg: e.Error}
		}
		return &StatusError{Code: resp.StatusCode, Msg: resp.Status}
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// State implements API.
func (c *Client) State(ctx context.Context) (*State, error) {
	var s State
	return &s, c.do(ctx, http.MethodGet, "/v1/state", nil, &s)
}

// Camera implements API.
func (c *Client) Camera(ctx context.Context) (*CameraResponse, error) {
	var r CameraResponse
	return &r, c.do(ctx, http.MethodGet, "/v1/camera", nil, &r)
}

// SetCamera implements API.
func (c *Client) SetCamera(ctx context.Context, cam mtxconf.Camera) (*CameraResponse, error) {
	var r CameraResponse
	return &r, c.do(ctx, http.MethodPut, "/v1/camera", cam, &r)
}

// SetStreamAuth implements API.
func (c *Client) SetStreamAuth(ctx context.Context, req StreamAuthRequest) error {
	return c.do(ctx, http.MethodPut, "/v1/stream-auth", req, nil)
}

// SetAdminPassword implements API.
func (c *Client) SetAdminPassword(ctx context.Context, req PasswordRequest) error {
	return c.do(ctx, http.MethodPost, "/v1/admin-password", req, nil)
}

// SetWifi implements API.
func (c *Client) SetWifi(ctx context.Context, req WifiRequest) (*Job, error) {
	var j Job
	return &j, c.do(ctx, http.MethodPut, "/v1/network/wifi", req, &j)
}

// SetEth implements API.
func (c *Client) SetEth(ctx context.Context, req EthRequest) (*Job, error) {
	var j Job
	return &j, c.do(ctx, http.MethodPut, "/v1/network/eth", req, &j)
}

// Job implements API.
func (c *Client) Job(ctx context.Context, id string) (*Job, error) {
	var j Job
	return &j, c.do(ctx, http.MethodGet, "/v1/jobs/"+url.PathEscape(id), nil, &j)
}

// Scan implements API.
func (c *Client) Scan(ctx context.Context) ([]netcfg.AccessPoint, error) {
	var aps []netcfg.AccessPoint
	return aps, c.do(ctx, http.MethodGet, "/v1/network/scan", nil, &aps)
}

// SetHostname implements API.
func (c *Client) SetHostname(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodPut, "/v1/hostname", HostnameRequest{Hostname: name}, nil)
}

// SetTimezone implements API.
func (c *Client) SetTimezone(ctx context.Context, tz string) error {
	return c.do(ctx, http.MethodPut, "/v1/timezone", TimezoneRequest{Timezone: tz}, nil)
}

// Reboot implements API.
func (c *Client) Reboot(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/reboot", nil, nil)
}

// Shutdown implements API.
func (c *Client) Shutdown(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/shutdown", nil, nil)
}

// RestartMediaMTX implements API.
func (c *Client) RestartMediaMTX(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/restart-mediamtx", nil, nil)
}

// Logs implements API.
func (c *Client) Logs(ctx context.Context, unit string) (*LogsResponse, error) {
	var r LogsResponse
	return &r, c.do(ctx, http.MethodGet, "/v1/logs?unit="+url.QueryEscape(unit), nil, &r)
}
