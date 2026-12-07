// Package mtxapi is a minimal client for the MediaMTX control API (v3).
package mtxapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Client talks to MediaMTX on the loopback interface (anonymous access is
// allowed from localhost by our authInternalUsers).
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// New returns a client with short timeouts.
func New(baseURL string) *Client {
	return &Client{BaseURL: baseURL, HTTP: &http.Client{Timeout: 3 * time.Second}}
}

// ErrUnreachable means MediaMTX is not running (connection refused etc.).
var ErrUnreachable = errors.New("mediamtx API unreachable")

// ErrNotFound means the requested object does not exist.
var ErrNotFound = errors.New("not found")

func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("mediamtx API %s: %s: %s", path, resp.Status, body)
	}
	return json.Unmarshal(body, out)
}

// Info is /v3/info.
type Info struct {
	Version string    `json:"version"`
	Started time.Time `json:"started"`
}

// Info returns the server version and start time.
func (c *Client) Info(ctx context.Context) (*Info, error) {
	var i Info
	if err := c.get(ctx, "/v3/info", &i); err != nil {
		return nil, err
	}
	return &i, nil
}

// Track is one media track of a path.
type Track struct {
	Codec      string          `json:"codec"`
	CodecProps json.RawMessage `json:"codecProps"`
}

// Path is the runtime state of a path (/v3/paths/get/{name}).
type Path struct {
	Name          string     `json:"name"`
	Available     bool       `json:"available"`
	AvailableTime *time.Time `json:"availableTime"`
	Online        bool       `json:"online"`
	Source        *struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	} `json:"source"`
	Tracks2       []Track `json:"tracks2"`
	ReaderCount   int     `json:"readerCount"`
	InboundBytes  uint64  `json:"inboundBytes"`
	OutboundBytes uint64  `json:"outboundBytes"`
}

// Path returns the runtime state of a path.
func (c *Client) Path(ctx context.Context, name string) (*Path, error) {
	var p Path
	if err := c.get(ctx, "/v3/paths/get/"+url.PathEscape(name), &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// PathConf returns the effective configuration of a path as a generic map.
func (c *Client) PathConf(ctx context.Context, name string) (map[string]any, error) {
	var m map[string]any
	if err := c.get(ctx, "/v3/config/paths/get/"+url.PathEscape(name), &m); err != nil {
		return nil, err
	}
	return m, nil
}
