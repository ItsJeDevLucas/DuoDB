package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrLocked means another process already has the data folder open.
var ErrLocked = errors.New("storage: the data folder is in use by another DuoDB process")

const lockName = "LOCK"

// lockDir takes an exclusive lock on dir/LOCK. The operating system drops the
// lock when the process exits, so a crash never leaves a stale lock behind.
func lockDir(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("%w (%s)", ErrLocked, dir)
	}
	return f, nil
}
