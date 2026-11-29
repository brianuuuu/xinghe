//go:build windows

package store

import "golang.org/x/sys/windows"

// MoveFileEx without REPLACE_EXISTING publishes exclusively. WRITE_THROUGH
// waits for the move to reach disk; file bytes were FlushFileBuffers'd by Sync.
func placeObject(source, target string) error {
	s, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(s, t, windows.MOVEFILE_WRITE_THROUGH)
}
