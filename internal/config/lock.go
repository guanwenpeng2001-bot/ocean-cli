package config

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// FileLock provides cross-process exclusive locking under ~/.ocean-cli/locks/
// to prevent single-use refresh_token races and concurrent writes to the same advertiser.
type FileLock struct {
	path string
	f    *os.File
}

// AcquireLock creates an exclusive lockfile using O_CREATE|O_EXCL with stale-lock recovery.
func AcquireLock(name string, timeout time.Duration) (*FileLock, error) {
	dir, err := LocksDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(dir, name+".lock")
	deadline := time.Now().Add(timeout)

	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = fmt.Fprintf(f, "pid=%d\ntime=%s\n", os.Getpid(), time.Now().Format(time.RFC3339))
			return &FileLock{path: lockPath, f: f}, nil
		}
		// Stale lock recovery (> 2 minutes old)
		if st, statErr := os.Stat(lockPath); statErr == nil {
			if time.Since(st.ModTime()) > 2*time.Minute {
				_ = os.Remove(lockPath)
				continue
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out waiting for lock %s after %s", name, timeout)
		}
		time.Sleep(60 * time.Millisecond)
	}
}

func (l *FileLock) Release() {
	if l == nil {
		return
	}
	if l.f != nil {
		_ = l.f.Close()
	}
	_ = os.Remove(l.path)
}
