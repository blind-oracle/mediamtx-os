// Package mtxconf edits mediamtx.yml in place. It only touches the keys
// MediaMTX OS manages (paths.<cam>.rpiCamera*, authInternalUsers) through the
// yaml.v3 node API, so comments and any keys added by hand are preserved.
package mtxconf

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// CamPath is the MediaMTX path served by the camera.
const CamPath = "cam"

// Doc is a parsed mediamtx.yml.
type Doc struct {
	root yaml.Node
}

// Parse parses a YAML document whose top level is a mapping.
func Parse(b []byte) (*Doc, error) {
	d := &Doc{}
	if err := yaml.Unmarshal(b, &d.root); err != nil {
		return nil, fmt.Errorf("parse mediamtx.yml: %w", err)
	}
	if d.root.Kind == 0 {
		d.root = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if d.root.Kind != yaml.DocumentNode || len(d.root.Content) != 1 || d.root.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("parse mediamtx.yml: top level is not a mapping")
	}
	return d, nil
}

// Bytes serialises the document (2-space indent).
func (d *Doc) Bytes() ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&d.root); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return prettify(buf.Bytes()), nil
}

// prettify re-inserts the blank lines yaml.v3 drops, deterministically: one
// before every top-level comment block and before every top-level key that
// follows an indented block. Parsing ignores blank lines, so this is stable.
func prettify(b []byte) []byte {
	lines := strings.Split(string(b), "\n")
	out := make([]string, 0, len(lines)+16)
	indented := func(l string) bool { return l != "" && (l[0] == ' ' || l[0] == '\t') }
	for i, l := range lines {
		if i > 0 && l != "" && !indented(l) {
			prev := lines[i-1]
			switch {
			case prev == "":
			case l[0] == '#' && prev[0] != '#':
				out = append(out, "")
			case l[0] != '#' && indented(prev):
				out = append(out, "")
			}
		}
		out = append(out, l)
	}
	return []byte(strings.Join(out, "\n"))
}

func (d *Doc) top() *yaml.Node { return d.root.Content[0] }

// mapGet returns the value node for key in mapping m, or nil.
func mapGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// mapSet sets key in mapping m to val, keeping the key's position and
// comments if it already exists.
func mapSet(m *yaml.Node, key string, val *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			old := m.Content[i+1]
			val.LineComment = old.LineComment
			if val.Kind == yaml.ScalarNode && old.Kind == yaml.ScalarNode {
				val.HeadComment, val.FootComment = old.HeadComment, old.FootComment
			}
			m.Content[i+1] = val
			return
		}
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		val)
}

// mapping returns the mapping value for key, creating it if create is set.
func mapping(parent *yaml.Node, key string, create bool) *yaml.Node {
	n := mapGet(parent, key)
	if n != nil && n.Kind == yaml.MappingNode {
		return n
	}
	if !create {
		return nil
	}
	// Replace a null/scalar value (e.g. "cam:" with nothing after it).
	n = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	mapSet(parent, key, n)
	return n
}

// pathNode returns the mapping for paths.<name>.
func (d *Doc) pathNode(name string, create bool) *yaml.Node {
	paths := mapping(d.top(), "paths", create)
	if paths == nil {
		return nil
	}
	return mapping(paths, name, create)
}

// GetString returns a top-level scalar value.
func (d *Doc) GetString(key string) (string, bool) {
	n := mapGet(d.top(), key)
	if n == nil || n.Kind != yaml.ScalarNode {
		return "", false
	}
	return n.Value, true
}

func strNode(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s, Style: yaml.DoubleQuotedStyle}
}

func plainNode(tag, v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: v}
}
