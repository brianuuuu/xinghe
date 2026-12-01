package store

import (
	"context"
	"encoding/json"
	"github.com/brianuuuu/xinghe/internal/domain"
	"strings"
)

func (m *ExportManager) RequestFullExport(ctx context.Context, cmd domain.CommandContext, project, reason string) (FullExportJob, error) {
	job := FullExportJob{JobID: backupJobID("EXPORT"), Status: "queued", Errors: []domain.ErrorCode{}}
	if strings.TrimSpace(reason) == "" || project != "" && !backupIDValid(project) {
		return job, problem(domain.ErrInvalidRequest, "reason and valid project required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return job, problem(domain.ErrNotReady, "export manager closed")
	}
	body, replay, e := m.db.reserveJobCommand(ctx, cmd, job.JobID, "full_export_queued", job, false)
	if e != nil {
		return job, e
	}
	if replay {
		e = json.Unmarshal(body, &job)
		return job, e
	}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		_, _ = m.CreateFullExport(context.Background(), job.JobID, string(cmd.PrincipalID), project, reason)
	}()
	return job, nil
}
