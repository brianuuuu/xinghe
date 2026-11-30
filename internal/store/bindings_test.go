package store

import (
	"context"
	"github.com/brianuuuu/xinghe/internal/domain"
	"testing"
	"time"
)

func TestBindingDeletionStoreApprovalAndAudit(t *testing.T) {
	work := t.TempDir()
	db := p04DB(t)
	ctx := context.Background()
	_, err := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateProjectBinding, ProjectBinding: &domain.ProjectBinding{ProjectID: "P-inbox", LocalWorkdir: work, CanonicalWorkdir: work, Version: 1, UpdatedAt: time.Now().UTC()}})
	})
	must(t, err)
	valid := domain.ProjectBindingDeletion{ProjectID: "P-inbox", ExpectedVersion: 1, Reason: "批准解绑", Approval: domain.BindingDeleteApproval{Operation: "delete_binding", ProjectID: "P-inbox", Version: 1, Confirmed: true}}
	mutations := []func(*domain.ProjectBindingDeletion){func(d *domain.ProjectBindingDeletion) { d.Approval = domain.BindingDeleteApproval{} }, func(d *domain.ProjectBindingDeletion) { d.Approval.Confirmed = false }, func(d *domain.ProjectBindingDeletion) { d.Approval.Operation = "drop" }, func(d *domain.ProjectBindingDeletion) { d.Approval.ProjectID = "other" }, func(d *domain.ProjectBindingDeletion) { d.Approval.Version = 9 }, func(d *domain.ProjectBindingDeletion) { d.Reason = " \n" }}
	for _, mutate := range mutations {
		d := valid
		mutate(&d)
		_, err = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
			return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessDeleteProjectBinding, ProjectBindingDeletion: &d})
		})
		codeIs(t, err, domain.ErrDeletionApprovalRequired)
		wantScalar(t, db, "SELECT count(*) FROM project_bindings", "1")
	}
	_, err = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessDeleteProjectBinding})
	})
	codeIs(t, err, domain.ErrDeletionApprovalRequired)
	stale := valid
	stale.ExpectedVersion = 2
	stale.Approval.Version = 2
	_, err = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessDeleteProjectBinding, ProjectBindingDeletion: &stale})
	})
	codeIs(t, err, domain.ErrVersionConflict)
	_, err = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		change := testChange("delete-approved")
		change.Reason = valid.Reason
		if e := r.AppendChange(change); e != nil {
			return e
		}
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessDeleteProjectBinding, ProjectBindingDeletion: &valid})
	})
	must(t, err)
	wantScalar(t, db, "SELECT count(*) FROM project_bindings", "0")
	wantScalar(t, db, "SELECT reason FROM changes WHERE id='delete-approved'", valid.Reason)
	must(t, db.View(ctx, func(r ReadRepository) error {
		b, e := r.ProjectBinding("P-inbox")
		if b != nil {
			t.Fatal(b)
		}
		return e
	}))
}
func TestBindingStoreCannotBypassRunGate(t *testing.T) {
	db := p04DB(t)
	fenceFixture(t, db)
	for _, state := range []domain.RunState{domain.RunRunning, domain.RunUnknown} {
		_, err := db.Transact(context.Background(), domain.CommandContext{}, func(r TxRepository) error {
			run, e := r.Run("RUN")
			if e != nil {
				return e
			}
			run.State = state
			return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
		})
		must(t, err)
		d := domain.ProjectBindingDeletion{ProjectID: "P-inbox", ExpectedVersion: 1, Reason: "批准", Approval: domain.BindingDeleteApproval{Operation: "delete_binding", ProjectID: "P-inbox", Version: 1, Confirmed: true}}
		_, err = db.Transact(context.Background(), domain.CommandContext{}, func(r TxRepository) error {
			return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessDeleteProjectBinding, ProjectBindingDeletion: &d})
		})
		codeIs(t, err, domain.ErrInvalidTransition)
		wantScalar(t, db, "SELECT count(*) FROM project_bindings", "1")
	}
}
