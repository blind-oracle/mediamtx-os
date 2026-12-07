package mtxconf

import (
	"go.yaml.in/yaml/v3"
)

// AdminUser is the fixed user name of the administrator.
const AdminUser = "admin"

// StreamAuth is the stream access policy. Hashes are MediaMTX "sha256:..."
// credentials (see auth.MediaMTXHash).
type StreamAuth struct {
	// Public lets anyone on the network read streams without credentials.
	Public bool `json:"public"`
	// AdminHash is the admin password; empty until one is set.
	AdminHash string `json:"adminHash,omitempty"`
	// ViewerUser/ViewerHash is an optional extra read-only account.
	ViewerUser string `json:"viewerUser,omitempty"`
	ViewerHash string `json:"viewerHash,omitempty"`
}

type authPermission struct {
	Action string `yaml:"action"`
}

type authUser struct {
	User        string           `yaml:"user"`
	Pass        string           `yaml:"pass"`
	IPs         []string         `yaml:"ips"`
	Permissions []authPermission `yaml:"permissions"`
}

func perms(actions ...string) []authPermission {
	out := make([]authPermission, len(actions))
	for i, a := range actions {
		out[i] = authPermission{Action: a}
	}
	return out
}

// Users returns the authInternalUsers list for the policy. Localhost can
// always read and use the API: the web UI's status calls and live-view proxy
// depend on it, and local processes are trusted. Nobody may publish.
func (a StreamAuth) users() []authUser {
	users := []authUser{{
		User: "any", Pass: "", IPs: []string{"127.0.0.1", "::1"},
		Permissions: perms("api", "metrics", "read", "playback"),
	}}
	if a.Public {
		users = append(users, authUser{User: "any", Pass: "", IPs: []string{}, Permissions: perms("read", "playback")})
	}
	if a.AdminHash != "" {
		users = append(users, authUser{User: AdminUser, Pass: a.AdminHash, IPs: []string{}, Permissions: perms("read", "playback")})
	}
	if a.ViewerUser != "" && a.ViewerHash != "" {
		users = append(users, authUser{User: a.ViewerUser, Pass: a.ViewerHash, IPs: []string{}, Permissions: perms("read", "playback")})
	}
	return users
}

// SetAuth replaces authInternalUsers (and forces authMethod: internal).
func (d *Doc) SetAuth(a StreamAuth) error {
	var n yaml.Node
	if err := n.Encode(a.users()); err != nil {
		return err
	}
	// Keep the IP lists compact: ips: ["127.0.0.1", "::1"].
	for _, u := range n.Content {
		if ips := mapGet(u, "ips"); ips != nil {
			ips.Style = yaml.FlowStyle
			for _, ip := range ips.Content {
				ip.Style = yaml.DoubleQuotedStyle
			}
		}
		if pass := mapGet(u, "pass"); pass != nil {
			pass.Style = yaml.DoubleQuotedStyle
		}
	}
	mapSet(d.top(), "authMethod", plainNode("!!str", "internal"))
	mapSet(d.top(), "authInternalUsers", &n)
	return nil
}

// AuthUserNames lists the user names in authInternalUsers (for tests/status).
func (d *Doc) AuthUserNames() []string {
	n := mapGet(d.top(), "authInternalUsers")
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	var out []string
	for _, u := range n.Content {
		if v := mapGet(u, "user"); v != nil {
			out = append(out, v.Value)
		}
	}
	return out
}
