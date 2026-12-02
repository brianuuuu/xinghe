package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func problem(code domain.ErrorCode, message string) error {
	return &domain.AppError{Code: code, Message: message}
}
func readError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return problem(domain.ErrNotFound, "record not found")
	}
	return unavailable("read record", err)
}
func timestamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (db *DB) View(ctx context.Context, fn func(ReadRepository) error) error {
	tx, err := db.read.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return unavailable("begin snapshot", err)
	}
	defer tx.Rollback()
	r := &readRepository{ctx: ctx, q: tx, active: true, dataDir: db.dataDir}
	defer func() { r.active = false }()
	// Establish the snapshot before invoking user code, even if its first read is delayed.
	var seq int64
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM outbox_events").Scan(&seq); err != nil {
		return readError(err)
	}
	if err = fn(r); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) Transact(ctx context.Context, cmd domain.CommandContext, fn func(TxRepository) error) (domain.CommitResult, error) {
	var result domain.CommitResult
	if cmd.IdempotencyKey != "" {
		if cmd.PrincipalID == "" {
			return result, problem(domain.ErrInvalidRequest, "idempotency requires principal")
		}
		if err := domain.ValidateSHA256Hex(cmd.RequestSHA256); err != nil {
			return result, err
		}
	}
	err := immediate(ctx, db, func(c *sql.Conn) error {
		r := &repository{readRepository: readRepository{ctx: ctx, q: c, active: true, dataDir: db.dataDir}, c: c}
		defer func() { r.active = false }()
		if cmd.IdempotencyKey != "" {
			var hash, status string
			var response sql.NullString
			err := c.QueryRowContext(ctx, "SELECT request_sha256,status,response_json FROM idempotency_records WHERE principal_id=? AND idempotency_key=?", cmd.PrincipalID, cmd.IdempotencyKey).Scan(&hash, &status, &response)
			if err == nil {
				if hash != cmd.RequestSHA256 {
					return problem(domain.ErrIdempotencyConflict, "key already used for another request")
				}
				if status != "completed" {
					return problem(domain.ErrIdempotencyConflict, "request is pending")
				}
				if !response.Valid {
					return integrity("missing committed response", nil)
				}
				if err = json.Unmarshal([]byte(response.String), &result); err != nil {
					return integrity("invalid committed response", err)
				}
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return readError(err)
			}
			if _, err = c.ExecContext(ctx, "INSERT INTO idempotency_records(principal_id,idempotency_key,request_sha256,status,created_at) VALUES(?,?,?,'pending',?)", cmd.PrincipalID, cmd.IdempotencyKey, cmd.RequestSHA256, timestamp()); err != nil {
				return unavailable("reserve idempotency key", err)
			}
		}
		if err := r.CheckVersions(cmd.ExpectedVersions); err != nil {
			return err
		}
		if err := fn(r); err != nil {
			return err
		}
		// A swallowed mutation error must never commit earlier writes.
		if r.failure != nil {
			return r.failure
		}
		result = r.result
		if cmd.IdempotencyKey != "" {
			b, err := json.Marshal(result)
			if err != nil {
				return err
			}
			_, err = c.ExecContext(ctx, "UPDATE idempotency_records SET status='completed',response_status=200,response_json=?,change_id=?,completed_at=? WHERE principal_id=? AND idempotency_key=?", string(b), nullableString(string(result.ChangeID)), timestamp(), cmd.PrincipalID, cmd.IdempotencyKey)
			if err != nil {
				return unavailable("complete idempotency record", err)
			}
		}
		return nil
	})
	if err != nil {
		return domain.CommitResult{}, err
	}
	return result, nil
}
func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func (r *repository) remember(err error) {
	if err != nil && r.failure == nil {
		r.failure = err
	}
}

func (db *DB) ServiceGeneration(ctx context.Context) (int64, error) {
	var n int64
	err := db.read.QueryRowContext(ctx, "SELECT value FROM system_meta WHERE key='service_generation'").Scan(&n)
	return n, readError(err)
}
