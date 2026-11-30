//go:build !windows

package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

func openObjectFile(ctx context.Context, path string) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.Open(path)
}

// link atomically publishes without replacing an existing object. The caller
// removes only its own temporary link after syncing the directory entry.
func placeObject(source, target string) error {
	if err := os.Link(source, target); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(target))
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
