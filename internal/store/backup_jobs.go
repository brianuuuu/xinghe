package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/brianuuuu/xinghe/internal/domain"
)

// The accepted response and queued audit commit together. A replay never starts
// a second worker, including after process restart or a lost HTTP response.
func (m *BackupManager) reserveBackupCommand(ctx context.Context, cmd domain.CommandContext, jobID, action string, response any, pending bool) (json.RawMessage, bool, error) {
	if cmd.PrincipalID == "" || cmd.IdempotencyKey == "" {
		return nil, false, problem(domain.ErrPreconditionRequired, "idempotency key is required")
	}
	if err := domain.ValidateSHA256Hex(cmd.RequestSHA256); err != nil {
		return nil, false, err
	}
	body, err := json.Marshal(response)
	if err != nil {
		return nil, false, err
	}
	replay := false
	err = immediate(ctx, m.db, func(c *sql.Conn) error {
		var hash, status string
		var prior sql.NullString
		e := c.QueryRowContext(ctx, "SELECT request_sha256,status,response_json FROM idempotency_records WHERE principal_id=? AND idempotency_key=?", cmd.PrincipalID, cmd.IdempotencyKey).Scan(&hash, &status, &prior)
		if e == nil {
			if hash != cmd.RequestSHA256 {
				return problem(domain.ErrIdempotencyConflict, "key already used for another request")
			}
			if status != "completed" {
				return problem(domain.ErrNotReady, "restore outcome requires inspection; request will not be repeated")
			}
			if !prior.Valid {
				return integrity("missing job response", nil)
			}
			body = []byte(prior.String)
			replay = true
			return nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return readError(e)
		}
		state := "completed"
		var completedAt any = timestamp()
		if pending {
			state = "pending"
			completedAt = nil
		}
		_, e = c.ExecContext(ctx, "INSERT INTO idempotency_records(principal_id,idempotency_key,request_sha256,status,response_status,response_json,created_at,completed_at) VALUES(?,?,?,?,202,?,?,?)", cmd.PrincipalID, cmd.IdempotencyKey, cmd.RequestSHA256, state, string(body), timestamp(), completedAt)
		if e != nil {
			return readError(e)
		}
		var generation int64
		if e = c.QueryRowContext(ctx, "SELECT value FROM system_meta WHERE key='service_generation'").Scan(&generation); e != nil {
			return readError(e)
		}
		details, _ := json.Marshal(map[string]any{"service_generation": generation})
		_, e = c.ExecContext(ctx, "INSERT INTO runtime_audit(id,principal_id,action,subject_id,details_json,created_at) VALUES(?,?,?,?,?,?)", backupJobID("AUD"), cmd.PrincipalID, action, jobID, string(details), timestamp())
		return readError(e)
	})
	return body, replay, err
}
func (m *BackupManager) RequestBackup(ctx context.Context, cmd domain.CommandContext, reason string) (BackupJob, error) {
	job := BackupJob{JobID: backupJobID("BACKUP"), Status: "queued", Errors: []domain.ErrorCode{}}
	if strings.TrimSpace(reason) == "" {
		return job, problem(domain.ErrInvalidRequest, "reason is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return job, problem(domain.ErrNotReady, "backup manager is closing")
	}
	body, replay, err := m.reserveBackupCommand(ctx, cmd, job.JobID, "backup_queued", job, false)
	if err != nil {
		return job, err
	}
	if replay {
		err = json.Unmarshal(body, &job)
		return job, err
	}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		_, _ = m.CreateBackup(context.Background(), job.JobID, string(cmd.PrincipalID), reason)
	}()
	return job, nil
}

type restoreCommandResponse struct {
	Result RestoreResult    `json:"result"`
	Error  domain.ErrorCode `json:"error,omitempty"`
}

func (m *BackupManager) RestoreBackupCommand(ctx context.Context, cmd domain.CommandContext, id, destination string, confirm bool) (RestoreResult, error) {
	result := RestoreResult{JobID: backupJobID("RESTORE"), Status: "running"}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return result, problem(domain.ErrNotReady, "backup manager is closing")
	}
	body, replay, err := m.reserveBackupCommand(ctx, cmd, result.JobID, "restore_queued", restoreCommandResponse{Result: result}, true)
	if err == nil && !replay {
		m.jobs.Add(1)
	}
	m.mu.Unlock()
	if err != nil {
		return result, err
	}
	if replay {
		var saved restoreCommandResponse
		if err = json.Unmarshal(body, &saved); err != nil {
			return result, integrity("invalid restore response", err)
		}
		if saved.Error != "" {
			return saved.Result, problem(saved.Error, "restore failed; artifacts retained")
		}
		return saved.Result, nil
	}
	defer m.jobs.Done()
	result, err = m.restoreBackup(ctx, result.JobID, id, destination, confirm, string(cmd.PrincipalID))
	saved := restoreCommandResponse{Result: result}
	if err != nil {
		saved.Error = backupError(err)
	}
	encoded, _ := json.Marshal(saved)
	status := 202
	if saved.Error != "" {
		status = saved.Error.HTTPStatus()
	}
	// Persistence is independent of a disconnected client. Pending records are
	// deliberately never retried automatically after an interrupted restore.
	persistErr := immediate(context.WithoutCancel(ctx), m.db, func(c *sql.Conn) error {
		_, e := c.ExecContext(context.WithoutCancel(ctx), "UPDATE idempotency_records SET status='completed',response_status=?,response_json=?,completed_at=? WHERE principal_id=? AND idempotency_key=?", status, string(encoded), timestamp(), cmd.PrincipalID, cmd.IdempotencyKey)
		return readError(e)
	})
	return result, errors.Join(err, persistErr)
}
