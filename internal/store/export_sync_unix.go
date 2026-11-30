//go:build !windows

package store

import (
	"errors"
	"os"
	"path/filepath"
)

func replaceExport(source, target string) error {
	if e := os.Rename(source, target); e != nil {
		return e
	}
	d, e := os.Open(filepath.Dir(target))
	if e != nil {
		return e
	}
	return errors.Join(d.Sync(), d.Close())
}
