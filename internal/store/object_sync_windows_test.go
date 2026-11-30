//go:build windows

package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestOpenObjectFileSharingRetryAndCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "object")
	must(t, os.WriteFile(path, []byte("immutable"), 0600))
	name, err := windows.UTF16PtrFromString(path)
	must(t, err)
	lock := func() windows.Handle {
		h, e := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
		must(t, e)
		return h
	}
	h := lock()
	done := make(chan error, 1)
	time.AfterFunc(25*time.Millisecond, func() { done <- windows.CloseHandle(h) })
	f, err := openObjectFile(context.Background(), path)
	closeErr := <-done
	must(t, closeErr)
	must(t, err)
	must(t, f.Close())
	h = lock()
	defer windows.CloseHandle(h)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancel()
	_, err = openObjectFile(ctx, path)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancellation: %v", err)
	}
	_, err = openObjectFile(context.Background(), path)
	if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("bounded retry: %v", err)
	}
}
