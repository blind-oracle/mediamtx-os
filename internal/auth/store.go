package auth

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"mediamtx-os/internal/fsutil"
)

// Admin is the stored administrator credential.
type Admin struct {
	// Hash is the argon2id PHC hash of the admin password.
	Hash string `json:"hash"`
	// Epoch increments on every password change; sessions carry it, so a
	// change logs out every existing session.
	Epoch     int64     `json:"epoch"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Store reads and writes the admin credential file
// (/etc/mediamtx-os/admin.json, 0640 root:mtxweb).
type Store struct {
	Path  string
	Owner fsutil.Owner
}

// ErrNoAdmin means no admin password has been set yet.
var ErrNoAdmin = errors.New("no admin password set")

// ErrAdminExists is returned by Create when a password already exists.
var ErrAdminExists = errors.New("an admin password is already set")

// Load returns the stored credential or ErrNoAdmin.
func (s *Store) Load() (*Admin, error) {
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoAdmin
	}
	if err != nil {
		return nil, err
	}
	var a Admin
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, err
	}
	if a.Hash == "" {
		return nil, ErrNoAdmin
	}
	return &a, nil
}

// Exists reports whether an admin password is set.
func (s *Store) Exists() bool {
	_, err := s.Load()
	return err == nil
}

// Set stores a new password hash, incrementing the epoch.
func (s *Store) Set(hash string) (*Admin, error) {
	a := &Admin{Hash: hash, UpdatedAt: time.Now().UTC()}
	if prev, err := s.Load(); err == nil {
		a.Epoch = prev.Epoch + 1
	}
	return a, s.write(a)
}

// Create stores the first password; it fails with ErrAdminExists if one is
// already set (protects the first-run setup page against races).
func (s *Store) Create(hash string) (*Admin, error) {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o750); err != nil {
		return nil, err
	}
	lock := s.Path + ".create"
	f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, ErrAdminExists
		}
		return nil, err
	}
	f.Close()
	defer os.Remove(lock)
	if s.Exists() {
		return nil, ErrAdminExists
	}
	return s.Set(hash)
}

func (s *Store) write(a *Admin) error {
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o750); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(s.Path, append(b, '\n'), 0o640, s.Owner)
}
