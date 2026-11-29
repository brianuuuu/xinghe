package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// InstanceLock holds an OS lock, independent of the lock file's existence.
type InstanceLock struct {
	mu   sync.Mutex
	file *os.File
}

func acquireInstanceLock(dataDir string) (*InstanceLock, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, unavailable("data directory is empty", nil)
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, unavailable("create data directory", err)
	}
	f, err := os.OpenFile(filepath.Join(dataDir, "xinghe.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, unavailable("open instance lock", err)
	}
	if err := lockFile(f); err != nil {
		return nil, unavailable("data directory is locked or unavailable", errors.Join(err, f.Close()))
	}
	return &InstanceLock{file: f}, nil
}

// Release never removes the file: unlinking would allow locks on different inodes.
func (l *InstanceLock) Release() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	err := errors.Join(unlockFile(l.file), l.file.Close())
	l.file = nil
	return err
}
