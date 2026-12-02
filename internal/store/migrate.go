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

func migrationChecksums(ctx context.Context, c *sql.Conn) ([]string, error) {
	var exists int
	if err := c.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'").Scan(&exists); err != nil {
		return nil, unavailable("inspect migrations", err)
	}
	if exists == 0 {
		return nil, nil
	}
	rows, err := c.QueryContext(ctx, "SELECT version,checksum FROM schema_migrations ORDER BY version")
	if err != nil {
		return nil, unavailable("read migrations", err)
	}
	defer rows.Close()
	var checksums []string
	for rows.Next() {
		var version int
		var checksum string
		if err = rows.Scan(&version, &checksum); err != nil || version != len(checksums)+1 {
			return nil, integrity("invalid migration ledger", err)
		}
		checksums = append(checksums, checksum)
	}
	if err = rows.Err(); err != nil {
		return nil, unavailable("read migrations", err)
	}
	if len(checksums) == 0 {
		return nil, integrity("migration ledger exists without version 1", nil)
	}
	return checksums, nil
}

func migrate(ctx context.Context, db *DB) error {
	return immediate(ctx, db, func(c *sql.Conn) error {
		files, err := migrations.ReadDir("migrations")
		if err != nil {
			return integrity("read embedded migrations", err)
		}
		recorded, err := migrationChecksums(ctx, c)
		if err != nil {
			return err
		}
		if len(recorded) > len(files) {
			return integrity("unsupported migration", nil)
		}
		for i, file := range files {
			version := i + 1
			ddl, err := migrations.ReadFile("migrations/" + file.Name())
			if err != nil {
				return integrity("read embedded migration", err)
			}
			checksum := fmt.Sprintf("%x", sha256.Sum256(ddl))
			if i < len(recorded) {
				if recorded[i] != checksum {
					return integrity("migration checksum mismatch", nil)
				}
				continue
			}
			if _, err = c.ExecContext(ctx, string(ddl)); err != nil {
				return unavailable("apply migration", err)
			}
			if _, err = c.ExecContext(ctx, "INSERT INTO schema_migrations(version,checksum,applied_at) VALUES(?,?,?)", version, checksum, time.Now().UTC().Format(time.RFC3339)); err != nil {
				return unavailable("record migration", err)
			}
		}
		var format string
		err = c.QueryRowContext(ctx, "SELECT value FROM system_meta WHERE key='data_format_version'").Scan(&format)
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
