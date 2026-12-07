// Package fsutil contains small, careful file helpers (atomic writes).
package fsutil

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
)

// Owner describes the desired ownership of a written file. Empty fields keep
// the default (the writing process' uid/gid).
type Owner struct {
	User  string
	Group string
}

// WriteFileAtomic writes data to a temporary file in the same directory,
// fsyncs it, sets mode/owner and renames it over path. For FAT file systems
// (no permissions) use WriteFileAtomicBestEffortOwner instead.
func WriteFileAtomic(path string, data []byte, mode os.FileMode, owner Owner) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() { _ = os.Remove(tmp) }

	if _, err := f.Write(data); err != nil {
		f.Close()
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		cleanup()
		return err
	}
	if err := Chown(tmp, owner); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		cleanup()
		return err
	}
	SyncDir(dir)
	return nil
}

// WriteFileAtomicBestEffortOwner is like WriteFileAtomic but tolerates chmod
// and chown failures (for FAT file systems).
func WriteFileAtomicBestEffortOwner(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	_ = f.Sync()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	SyncDir(dir)
	return nil
}

// SyncDir fsyncs a directory so a rename is durable. Errors are ignored.
func SyncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// Chown applies owner to path. Unknown users/groups are an error; an empty
// Owner is a no-op. When not running as root, ownership changes are skipped
// (dev/test environments).
func Chown(path string, owner Owner) error {
	if owner.User == "" && owner.Group == "" {
		return nil
	}
	if os.Geteuid() != 0 {
		return nil
	}
	uid, gid := -1, -1
	if owner.User != "" {
		u, err := user.Lookup(owner.User)
		if err != nil {
			return fmt.Errorf("lookup user %q: %w", owner.User, err)
		}
		uid, _ = strconv.Atoi(u.Uid)
	}
	if owner.Group != "" {
		g, err := user.LookupGroup(owner.Group)
		if err != nil {
			return fmt.Errorf("lookup group %q: %w", owner.Group, err)
		}
		gid, _ = strconv.Atoi(g.Gid)
	}
	return os.Chown(path, uid, gid)
}

// ReadFileIfExists returns (nil, nil) when the file does not exist.
func ReadFileIfExists(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// CopyFile copies src to dst atomically with the given mode/owner.
func CopyFile(src, dst string, mode os.FileMode, owner Owner) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return WriteFileAtomic(dst, b, mode, owner)
}
