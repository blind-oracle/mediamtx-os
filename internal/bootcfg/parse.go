package bootcfg

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

// Entry is one KEY=value assignment.
type Entry struct {
	Key   string
	Value string
	Line  int
}

// File is a parsed configuration file.
type File struct {
	Entries []Entry
	Diags   []Diag
}

var reKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// ReadFile reads, decodes, parses and checks a configuration file.
func ReadFile(path string) (*File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseBytes(b)
}

// ParseBytes decodes, parses and checks file contents.
func ParseBytes(b []byte) (*File, error) {
	text, diags, err := Decode(b)
	if err != nil {
		return nil, err
	}
	f := Parse(text)
	f.Diags = append(diags, f.Diags...)
	f.Check()
	return f, nil
}

// Parse parses decoded text. It never fails; problems become diagnostics.
func Parse(text string) *File {
	f := &File{}
	seen := map[string]int{}
	for i, raw := range strings.Split(text, "\n") {
		lineNo := i + 1
		line := strings.TrimSpace(raw)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' && line[len(line)-1] == ']' {
			// INI section headers are harmless; ignore them.
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			f.Diags = append(f.Diags, Diag{Severity: Warn, Line: lineNo, Msg: fmt.Sprintf("ignored %q: expected KEY=value", truncate(line, 40))})
			continue
		}
		key := strings.TrimSpace(line[:eq])
		if len(key) > 7 && strings.EqualFold(key[:7], "export ") {
			key = strings.TrimSpace(key[7:])
		}
		key = strings.ToUpper(key)
		if !reKey.MatchString(key) {
			f.Diags = append(f.Diags, Diag{Severity: Warn, Line: lineNo, Msg: fmt.Sprintf("ignored invalid key %q", truncate(key, 40))})
			continue
		}
		value, note := unquote(strings.TrimSpace(line[eq+1:]))
		if note != "" {
			f.Diags = append(f.Diags, Diag{Severity: Warn, Line: lineNo, Msg: key + ": " + note})
		}
		if prev, ok := seen[key]; ok {
			if k, known := Lookup(key); !known || !k.Multi {
				f.Diags = append(f.Diags, Diag{Severity: Warn, Line: lineNo,
					Msg: fmt.Sprintf("%s is set more than once (also on line %d); using this one", key, prev)})
			}
		}
		seen[key] = lineNo
		f.Entries = append(f.Entries, Entry{Key: key, Value: value, Line: lineNo})
	}
	return f
}

// unquote strips one pair of matching outer quotes. Inside double quotes, \"
// and \\ are unescaped. Typographic ("smart") quotes added by word processors
// are accepted with a note.
func unquote(v string) (string, string) {
	if len(v) >= 2 {
		first, last := v[0], v[len(v)-1]
		if (first == '"' || first == '\'') && first == last {
			inner := v[1 : len(v)-1]
			if first == '"' {
				inner = strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(inner)
			}
			return inner, ""
		}
	}
	for _, pair := range [][2]string{{"“", "”"}, {"”", "”"}, {"„", "“"}, {"‘", "’"}, {"’", "’"}, {"«", "»"}} {
		if strings.HasPrefix(v, pair[0]) && strings.HasSuffix(v, pair[1]) && len(v) >= len(pair[0])+len(pair[1]) {
			return v[len(pair[0]) : len(v)-len(pair[1])], "removed typographic quotes (use a plain-text editor to avoid this)"
		}
	}
	return v, ""
}

// Check adds diagnostics for unknown keys.
func (f *File) Check() {
	for _, e := range f.Entries {
		if _, ok := Lookup(e.Key); ok {
			continue
		}
		msg := fmt.Sprintf("unknown key %s (ignored)", e.Key)
		if s := Suggest(e.Key); s != "" {
			msg = fmt.Sprintf("unknown key %s (ignored) — did you mean %s?", e.Key, s)
		}
		f.Diags = append(f.Diags, Diag{Severity: Warn, Line: e.Line, Msg: msg})
	}
	sort.SliceStable(f.Diags, func(i, j int) bool { return f.Diags[i].Line < f.Diags[j].Line })
}

// Get returns the last value assigned to key.
func (f *File) Get(key string) string {
	v, _ := f.Lookup(key)
	return v
}

// Lookup returns the last value assigned to key and whether it was present.
func (f *File) Lookup(key string) (string, bool) {
	for i := len(f.Entries) - 1; i >= 0; i-- {
		if f.Entries[i].Key == key {
			return f.Entries[i].Value, true
		}
	}
	return "", false
}

// LineOf returns the line of the last assignment to key (0 if absent).
func (f *File) LineOf(key string) int {
	for i := len(f.Entries) - 1; i >= 0; i-- {
		if f.Entries[i].Key == key {
			return f.Entries[i].Line
		}
	}
	return 0
}

// All returns every non-empty value assigned to key, in file order.
func (f *File) All(key string) []string {
	var out []string
	for _, e := range f.Entries {
		if e.Key == key && e.Value != "" {
			out = append(out, e.Value)
		}
	}
	return out
}

// GroupValues returns the effective values of every key in group g (empty
// string for absent keys), with multi-value keys joined by newlines.
func (f *File) GroupValues(g Group) map[string]string {
	out := map[string]string{}
	for _, k := range Keys {
		if k.Group != g {
			continue
		}
		if k.Multi {
			out[k.Name] = strings.Join(f.All(k.Name), "\n")
		} else {
			out[k.Name] = f.Get(k.Name)
		}
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
