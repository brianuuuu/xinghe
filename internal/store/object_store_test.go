package store

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func TestObjectVerifiedPublication(t *testing.T) {
	dir := t.TempDir()
	s, err := NewObjectStore(dir)
	must(t, err)
	ctx := context.Background()
	raw := "原字节\r\nhello\n"
	ref, err := s.PutVerified(ctx, strings.NewReader(raw), domain.ObjectExpectation{SHA256: digest(raw), Size: int64(len(raw)), MediaType: "text/plain"})
	must(t, err)
	path := filepath.Join(dir, "objects", ref.SHA256)
	before, err := os.Stat(path)
	must(t, err)
	f, err := s.OpenVerified(ctx, ref)
	must(t, err)
	b, err := io.ReadAll(f)
	must(t, err)
	must(t, f.Close())
	if string(b) != raw {
		t.Fatal(string(b))
	}
	again, err := s.PutVerified(ctx, strings.NewReader(raw), domain.ObjectExpectation{})
	must(t, err)
	after, err := os.Stat(path)
	must(t, err)
	if again.SHA256 != ref.SHA256 || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("duplicate replaced immutable object")
	}
	files, err := os.ReadDir(filepath.Dir(path))
	must(t, err)
	if len(files) != 1 {
		t.Fatal(files)
	}
	// A pre-existing corrupt object must never be repaired by overwriting it.
	must(t, os.WriteFile(path, []byte("corrupted"), 0600))
	_, err = s.OpenVerified(ctx, ref)
	codeIs(t, err, domain.ErrIntegrityError)
	_, err = s.PutVerified(ctx, strings.NewReader(raw), domain.ObjectExpectation{})
	codeIs(t, err, domain.ErrIntegrityError)
	got, err := os.ReadFile(path)
	must(t, err)
	if string(got) != "corrupted" {
		t.Fatal("corrupt existing object overwritten")
	}
	files, err = os.ReadDir(filepath.Dir(path))
	must(t, err)
	if len(files) != 1 {
		t.Fatal("temporary file leak")
	}
}
func TestObjectFailuresAndConcurrentPut(t *testing.T) {
	dir := t.TempDir()
	s, err := NewObjectStore(dir)
	must(t, err)
	ctx := context.Background()
	for _, e := range []domain.ObjectExpectation{{SHA256: digest("different")}, {Size: 99}} {
		_, err = s.PutVerified(ctx, strings.NewReader("hello"), e)
		codeIs(t, err, domain.ErrIntegrityError)
	}
	files, err := os.ReadDir(filepath.Join(dir, "objects"))
	must(t, err)
	if len(files) != 0 {
		t.Fatal(files)
	}
	_, err = s.OpenVerified(ctx, domain.ObjectRef{SHA256: digest("absent")})
	codeIs(t, err, domain.ErrObjectMissing)
	_, err = s.OpenVerified(ctx, domain.ObjectRef{SHA256: "../outside"})
	codeIs(t, err, domain.ErrInvalidRequest)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = s.PutVerified(cancelled, strings.NewReader("hello"), domain.ObjectExpectation{})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() { _, e := s.PutVerified(ctx, strings.NewReader("same"), domain.ObjectExpectation{}); errs <- e })
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		must(t, e)
	}
	_, err = s.OpenVerified(ctx, domain.ObjectRef{SHA256: digest("same"), Size: 99})
	codeIs(t, err, domain.ErrIntegrityError)
	// Verification distinguishes an empty object from a missing one.
	ref, err := s.PutVerified(ctx, strings.NewReader(""), domain.ObjectExpectation{SHA256: digest("")})
	must(t, err)
	f, err := s.OpenVerified(ctx, ref)
	must(t, err)
	must(t, f.Close())
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("source failed") }
func TestObjectSourceFailureCleansOnlyTemporary(t *testing.T) {
	dir := t.TempDir()
	s, err := NewObjectStore(dir)
	must(t, err)
	_, err = s.PutVerified(context.Background(), failingReader{}, domain.ObjectExpectation{})
	if err == nil {
		t.Fatal("accepted source failure")
	}
	files, err := os.ReadDir(filepath.Join(dir, "objects"))
	must(t, err)
	if len(files) != 0 {
		t.Fatal(files)
	}
}
