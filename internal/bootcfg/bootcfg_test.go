package bootcfg

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"
)

func utf16le(s string, bom bool) []byte {
	u := utf16.Encode([]rune(s))
	var b []byte
	if bom {
		b = append(b, 0xFF, 0xFE)
	}
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	return b
}

func TestParseValues(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
		want  map[string]string
		diag  string // substring expected in some diagnostic
	}{
		{"plain", []byte("WIFI_SSID=Home\nWIFI_PASSWORD=secret123\n"), map[string]string{"WIFI_SSID": "Home", "WIFI_PASSWORD": "secret123"}, ""},
		{"crlf", []byte("WIFI_SSID=Home\r\nWIFI_PASSWORD=secret123\r\n"), map[string]string{"WIFI_SSID": "Home", "WIFI_PASSWORD": "secret123"}, ""},
		{"lone cr (classic mac)", []byte("WIFI_SSID=Home\rHOSTNAME=cam\r"), map[string]string{"WIFI_SSID": "Home", "HOSTNAME": "cam"}, ""},
		{"utf8 bom", []byte("\xEF\xBB\xBFWIFI_SSID=Home\n"), map[string]string{"WIFI_SSID": "Home"}, ""},
		{"utf16le bom crlf", utf16le("WIFI_SSID=Café ☕\r\nHOSTNAME=cam\r\n", true), map[string]string{"WIFI_SSID": "Café ☕", "HOSTNAME": "cam"}, "UTF-16"},
		{"spaces in ssid", []byte("WIFI_SSID = My Home Network  \n"), map[string]string{"WIFI_SSID": "My Home Network"}, ""},
		{"quoted keeps spaces", []byte(`WIFI_SSID=" padded "` + "\n"), map[string]string{"WIFI_SSID": " padded "}, ""},
		{"single quotes", []byte("WIFI_PASSWORD='p\"ss word'\n"), map[string]string{"WIFI_PASSWORD": `p"ss word`}, ""},
		{"escaped quote in double quotes", []byte(`WIFI_PASSWORD="a\"b\\c"` + "\n"), map[string]string{"WIFI_PASSWORD": `a"b\c`}, ""},
		{"hash in value is not a comment", []byte("WIFI_PASSWORD=abc#def # not a comment\n"), map[string]string{"WIFI_PASSWORD": "abc#def # not a comment"}, ""},
		{"equals in value", []byte("WIFI_PASSWORD=a=b=c\n"), map[string]string{"WIFI_PASSWORD": "a=b=c"}, ""},
		{"comments and blanks", []byte("# comment\n; also comment\n\n   \nHOSTNAME=cam\n"), map[string]string{"HOSTNAME": "cam"}, ""},
		{"lowercase key + export", []byte("export wifi_ssid=Home\n"), map[string]string{"WIFI_SSID": "Home"}, ""},
		{"smart quotes", []byte("WIFI_SSID=“Home”\n"), map[string]string{"WIFI_SSID": "Home"}, "typographic"},
		{"duplicate last wins", []byte("HOSTNAME=a\nHOSTNAME=b\n"), map[string]string{"HOSTNAME": "b"}, "more than once"},
		{"unknown key suggestion", []byte("WIFI_PASWORD=x\n"), map[string]string{"WIFI_PASSWORD": ""}, "did you mean WIFI_PASSWORD"},
		{"line without equals", []byte("hello world\nHOSTNAME=x\n"), map[string]string{"HOSTNAME": "x"}, "expected KEY=value"},
		{"cp1252 fallback", []byte("WIFI_SSID=Caf\xe9\n"), map[string]string{"WIFI_SSID": "Café"}, "Windows-1252"},
		{"emoji ssid", []byte("WIFI_SSID=🏠 Net\n"), map[string]string{"WIFI_SSID": "🏠 Net"}, ""},
		{"ini section ignored", []byte("[wifi]\nWIFI_SSID=x\n"), map[string]string{"WIFI_SSID": "x"}, ""},
		{"empty value", []byte("WIFI_SSID=\n"), map[string]string{"WIFI_SSID": ""}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := ParseBytes(tt.input)
			if err != nil {
				t.Fatalf("ParseBytes: %v", err)
			}
			for k, want := range tt.want {
				if got := f.Get(k); got != want {
					t.Errorf("%s = %q, want %q", k, got, want)
				}
			}
			if tt.diag != "" {
				found := false
				for _, d := range f.Diags {
					if strings.Contains(d.Msg, tt.diag) {
						found = true
					}
				}
				if !found {
					t.Errorf("expected a diagnostic containing %q, got %v", tt.diag, f.Diags)
				}
			}
		})
	}
}

