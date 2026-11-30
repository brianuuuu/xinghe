package docflow

import (
	"context"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func (s *Service) verifyObjects(ctx context.Context, refs []domain.FixedRef, artifacts []domain.ArtifactRef) error {
	objects := make([]domain.ObjectRef, 0, len(refs)+len(artifacts))
	for _, ref := range refs {
		if ref.ObjectHash != "" {
			objects = append(objects, domain.ObjectRef{SHA256: ref.ObjectHash})
		}
	}
	for _, artifact := range artifacts {
		objects = append(objects, artifact.Object)
	}
	for _, obj := range objects {
		if s.objects == nil {
			return invalid("object store required")
		}
		f, err := s.objects.OpenVerified(ctx, obj)
		if err != nil {
			return err
		}
		if err = f.Close(); err != nil {
			return err
		}
	}
	return nil
}

func authorize(r store.ReadRepository, cmd domain.CommandContext) error {
	if cmd.PrincipalID == "" {
		return invalid("principal required")
	}
	if cmd.Permissions.SessionID != "" {
		_, err := r.Authority(domain.AuthorityQuery{PrincipalID: cmd.PrincipalID, SessionID: cmd.Permissions.SessionID})
		return err
	}
	return nil
}
func expected(cmd domain.CommandContext, kind domain.DocType, id string, version int64) (domain.CommandContext, error) {
	if version < 1 {
		return cmd, &domain.AppError{Code: domain.ErrPreconditionRequired, Message: "expected revision required"}
	}
	cmd.ExpectedVersions = append(append([]domain.VersionExpectation(nil), cmd.ExpectedVersions...), domain.VersionExpectation{DocType: kind, DocID: id, CurrentRevision: version})
	return cmd, nil
}
func idleProject(r store.ReadRepository, id domain.ProjectID) error {
	open, err := r.ProjectHasOpenRuns(id)
	if err != nil {
		return err
	}
	if open {
		return &domain.AppError{Code: domain.ErrInvalidTransition, Message: "project has active or unknown runs"}
	}
	return nil
}
func projectHead(r store.ReadRepository, id domain.ProjectID) (domain.Project, error) {
	if id == "" {
		return domain.Project{}, invalid("project ID required")
	}
	p, err := r.List(domain.ListQuery{Kind: domain.ListProjects, ProjectID: id, Limit: 1})
	if err != nil {
		return domain.Project{}, err
	}
	if len(p.Projects) != 1 {
		return domain.Project{}, &domain.AppError{Code: domain.ErrNotFound, Message: "project not found"}
	}
	return p.Projects[0], nil
}
func activeProject(r store.ReadRepository, id domain.ProjectID) error {
	p, err := projectHead(r, id)
	if err != nil {
		return err
	}
	if p.Archived {
		return &domain.AppError{Code: domain.ErrInvalidTransition, Message: "project archived"}
	}
	return nil
}
func readContent(r store.ReadRepository, id domain.RevisionID) (domain.Revision, error) {
	v, err := r.Revision(id)
	if err != nil {
		return v, err
	}
	return v, verifyRevision(v)
}

// publishDocument is shared by the five typed business entry points. The
// callback sets the new head before rendering and persists through the union.
func publishDocument(r store.TxRepository, cmd domain.CommandContext, kind domain.DocType, id string, number int64, parent domain.RevisionID, reason string, prepare func(domain.RevisionID, time.Time) domain.RevisionContent, mutation func() domain.BusinessMutation) error {
	rid, err := newID("REV-")
	if err != nil {
		return err
	}
	cid, err := newID("CH-")
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	v := domain.Revision{ID: domain.RevisionID(rid), DocType: kind, DocID: id, RevNum: number, SpecRevision: 1, ParentRevisionID: parent, ChangeID: domain.ChangeID(cid), CreatedAt: now}
	v.Structured = prepare(v.ID, now)
	v.RawMarkdown, err = RenderRevision(v)
	if err != nil {
		return err
	}
	v.ContentSHA256 = hash(v.RawMarkdown)
	c := domain.Change{ID: v.ChangeID, PrincipalID: cmd.PrincipalID, Action: "publish_" + string(kind), EntityType: kind, EntityID: id, AfterRefs: []domain.FixedRef{{RevisionID: v.ID}}, Reason: reason, RequestSHA256: cmd.RequestSHA256, CreatedAt: now}
	if parent != "" {
		c.BeforeRefs = []domain.FixedRef{{RevisionID: parent}}
	}
	if err = r.AppendChange(c); err != nil {
		return err
	}
	if err = r.AppendRevision(v); err != nil {
		return err
	}
	if err = r.ApplyBusiness(mutation()); err != nil {
		return err
	}
	for _, topic := range []domain.OutboxTopic{domain.OutboxTopicExportRevision, domain.OutboxTopicSSEBroadcast} {
		if err = r.AppendOutbox(domain.OutboxEvent{CauseID: cid + "/" + string(topic) + "/" + id, Topic: topic, EventType: string(kind) + ".updated", AggregateType: string(kind), AggregateID: id, Payload: domain.OutboxPayload{ChangeID: v.ChangeID, RevisionID: v.ID, Revision: number}, CreatedAt: now}); err != nil {
			return err
		}
	}
	return nil
}
