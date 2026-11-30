package store

import "github.com/brianuuuu/xinghe/internal/domain"

// Called only inside the writer's BEGIN IMMEDIATE transaction.
func (r *repository) mutateWorkdirLock(m domain.RuntimeMutation) error {
	v := m.WorkdirLock
	if v.CanonicalWorkdir == "" || v.Epoch <= 0 || v.ServiceGeneration <= 0 {
		return problem(domain.ErrInvalidRequest, "invalid workdir lock")
	}
	if v.RunID != "" && v.ReleasedAt == nil {
		rows, err := r.q.QueryContext(r.ctx, "SELECT canonical_workdir, run_id, epoch, service_generation FROM workdir_locks WHERE run_id IS NOT NULL AND released_at IS NULL")
		if err != nil {
			return readError(err)
		}
		defer rows.Close()
		for rows.Next() {
			var p string
			var id domain.RunID
			var epoch, gen int64
			if err := rows.Scan(&p, &id, &epoch, &gen); err != nil {
				return readError(err)
			}
			if backupPathsOverlap(p, v.CanonicalWorkdir) && (id != v.RunID || epoch != v.Epoch || gen != v.ServiceGeneration) {
				return problem(domain.ErrWorkdirLocked, "overlapping workdir is occupied")
			}
		}
		if err := rows.Err(); err != nil {
			return readError(err)
		}
		rows.Close()
	} else if v.RunID == "" && v.ReleasedAt != nil {
		var old domain.WorkdirLock
		if err := r.load(workdirLockRecord(&old), v.CanonicalWorkdir); err != nil {
			return err
		}
		if m.ExpectedLockRunID == "" || old.RunID != m.ExpectedLockRunID || old.Epoch != v.Epoch || old.ServiceGeneration != v.ServiceGeneration || old.ReleasedAt != nil {
			return problem(domain.ErrWorkdirLocked, "workdir lock owner or fence changed")
		}
		run, err := r.Run(old.RunID)
		if err != nil {
			return err
		}
		if run.State != domain.RunExited && run.State != domain.RunFailed {
			return problem(domain.ErrWorkdirLocked, "workdir owner has not confirmed termination")
		}
		v.AcquiredAt = old.AcquiredAt
	} else {
		return problem(domain.ErrInvalidRequest, "invalid lock transition")
	}
	return r.save(workdirLockRecord(v), true)
}
