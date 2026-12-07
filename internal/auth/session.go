package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// CookieName is the session cookie name.
const CookieName = "mtxos_session"

// Session is the signed content of the session cookie.
type Session struct {
	Epoch   int64  `json:"e"`
	Expires int64  `json:"x"`
	CSRF    string `json:"c"`
}

// Sessions issues and verifies HMAC-signed, stateless session cookies.
type Sessions struct {
	key    []byte
	MaxAge time.Duration
}

// LoadOrCreateKey reads a 32-byte HMAC key from path, creating it if needed.
func LoadOrCreateKey(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil && len(b) == 32 {
		return b, nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

// NewSessions creates a session manager.
func NewSessions(key []byte, maxAge time.Duration) *Sessions {
	return &Sessions{key: key, MaxAge: maxAge}
}

func (s *Sessions) sign(payload []byte) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write(payload)
	return m.Sum(nil)
}

// Issue creates a new session for the given password epoch and returns the
// cookie value and session.
func (s *Sessions) Issue(epoch int64) (string, Session) {
	sess := Session{Epoch: epoch, Expires: time.Now().Add(s.MaxAge).Unix(), CSRF: RandomToken(24)}
	payload, _ := json.Marshal(sess)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(payload) + "." + enc.EncodeToString(s.sign(payload)), sess
}

// Verify checks a cookie value; the session is valid only for the current
// password epoch.
func (s *Sessions) Verify(value string, epoch int64) (Session, error) {
	enc := base64.RawURLEncoding
	p, sig, ok := strings.Cut(value, ".")
	if !ok {
		return Session{}, errors.New("malformed session")
	}
	payload, err := enc.DecodeString(p)
	if err != nil {
		return Session{}, errors.New("malformed session")
	}
	got, err := enc.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.sign(payload)) {
		return Session{}, errors.New("invalid session signature")
	}
	var sess Session
	if err := json.Unmarshal(payload, &sess); err != nil {
		return Session{}, errors.New("malformed session")
	}
	if time.Now().Unix() > sess.Expires {
		return Session{}, errors.New("session expired")
	}
	if sess.Epoch != epoch {
		return Session{}, errors.New("session revoked (password changed)")
	}
	return sess, nil
}

// SetCookie writes the session cookie.
func (s *Sessions) SetCookie(w http.ResponseWriter, value string) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: value, Path: "/", MaxAge: int(s.MaxAge.Seconds()),
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

// ClearCookie removes the session cookie.
func ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

// CheckCSRF validates a state-changing request: the X-CSRF-Token header must
// match the session, and Origin (if sent) must match Host.
func CheckCSRF(r *http.Request, sess Session) error {
	tok := r.Header.Get("X-CSRF-Token")
	if tok == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(sess.CSRF)) != 1 {
		return errors.New("missing or invalid CSRF token")
	}
	return CheckOrigin(r)
}

// CheckOrigin rejects cross-site requests by comparing Origin to Host.
func CheckOrigin(r *http.Request) error {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return nil
	}
	u, err := url.Parse(origin)
	if err != nil || !strings.EqualFold(u.Host, r.Host) {
		return errors.New("cross-origin request rejected")
	}
	return nil
}

// RateLimiter slows down password guessing: after a few failures from an IP,
// further attempts are refused for an exponentially growing period.
type RateLimiter struct {
	mu      sync.Mutex
	entries map[string]*rlEntry
	now     func() time.Time
}

type rlEntry struct {
	failures int
	until    time.Time
	last     time.Time
}

// NewRateLimiter creates a limiter.
func NewRateLimiter() *RateLimiter {
	return &RateLimiter{entries: map[string]*rlEntry{}, now: time.Now}
}

// Allow reports whether ip may attempt a login now, and if not, how long to wait.
func (l *RateLimiter) Allow(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[ip]
	if e == nil {
		return true, 0
	}
	if wait := e.until.Sub(l.now()); wait > 0 {
		return false, wait
	}
	return true, 0
}

// Failure records a failed attempt.
func (l *RateLimiter) Failure(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	// Forget old entries to bound memory.
	if len(l.entries) > 1024 {
		for k, e := range l.entries {
			if now.Sub(e.last) > time.Hour {
				delete(l.entries, k)
			}
		}
	}
	e := l.entries[ip]
	if e == nil || now.Sub(e.last) > time.Hour {
		e = &rlEntry{}
		l.entries[ip] = e
	}
	e.failures++
	e.last = now
	if e.failures >= 5 {
		d := time.Second << min(e.failures-5, 9) // 1 s … ~8.5 min
		e.until = now.Add(d)
	}
}

// Success clears the failures of ip.
func (l *RateLimiter) Success(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, ip)
}

// ClientIP returns the remote IP of a request (no proxy headers are trusted).
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
