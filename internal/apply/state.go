package apply

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"mediamtx-os/internal/fsutil"
)

// GroupState records the last applied values of a group (as a hash).
type GroupState struct {
	Hash string `json:"hash"`
	// Active is true when the applied values asked for something (a profile
	// was written, SSH enabled, ...), so clearing them must undo it.
	Active bool `json:"active"`
}

// State is persisted in /var/lib/mediamtx-os/state.json. It never contains
// secrets, only hashes.
type State struct {
	Version     int                   `json:"version"`
	FileSHA256  string                `json:"fileSha256"`
	Groups      map[string]GroupState `json:"groups"`
	Seeded      bool                  `json:"seeded"`
	SeedProfile string                `json:"seedProfile,omitempty"`
	AppliedAt   time.Time             `json:"appliedAt"`
}

// NewState returns an empty state.
func NewState() *State {
	return &State{Version: 1, Groups: map[string]GroupState{}}
}

// LoadState reads the state; a missing file yields an empty state.
func LoadState(path string) (*State, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return NewState(), nil
	}
	if err != nil {
		return nil, err
	}
	st := NewState()
	if err := json.Unmarshal(b, st); err != nil {
		return nil, err
	}
	if st.Groups == nil {
		st.Groups = map[string]GroupState{}
	}
	return st, nil
}

// Save writes the state atomically.
func (s *State) Save(path string) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, append(b, '\n'), 0o600, fsutil.Owner{})
}
