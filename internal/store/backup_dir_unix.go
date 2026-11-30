//go:build !windows

package store

import (
	"os"
	"path/filepath"
)

func makePrivateBackupDir(path string) error { return os.Mkdir(path, 0700) }

func resolveBackupExisting(path string) (string, error) { return filepath.EvalSymlinks(path) }
