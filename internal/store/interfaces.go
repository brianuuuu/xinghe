package store

import (
	"context"
	"io"

	"github.com/brianuuuu/xinghe/internal/domain"
)

// TxStore owns transaction lifetime. Callbacks run synchronously, must not retain
// repositories or perform filesystem/network/CLI work, and must not nest writes.
type TxStore interface {
	View(context.Context, func(ReadRepository) error) error
	Transact(context.Context, domain.CommandContext, func(TxRepository) error) (domain.CommitResult, error)
}
type ReadRepository interface {
	Task(domain.TaskID) (domain.Task, error)
	Revision(domain.RevisionID) (domain.Revision, error)
	Submission(domain.SubmissionID) (domain.Submission, error)
	Run(domain.RunID) (domain.Run, error)
	Authority(domain.AuthorityQuery) (domain.AuthoritySnapshot, error)
	List(domain.ListQuery) (domain.Page, error)
}
type TxRepository interface {
	ReadRepository
	CheckFence(domain.Fence) error
	AppendRevision(domain.Revision) error
	AppendSubmission(domain.Submission) error
	ApplyBusiness(domain.BusinessMutation) error
	ApplyRuntime(domain.RuntimeMutation) error
	AppendChange(domain.Change) error
	AppendOutbox(domain.OutboxEvent) error
}
type ObjectStore interface {
	PutVerified(context.Context, io.Reader, domain.ObjectExpectation) (domain.ObjectRef, error)
	OpenVerified(context.Context, domain.ObjectRef) (io.ReadCloser, error)
}
type OutboxStore interface {
	ReadAfter(context.Context, domain.Consumer, int64, int) ([]domain.OutboxEvent, error)
	Ack(context.Context, domain.Consumer, int64, int64) error
}

var _ TxStore = (*DB)(nil)
var _ OutboxStore = (*DB)(nil)
