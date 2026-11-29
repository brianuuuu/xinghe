package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type backupCapable interface {
	NewBackup(string) (*sqlite.Backup, error)
}

// BackupDatabase copies a consistent snapshot into a new file. Partial output
// is deliberately retained on every failure; deletion requires human approval.
func (db *DB) BackupDatabase(ctx context.Context, dstPath string) error {
	if strings.TrimSpace(dstPath) == "" {
		return unavailable("backup path is empty", nil)
	}
	if err := ctx.Err(); err != nil {
		return unavailable("backup canceled", err)
	}
	path, err := filepath.Abs(dstPath)
	if err != nil {
		return unavailable("resolve backup path", err)
	}
	// O_EXCL also rejects existing symlinks and concurrent backup reservations.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return unavailable("reserve new backup file", err)
	}
	if err := f.Close(); err != nil {
		return unavailable("close backup reservation", err)
	}
	conn, err := db.readConn(ctx)
	if err != nil {
		return unavailable("acquire backup connection", err)
	}
	defer conn.Close()
	err = conn.Raw(func(raw any) (err error) {
		capable, ok := raw.(backupCapable)
		if !ok {
			return fmt.Errorf("SQLite Online Backup API unavailable")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		b, err := capable.NewBackup(fileDSN(path, "rw"))
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, b.Finish()) }()
		return copyBackup(ctx, b.Step)
	})
	if err != nil {
		return unavailable("online backup failed; output retained", err)
	}
	return nil
}

func copyBackup(ctx context.Context, step func(int32) (bool, error)) error {
	const maxRetries = 8
	retries := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		more, err := step(128)
		if err != nil {
			var se *sqlite.Error
			if !errors.As(err, &se) || (se.Code()&0xff != sqlite3.SQLITE_BUSY && se.Code()&0xff != sqlite3.SQLITE_LOCKED) || retries >= maxRetries {
				return err
			}
			delay := min(10*time.Millisecond<<retries, 250*time.Millisecond)
			retries++
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			continue
		}
		if !more {
			return ctx.Err()
		}
	}
}

// ProbeBackupAPI performs a real backup and checks the retained destination.
func (db *DB) ProbeBackupAPI(ctx context.Context, dstPath string) error {
	if err := db.BackupDatabase(ctx, dstPath); err != nil {
		return err
	}
	path, err := filepath.Abs(dstPath)
	if err != nil {
		return unavailable("resolve probe destination", err)
	}
	backup, err := openPool(path, true)
	if err != nil {
		return err
	}
	defer backup.Close()
	rows, err := backup.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return unavailable("backup integrity check", err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var result string
		if err := rows.Scan(&result); err != nil {
			return unavailable("read backup integrity", err)
		}
		if result != "ok" {
			return unavailable("backup integrity: "+result, nil)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return unavailable("backup integrity check", err)
	}
	if count != 1 {
		return unavailable("backup integrity check returned no unique result", nil)
	}
	db.mu.Lock()
	db.probe.BackupAPIAvailable = true
	db.mu.Unlock()
	return nil
}
