// Package bootcfg reads mediamtx-os.txt, the plain-text configuration file on
// the FAT boot partition. People edit this file with whatever editor they have
// (Notepad, TextEdit, nano), so decoding is deliberately forgiving and every
// problem is reported with a line number instead of failing silently.
package bootcfg

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// MaxSize is the largest file we accept.
const MaxSize = 64 << 10

// Severity of a diagnostic.
type Severity int

// Diagnostic severities.
const (
	Info Severity = iota
	Warn
	Error
)

func (s Severity) String() string {
	switch s {
	case Warn:
		return "warn"
	case Error:
		return "error"
	default:
		return "info"
	}
}

// Diag is a human-readable finding about the file.
type Diag struct {
	Severity Severity `json:"severity"`
	Line     int      `json:"line,omitempty"`
	Msg      string   `json:"msg"`
}

func (d Diag) String() string {
	if d.Line > 0 {
		return fmt.Sprintf("line %d: %s", d.Line, d.Msg)
	}
	return d.Msg
}

// Decode turns raw file bytes into LF-terminated text.
func Decode(b []byte) (string, []Diag, error) {
	var diags []Diag
	if len(b) > MaxSize {
		return "", nil, fmt.Errorf("file is %d bytes; the maximum is %d — is this the right file?", len(b), MaxSize)
	}
	if bytes.HasPrefix(b, []byte(`{\rtf`)) {
		return "", nil, errors.New("the file was saved as rich text (RTF). In TextEdit choose Format → Make Plain Text, then save again")
	}

	switch {
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		b = b[3:]
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}):
		s, err := decodeUTF16(b[2:], false)
		if err != nil {
			return "", nil, err
		}
		b = []byte(s)
		diags = append(diags, Diag{Severity: Info, Msg: "file is UTF-16 encoded (Notepad 'Unicode'); decoded it, but UTF-8 is preferred"})
	case bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		s, err := decodeUTF16(b[2:], true)
		if err != nil {
			return "", nil, err
		}
		b = []byte(s)
		diags = append(diags, Diag{Severity: Info, Msg: "file is UTF-16 encoded; decoded it, but UTF-8 is preferred"})
	}

	if bytes.IndexByte(b, 0) >= 0 {
		return "", nil, errors.New("file contains NUL bytes; it does not look like a text file")
	}

	s := string(b)
	if !utf8.ValidString(s) {
		s = decodeCP1252(b)
		diags = append(diags, Diag{Severity: Warn, Msg: "file is not valid UTF-8; read it as Windows-1252. Save it as UTF-8 if non-English characters look wrong"})
	}

	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s, diags, nil
}

func decodeUTF16(b []byte, bigEndian bool) (string, error) {
	if len(b)%2 != 0 {
		b = b[:len(b)-1]
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		if bigEndian {
			u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
		} else {
			u[i] = uint16(b[2*i+1])<<8 | uint16(b[2*i])
		}
	}
	return string(utf16.Decode(u)), nil
}

// cp1252 maps bytes 0x80–0x9F; everything else is Latin-1.
var cp1252 = [32]rune{
	0x20AC, 0xFFFD, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0xFFFD, 0x017D, 0xFFFD,
	0xFFFD, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0xFFFD, 0x017E, 0x0178,
}

func decodeCP1252(b []byte) string {
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		switch {
		case c < 0x80:
			sb.WriteByte(c)
		case c < 0xA0:
			sb.WriteRune(cp1252[c-0x80])
		default:
			sb.WriteRune(rune(c))
		}
	}
	return sb.String()
}
