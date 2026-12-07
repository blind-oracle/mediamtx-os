package mtxconf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"mediamtx-os/internal/execx"
	"mediamtx-os/internal/fsutil"
)

// minReloadSpacing is just above MediaMTX's config watcher debounce (1 s):
// a second write inside that window is silently ignored by MediaMTX.
const minReloadSpacing = 1100 * time.Millisecond

// Writer safely updates mediamtx.yml.
//
// MediaMTX exits when a hot reload hits an invalid file, so every write is
// validated with `mediamtx --validate-conf` first, installed by atomic rename,
// and copied to a last-good file that mtx-precheck can restore.
type Writer struct {
	Path     string // /etc/mediamtx/mediamtx.yml
	LastGood string // /var/lib/mediamtx-os/mediamtx.yml.last-good
	Default  string // /usr/share/mediamtx-os/mediamtx.yml.default
	Binary   string // mediamtx binary for --validate-conf; empty skips validation
	Owner    fsutil.Owner
	Run      execx.Runner

	mu        sync.Mutex
	lastWrite time.Time
}

// VerifyFunc checks that a running MediaMTX picked up doc. It returns
// ErrNotRunning when MediaMTX cannot be reached (then no verification is done).
type VerifyFunc func(ctx context.Context, doc *Doc) error

// ErrNotRunning is returned by VerifyFunc when MediaMTX is not reachable.
var ErrNotRunning = errors.New("mediamtx is not running")

// Load reads and parses the current file.
func (w *Writer) Load() (*Doc, error) {
	b, err := os.ReadFile(w.Path)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Update applies fn to the current document and installs the result.
func (w *Writer) Update(ctx context.Context, fn func(*Doc) error, verify VerifyFunc) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	cur, err := os.ReadFile(w.Path)
	if err != nil {
		return err
	}
	doc, err := Parse(cur)
	if err != nil {
		return err
	}
	if err := fn(doc); err != nil {
		return err
	}
	next, err := doc.Bytes()
	if err != nil {
		return err
	}
	if bytes.Equal(cur, next) {
		return nil
	}
	if err := w.install(ctx, next); err != nil {
		return err
	}
	if verify != nil {
		if err := w.verify(ctx, doc, next, verify); err != nil {
			return err
		}
	}
	return w.saveLastGood(next)
}

// install validates content and atomically replaces the live file.
func (w *Writer) install(ctx context.Context, content []byte) error {
	dir := filepath.Dir(w.Path)
	tmp, err := os.CreateTemp(dir, ".mediamtx.yml.validate-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := w.Validate(ctx, tmpPath); err != nil {
		return err
	}
	if wait := minReloadSpacing - time.Since(w.lastWrite); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := fsutil.WriteFileAtomic(w.Path, content, 0o640, w.Owner); err != nil {
		return err
	}
	w.lastWrite = time.Now()
	return nil
}

// Validate runs `mediamtx --validate-conf path`.
func (w *Writer) Validate(ctx context.Context, path string) error {
	if w.Binary == "" {
		return nil
	}
	if _, err := os.Stat(w.Binary); err != nil {
		return nil // dev environment without mediamtx: skip
	}
	out, err := w.Run.Run(ctx, nil, w.Binary, "--validate-conf", path)
	if err != nil {
		return fmt.Errorf("MediaMTX rejected the configuration: %v %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// verify waits for MediaMTX to report the new settings. If it does not (a
// missed reload), the file is touched once more.
func (w *Writer) verify(ctx context.Context, doc *Doc, content []byte, verify VerifyFunc) error {
	deadline := time.Now().Add(6 * time.Second)
	retouched := false
	for {
		err := verify(ctx, doc)
		if err == nil || errors.Is(err, ErrNotRunning) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("MediaMTX did not apply the new settings: %w", err)
		}
		if !retouched && time.Since(w.lastWrite) > 2*time.Second {
			retouched = true
			if err := w.install(ctx, content); err != nil {
				return err
			}
		}
		select {
		case <-time.After(300 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (w *Writer) saveLastGood(content []byte) error {
	if w.LastGood == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(w.LastGood), 0o700); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(w.LastGood, content, 0o600, fsutil.Owner{})
}

// SaveLastGood records the current live file as known-good. It does not
// take the writer lock.
func (w *Writer) SaveLastGood() error {
	b, err := os.ReadFile(w.Path)
	if err != nil {
		return err
	}
	return w.saveLastGood(b)
}

// Precheck makes sure the live file is valid before MediaMTX starts. It
// restores the last-good copy, then the shipped default, if needed. It
// returns a description of what it did ("" if nothing).
func (w *Writer) Precheck(ctx context.Context) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, err := os.Stat(w.Path); err == nil {
		if verr := w.Validate(ctx, w.Path); verr == nil {
			if _, err := os.Stat(w.LastGood); errors.Is(err, os.ErrNotExist) {
				_ = w.SaveLastGood()
			}
			return "", nil
		} else {
			// Keep the broken file for inspection.
			_ = fsutil.CopyFile(w.Path, w.Path+".broken", 0o640, w.Owner)
		}
	}
	for _, candidate := range []string{w.LastGood, w.Default} {
		if candidate == "" {
			continue
		}
		if _, err := os.Stat(candidate); err != nil {
			continue
		}
		if err := w.Validate(ctx, candidate); err != nil {
			continue
		}
		if err := fsutil.CopyFile(candidate, w.Path, 0o640, w.Owner); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s was invalid or missing; restored %s (broken copy kept as %s.broken)", w.Path, candidate, w.Path), nil
	}
	return "", fmt.Errorf("%s is invalid and no valid backup exists", w.Path)
}
