//go:build windows

package store

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// Racing no-replace MoveFileEx calls briefly hold sharing-incompatible handles
// on the winning object. Retry only sharing/lock violations, with cancellation
// and a short bound; missing/corrupt objects still fail without retries.
func openObjectFile(ctx context.Context, path string) (*os.File, error) {
	deadline := time.Now().Add(250 * time.Millisecond)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, err := os.Open(path)
		if err == nil || (!errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_LOCK_VIOLATION)) || !time.Now().Before(deadline) {
			return f, err
		}
		timer := time.NewTimer(5 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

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
