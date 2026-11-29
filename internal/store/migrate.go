package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

//go:embed migrations/*.sql
var migrations embed.FS

func integrity(message string, cause error) error {
	return &domain.AppError{Code: domain.ErrIntegrityError, Message: message, Cause: cause}
}

// immediate keeps the entire operation on one private connection. Rollback uses
// an independent context so cancellation cannot leave a transaction in the pool.
func immediate(ctx context.Context, db *DB, fn func(*sql.Conn) error) error {
	c, err := db.writeConn(ctx)
	if err != nil {
		return unavailable("acquire writer", err)
	}
	defer c.Close()
	if _, err = c.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return unavailable("begin transaction", err)
	}
	defer c.ExecContext(context.Background(), "ROLLBACK")
	if err = fn(c); err != nil {
		return err
	}
	if _, err = c.ExecContext(ctx, "COMMIT"); err != nil {
		return unavailable("commit transaction", err)
	}
	return nil
}

func migrate(ctx context.Context, db *DB) error {
	ddl, err := migrations.ReadFile("migrations/0001_init.sql")
	if err != nil {
		return integrity("read embedded migration", err)
	}
	checksum := fmt.Sprintf("%x", sha256.Sum256(ddl))
	return immediate(ctx, db, func(c *sql.Conn) error {
		var exists int
		if err := c.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'").Scan(&exists); err != nil {
			return unavailable("inspect migrations", err)
		}
		if exists == 0 {
			if _, err := c.ExecContext(ctx, string(ddl)); err != nil {
				return unavailable("apply migration 1", err)
			}
			if _, err := c.ExecContext(ctx, "INSERT INTO schema_migrations(version,checksum,applied_at) VALUES(1,?,?)", checksum, time.Now().UTC().Format(time.RFC3339)); err != nil {
				return unavailable("record migration", err)
			}
		} else {
			rows, err := c.QueryContext(ctx, "SELECT version,checksum FROM schema_migrations ORDER BY version")
			if err != nil {
				return unavailable("read migrations", err)
			}
			defer rows.Close()
			found := false
			for rows.Next() {
				var version int64
				var recorded string
				if err := rows.Scan(&version, &recorded); err != nil {
					return integrity("invalid migration record", err)
				}
				if version != 1 || recorded != checksum {
					return integrity("unsupported migration or checksum mismatch", nil)
				}
				found = true
			}
			if err := rows.Err(); err != nil {
				return unavailable("read migrations", err)
			}
			if !found {
				return integrity("migration ledger exists without version 1", nil)
			}
		}
		var format string
		err := c.QueryRowContext(ctx, "SELECT value FROM system_meta WHERE key='data_format_version'").Scan(&format)
		if errors.Is(err, sql.ErrNoRows) {
			_, err = c.ExecContext(ctx, "INSERT INTO system_meta(key,value) VALUES('data_format_version','1')")
			if err != nil {
				return unavailable("initialize data format", err)
			}
			return nil
		}
		if err != nil {
			return unavailable("read data format", err)
		}
		version, err := strconv.ParseInt(format, 10, 64)
		if err != nil || version != 1 {
			return integrity("unsupported data format version", err)
		}
		return nil
	})
}
