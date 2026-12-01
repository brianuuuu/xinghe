package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type AdminSession struct {
	ID                domain.SessionID
	PrincipalID       domain.PrincipalID
	TokenHash         string
	CSRFHash          string
	CreatedAt         time.Time
	ExpiresAt         time.Time
	RevokedAt         *time.Time
	ServiceGeneration int64
}

func (db *DB) CreateAdminSession(ctx context.Context, s AdminSession) error {
	if domain.ValidateSHA256Hex(s.TokenHash) != nil || domain.ValidateSHA256Hex(s.CSRFHash) != nil || !s.ExpiresAt.After(s.CreatedAt) {
		return problem(domain.ErrInvalidRequest, "invalid session")
	}
	return immediate(ctx, db, func(c *sql.Conn) error {
		var generation int64
		if e := c.QueryRowContext(ctx, "SELECT value FROM system_meta WHERE key='service_generation'").Scan(&generation); e != nil {
			return readError(e)
		}
		if generation != s.ServiceGeneration {
			return problem(domain.ErrUnauthorized, "session generation changed")
		}
		_, e := c.ExecContext(ctx, "INSERT INTO admin_sessions(id,principal_id,token_hash,csrf_hash,created_at,expires_at,service_generation) VALUES(?,?,?,?,?,?,?)", s.ID, s.PrincipalID, s.TokenHash, s.CSRFHash, s.CreatedAt.UTC().Format(time.RFC3339Nano), s.ExpiresAt.UTC().Format(time.RFC3339Nano), s.ServiceGeneration)
		return readError(e)
	})
}
func (db *DB) VerifyAdminSession(ctx context.Context, hash string, now time.Time) (s AdminSession, err error) {
	var created, expires string
	var revoked sql.NullString
	var csrf sql.NullString
	var generation int64
	err = db.read.QueryRowContext(ctx, "SELECT id,principal_id,token_hash,csrf_hash,created_at,expires_at,revoked_at,service_generation,(SELECT value FROM system_meta WHERE key='service_generation') FROM admin_sessions WHERE token_hash=?", hash).Scan(&s.ID, &s.PrincipalID, &s.TokenHash, &csrf, &created, &expires, &revoked, &s.ServiceGeneration, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		return s, problem(domain.ErrUnauthorized, "invalid session")
	}
	if err != nil {
		return s, readError(err)
	}
	s.CSRFHash = csrf.String
	s.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return s, readError(err)
	}
	s.ExpiresAt, err = time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return s, readError(err)
	}
	if revoked.Valid || !s.ExpiresAt.After(now) || generation != s.ServiceGeneration {
		return s, problem(domain.ErrUnauthorized, "invalid session")
	}
	return s, nil
}
func (db *DB) RevokeAdminSession(ctx context.Context, id domain.SessionID, now time.Time) (at time.Time, err error) {
	err = immediate(ctx, db, func(c *sql.Conn) error {
		_, e := c.ExecContext(ctx, "UPDATE admin_sessions SET revoked_at=coalesce(revoked_at,?) WHERE id=?", now.UTC().Format(time.RFC3339Nano), id)
		if e != nil {
			return readError(e)
		}
		var value string
		if e = c.QueryRowContext(ctx, "SELECT revoked_at FROM admin_sessions WHERE id=?", id).Scan(&value); e != nil {
			return readError(e)
		}
		at, e = time.Parse(time.RFC3339Nano, value)
		return e
	})
	return
}
func (db *DB) ReadAtSeq(ctx context.Context) (n int64, e error) {
	e = db.read.QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM outbox_events").Scan(&n)
	return n, readError(e)
}
func (db *DB) InitCompletedAt(ctx context.Context) (time.Time, error) {
	var v string
	if e := db.read.QueryRowContext(ctx, "SELECT value FROM system_meta WHERE key='init_completed_at'").Scan(&v); e != nil {
		return time.Time{}, readError(e)
	}
	return time.Parse(time.RFC3339Nano, v)
}
func (db *DB) DataFormatVersion(ctx context.Context) (v string, e error) {
	e = db.read.QueryRowContext(ctx, "SELECT value FROM system_meta WHERE key='data_format_version'").Scan(&v)
	return v, readError(e)
}

// RevokeAdminSessionCommand shares the principal's durable idempotency namespace.
// Its stored response contains only the revocation timestamp, never credentials.
func (db *DB) RevokeAdminSessionCommand(ctx context.Context, id domain.SessionID, now time.Time, cmd domain.CommandContext) (at time.Time, err error) {
	if cmd.IdempotencyKey == "" || domain.ValidateSHA256Hex(cmd.RequestSHA256) != nil {
		return at, problem(domain.ErrPreconditionRequired, "command key required")
	}
	err = immediate(ctx, db, func(c *sql.Conn) error {
		var hash, response string
		e := c.QueryRowContext(ctx, "SELECT request_sha256,response_json FROM idempotency_records WHERE principal_id=? AND idempotency_key=?", cmd.PrincipalID, cmd.IdempotencyKey).Scan(&hash, &response)
		if e == nil {
			if hash != cmd.RequestSHA256 {
				return problem(domain.ErrIdempotencyConflict, "key already used")
			}
			return json.Unmarshal([]byte(response), &at)
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return readError(e)
		}
		result, e := c.ExecContext(ctx, "UPDATE admin_sessions SET revoked_at=coalesce(revoked_at,?) WHERE id=? AND principal_id=?", now.UTC().Format(time.RFC3339Nano), id, cmd.PrincipalID)
		if e != nil {
			return readError(e)
		}
		n, e := result.RowsAffected()
		if e != nil {
			return readError(e)
		}
		if n != 1 {
			return problem(domain.ErrUnauthorized, "invalid session")
		}
		var value string
		if e = c.QueryRowContext(ctx, "SELECT revoked_at FROM admin_sessions WHERE id=?", id).Scan(&value); e != nil {
			return readError(e)
		}
		at, e = time.Parse(time.RFC3339Nano, value)
		if e != nil {
			return e
		}
		b, e := json.Marshal(at)
		if e != nil {
			return e
		}
		_, e = c.ExecContext(ctx, "INSERT INTO idempotency_records(principal_id,idempotency_key,request_sha256,status,response_status,response_json,created_at,completed_at) VALUES(?,?,?,'completed',200,?,?,?)", cmd.PrincipalID, cmd.IdempotencyKey, cmd.RequestSHA256, string(b), timestamp(), timestamp())
		return readError(e)
	})
	return
}

// AdminCredentialHashes supplies digests for runtime credential detection only.
func (r *readRepository) AdminCredentialHashes() ([]string, error) {
	if !r.active {
		return nil, problem(domain.ErrInvalidRequest, "repository expired")
	}
	rows, err := r.q.QueryContext(r.ctx, "SELECT token_hash,coalesce(csrf_hash,'') FROM admin_sessions")
	if err != nil {
		return nil, readError(err)
	}
	defer rows.Close()
	var hashes []string
	for rows.Next() {
		var token, csrf string
		if err := rows.Scan(&token, &csrf); err != nil {
			return nil, readError(err)
		}
		hashes = append(hashes, token, csrf)
	}
	if err := rows.Err(); err != nil {
		return nil, readError(err)
	}
	return hashes, nil
}
