package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/brianuuuu/xinghe/internal/domain"
)

// ReadCommandResult is a read-only fast path for commands with external read-only work.
// Transact remains the authoritative idempotency reservation under concurrency.
func (db *DB) ReadCommandResult(ctx context.Context, cmd domain.CommandContext) (result domain.CommitResult, found bool, err error) {
	var hash, status, raw string
	err = db.read.QueryRowContext(ctx, "SELECT request_sha256,status,response_json FROM idempotency_records WHERE principal_id=? AND idempotency_key=?", cmd.PrincipalID, cmd.IdempotencyKey).Scan(&hash, &status, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return result, false, nil
	}
	if err != nil {
		return result, false, readError(err)
	}
	if hash != cmd.RequestSHA256 || status != "completed" {
		return result, false, problem(domain.ErrIdempotencyConflict, "command conflict")
	}
	err = json.Unmarshal([]byte(raw), &result)
	return result, true, err
}
