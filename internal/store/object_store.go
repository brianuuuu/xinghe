package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/brianuuuu/xinghe/internal/domain"
)

// FileObjects owns only content-addressed files under dataDir/objects.
type FileObjects struct{ root string }

var _ ObjectStore = (*FileObjects)(nil)

func NewObjectStore(dataDir string) (*FileObjects, error) {
	if dataDir == "" {
		return nil, problem(domain.ErrInvalidRequest, "data directory is required")
	}
	root, err := filepath.Abs(filepath.Join(dataDir, "objects"))
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, unavailable("create objects directory", err)
	}
	return &FileObjects{root: root}, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
func (s *FileObjects) PutVerified(ctx context.Context, r io.Reader, e domain.ObjectExpectation) (ref domain.ObjectRef, err error) {
	if e.Size < 0 || r == nil {
		return ref, problem(domain.ErrInvalidRequest, "invalid object expectation")
	}
	if e.SHA256 != "" {
		if err = domain.ValidateSHA256Hex(e.SHA256); err != nil {
			return
		}
	}
	if err = ctx.Err(); err != nil {
		return
	}
	f, err := os.CreateTemp(s.root, ".object-*")
	if err != nil {
		return ref, unavailable("create object temporary file", err)
	}
	name := f.Name()
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
		if e := os.Remove(name); e != nil && !errors.Is(e, os.ErrNotExist) {
			err = errors.Join(err, unavailable("clean own object temporary file", e))
		}
		if err != nil {
			ref = domain.ObjectRef{}
		}
	}()
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(f, h), contextReader{ctx, r})
	if err != nil {
		return ref, unavailable("write object", err)
	}
	hash := fmt.Sprintf("%x", h.Sum(nil))
	if (e.Size > 0 && e.Size != size) || (e.SHA256 != "" && e.SHA256 != hash) {
		return ref, integrity("object expectation mismatch", nil)
	}
	if err = f.Sync(); err != nil {
		return ref, unavailable("sync object", err)
	}
	err = f.Close()
	closed = true
	if err != nil {
		return ref, unavailable("close object", err)
	}
	ref = domain.ObjectRef{SHA256: hash, Size: size, MediaType: e.MediaType}
	if err = ctx.Err(); err != nil {
		return
	}
	target := filepath.Join(s.root, hash)
	// Never use replacing rename: a racing writer must verify the winner's bytes.
	if err = placeObject(name, target); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return ref, unavailable("place immutable object", err)
		}
	}
	verified, verifyErr := s.open(ctx, ref, true)
	if verifyErr != nil {
		return ref, verifyErr
	}
	if err = verified.Close(); err != nil {
		return ref, unavailable("close verified object", err)
	}
	return ref, nil
}
func (s *FileObjects) OpenVerified(ctx context.Context, ref domain.ObjectRef) (io.ReadCloser, error) {
	return s.open(ctx, ref, ref.Size > 0)
}
func (s *FileObjects) open(ctx context.Context, ref domain.ObjectRef, exactSize bool) (io.ReadCloser, error) {
	if err := domain.ValidateSHA256Hex(ref.SHA256); err != nil {
		return nil, err
	}
	if ref.Size < 0 {
		return nil, problem(domain.ErrInvalidRequest, "negative object size")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path := filepath.Join(s.root, ref.SHA256)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, problem(domain.ErrObjectMissing, "object is missing")
	}
	if err != nil {
		return nil, unavailable("inspect object", err)
	}
	if !info.Mode().IsRegular() {
		return nil, integrity("object is not a regular file", nil)
	}
	f, err := openObjectFile(ctx, path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, problem(domain.ErrObjectMissing, "object is missing")
		}
		return nil, unavailable("open object", err)
	}
	success := false
	defer func() {
		if !success {
			_ = f.Close()
		}
	}()
	h := sha256.New()
	n, err := io.Copy(h, contextReader{ctx, f})
	if err != nil {
		return nil, unavailable("verify object", err)
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != ref.SHA256 || (exactSize && n != ref.Size) {
		return nil, integrity("object bytes are corrupt", nil)
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, unavailable("rewind object", err)
	}
	success = true
	return f, nil
}
