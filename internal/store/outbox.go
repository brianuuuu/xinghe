package store

import (
	"context"
	"database/sql"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func consumerTopic(c domain.Consumer) (domain.OutboxTopic, error) {
	switch c {
	case domain.ConsumerExporter:
		return domain.OutboxTopicExportRevision, nil
	case domain.ConsumerSSE:
		return domain.OutboxTopicSSEBroadcast, nil
	case domain.ConsumerRuntimeWakeup:
		return domain.OutboxTopicRuntimeWakeup, nil
	}
	return "", problem(domain.ErrInvalidRequest, "invalid consumer")
}
func (db *DB) ReadAfter(ctx context.Context, c domain.Consumer, after int64, limit int) ([]domain.OutboxEvent, error) {
	topic, err := consumerTopic(c)
	if err != nil {
		return nil, err
	}
	if after < 0 || limit < 1 || limit > 1000 {
		return nil, problem(domain.ErrInvalidRequest, "invalid outbox page")
	}
	var v domain.OutboxEvent
	m := outboxEventRecord(&v)
	rows, err := db.read.QueryContext(ctx, "SELECT "+m.names()+" FROM outbox_events WHERE topic=? AND seq>? ORDER BY seq ASC LIMIT ?", topic, after, limit)
	if err != nil {
		return nil, readError(err)
	}
	defer rows.Close()
	result := []domain.OutboxEvent{}
	for rows.Next() {
		v = domain.OutboxEvent{}
		if err = rows.Scan(m.destinations()...); err != nil {
			return nil, integrity("decode outbox", err)
		}
		result = append(result, v)
	}
	return result, readError(rows.Err())
}
func (db *DB) Ack(ctx context.Context, c domain.Consumer, expected, next int64) error {
	if _, err := consumerTopic(c); err != nil {
		return err
	}
	if expected < 0 || next < expected {
		return problem(domain.ErrInvalidRequest, "cursor must move forward")
	}
	return immediate(ctx, db, func(conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, "UPDATE outbox_cursors SET last_seq=?,updated_at=? WHERE consumer=? AND last_seq=?", next, timestamp(), c, expected)
		if err != nil {
			return unavailable("advance cursor", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return problem(domain.ErrVersionConflict, "outbox cursor changed")
		}
		return nil
	})
}
func (db *DB) Cursor(ctx context.Context, c domain.Consumer) (int64, error) {
	if _, err := consumerTopic(c); err != nil {
		return 0, err
	}
	var n int64
	err := db.read.QueryRowContext(ctx, "SELECT last_seq FROM outbox_cursors WHERE consumer=?", c).Scan(&n)
	return n, readError(err)
}