func TestDecodeErrors(t *testing.T) {
	for name, in := range map[string][]byte{
		"rtf":      []byte(`{\rtf1\ansi WIFI_SSID=x}`),
		"nul":      []byte("WIFI_SSID=x\x00\n"),
		"too big":  []byte(strings.Repeat("#", MaxSize+1)),
		"utf16 be": append([]byte{0xFE, 0xFF}, 0, 'A', 0, 0),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseBytes(in); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestMultiKeyAccumulates(t *testing.T) {
	f, err := ParseBytes([]byte("SSH_AUTHORIZED_KEY=ssh-ed25519 AAA a\nSSH_AUTHORIZED_KEY=ssh-ed25519 BBB b\nSSH_AUTHORIZED_KEY=\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.All("SSH_AUTHORIZED_KEY"); len(got) != 2 {
		t.Fatalf("All = %v", got)
	}
	for _, d := range f.Diags {
		if strings.Contains(d.Msg, "more than once") {
			t.Errorf("multi key must not warn about duplicates: %v", d)
		}
	}
	vals := f.GroupValues(GroupSSH)
	if vals["SSH_AUTHORIZED_KEY"] != "ssh-ed25519 AAA a\nssh-ed25519 BBB b" {
		t.Errorf("GroupValues = %q", vals["SSH_AUTHORIZED_KEY"])
	}
}

func TestIsDefault(t *testing.T) {
	if !IsDefault(map[string]string{"SSH": "no", "SSH_USER": "admin", "SSH_PASSWORD": ""}) {
		t.Error("defaults should be default")
	}
	if !IsDefault(map[string]string{"SSH": "NO"}) {
		t.Error("default comparison should ignore case")
	}
	if IsDefault(map[string]string{"SSH": "yes"}) {
		t.Error("SSH=yes is not default")
	}
}

func TestSuggest(t *testing.T) {
	if s := Suggest("HOSTNAM"); s != "HOSTNAME" {
		t.Errorf("Suggest = %q", s)
	}
	if s := Suggest("COMPLETELY_DIFFERENT"); s != "" {
		t.Errorf("Suggest = %q", s)
	}
}

// The shipped template must document every key and only known keys, and
// must parse without warnings.
func TestTemplateMatchesSchema(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	tmpl := filepath.Join(filepath.Dir(file), "..", "..", "stage-mediamtx", "02-mediamtx-os", "files", "mediamtx-os.txt")
	b, err := os.ReadFile(tmpl)
	if err != nil {
		t.Fatalf("read template: %v", err)
	}
	f, err := ParseBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Diags {
		t.Errorf("template diagnostic: %v", d)
	}
	present := map[string]bool{}
	for _, e := range f.Entries {
		present[e.Key] = true
	}
	for _, k := range Keys {
		if !present[k.Name] {
			t.Errorf("template is missing key %s", k.Name)
		}
	}
	// A fresh template must be a no-op for every group.
	for _, g := range GroupOrder {
		if !IsDefault(f.GroupValues(g)) {
			t.Errorf("template group %s is not default: %v", g, f.GroupValues(g))
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("WIFI_SSID=Home\r\nWIFI_PASSWORD=\"x\\\"y\"\n"))
	f.Add(utf16le("HOSTNAME=cam\r\n", true))
	f.Add([]byte("\xEF\xBB\xBFexport a=b\n[x]\n=\n=="))
	f.Fuzz(func(t *testing.T, b []byte) {
		file, err := ParseBytes(b)
		if err != nil {
			return
		}
		for _, e := range file.Entries {
			if !reKey.MatchString(e.Key) {
				t.Fatalf("invalid key accepted: %q", e.Key)
			}
			if strings.ContainsAny(e.Value, "\r\n") {
				t.Fatalf("value contains a newline: %q", e.Value)
			}
		}
	})
}
