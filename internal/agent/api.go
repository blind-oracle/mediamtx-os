// Package agent is the root helper behind the web UI. It listens on a Unix
// socket that only root and the mtxweb user can connect to, and exposes a
// small, typed JSON API. Every request is validated here; commands are run
// with argument lists (never a shell) and only fixed files are written, so a
// compromised web process cannot do more than an administrator could do
// through the UI.
package agent

import (
	"mediamtx-os/internal/mtxconf"
	"mediamtx-os/internal/netcfg"
	"mediamtx-os/internal/system"
)

// State is returned by GET /v1/state.
type State struct {
	Board       system.Board         `json:"board"`
	Release     system.Release       `json:"release"`
	Hostname    string               `json:"hostname"`
	Timezone    string               `json:"timezone"`
	WifiCountry string               `json:"wifiCountry"`
	Cameras     []system.Camera      `json:"cameras"`
	CameraError string               `json:"cameraError,omitempty"`
	Devices     []netcfg.DeviceState `json:"devices"`
	Wifi        *WifiConfig          `json:"wifi"`
	Eth         *EthConfig           `json:"eth"`
	StreamAuth  StreamAuthView       `json:"streamAuth"`
	HWEncoder   bool                 `json:"hwEncoder"`
}

// IPv4Config is the JSON form of a static/DHCP IPv4 setting.
type IPv4Config struct {
	Method  string   `json:"method"` // "dhcp" or "static"
	Address string   `json:"address,omitempty"`
	Gateway string   `json:"gateway,omitempty"`
	DNS     []string `json:"dns,omitempty"`
}

// WifiConfig is our Wi-Fi profile (the password is never returned).
type WifiConfig struct {
	SSID        string     `json:"ssid"`
	Hidden      bool       `json:"hidden"`
	Security    string     `json:"security"`
	HasPassword bool       `json:"hasPassword"`
	IPv4        IPv4Config `json:"ipv4"`
}

// EthConfig is our Ethernet profile.
type EthConfig struct {
	IPv4 IPv4Config `json:"ipv4"`
}

// StreamAuthView is the stream policy without hashes.
type StreamAuthView struct {
	Public     bool   `json:"public"`
	AdminSet   bool   `json:"adminSet"`
	ViewerUser string `json:"viewerUser,omitempty"`
}

// WifiRequest is PUT /v1/network/wifi. An empty SSID removes the profile.
// An empty Password keeps the current one when the SSID is unchanged.
type WifiRequest struct {
	SSID     string     `json:"ssid"`
	Password string     `json:"password"`
	Hidden   bool       `json:"hidden"`
	Security string     `json:"security"`
	Country  string     `json:"country"`
	IPv4     IPv4Config `json:"ipv4"`
}

// EthRequest is PUT /v1/network/eth.
type EthRequest struct {
	IPv4 IPv4Config `json:"ipv4"`
}

// Job is an asynchronous network change.
type Job struct {
	ID      string `json:"id"`
	Status  string `json:"status"` // running, ok, rolled-back, failed
	Message string `json:"message,omitempty"`
}

// PasswordRequest is POST /v1/admin-password.
type PasswordRequest struct {
	Password string `json:"password"`
	Initial  bool   `json:"initial"`
}

// StreamAuthRequest is PUT /v1/stream-auth.
type StreamAuthRequest struct {
	Public         bool   `json:"public"`
	ViewerUser     string `json:"viewerUser"`
	ViewerPassword string `json:"viewerPassword"`
}

// HostnameRequest is PUT /v1/hostname.
type HostnameRequest struct {
	Hostname string `json:"hostname"`
}

// TimezoneRequest is PUT /v1/timezone.
type TimezoneRequest struct {
	Timezone string `json:"timezone"`
}

// CameraResponse is GET /v1/camera.
type CameraResponse struct {
	Camera    mtxconf.Camera `json:"camera"`
	Defaults  mtxconf.Camera `json:"defaults"`
	HWEncoder bool           `json:"hwEncoder"`
}

// LogsResponse is GET /v1/logs.
type LogsResponse struct {
	Unit string `json:"unit"`
	Text string `json:"text"`
}

// ErrorResponse is returned with 4xx/5xx statuses.
type ErrorResponse struct {
	Error string `json:"error"`
}
