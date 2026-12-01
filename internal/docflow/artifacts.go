package docflow

import (
	"context"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"io"
)

// UploadArtifact persists verified bytes before recording the idempotent receipt.
// A receipt deliberately grants no download authority; a committed reference is required.
func (s *Service) UploadArtifact(ctx context.Context, cmd domain.CommandContext, reader io.Reader, expect domain.ObjectExpectation) (domain.ObjectRef, error) {
	ref, e := s.objects.PutVerified(ctx, reader, expect)
	if e != nil {
		return ref, e
	}
	_, e = s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error { return authorize(r, cmd) })
	return ref, e
}
