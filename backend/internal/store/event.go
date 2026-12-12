package store

import (
	"context"
	"strings"
	"time"
)

// Event 是领域事件（append-only）。
type Event struct {
	ID            string
	Type          string
	AggregateType string
	AggregateID   string
	ProjectID     string
	ActorType     string
	ActorID       string
	Payload       []byte
	OccurredAt    time.Time
	ProcessedAt   *time.Time
	Attempts      int
	LastError     string
}

// EventInput 是写入事件的参数。
type EventInput struct {
	Type          string
	AggregateType string
	AggregateID   string
	ProjectID     string
	ActorType     string
	ActorID       string
	Payload       []byte
}

// EmitEvent 写入一条领域事件。
func (s *Store) EmitEvent(ctx context.Context, in EventInput) error {
	if in.ActorType == "" {
		in.ActorType = "system"
	}
	payload := in.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO domain_event (id, type, aggregate_type, aggregate_id, project_id, actor_type, actor_id, payload)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, $7, $8::jsonb)`,
		NewID(), in.Type, in.AggregateType, in.AggregateID, in.ProjectID, in.ActorType, in.ActorID, string(payload))
	return err
}

const eventColumns = `id, type, aggregate_type, aggregate_id, COALESCE(project_id, ''),
	actor_type, COALESCE(actor_id, ''), payload, occurred_at, processed_at, attempts, COALESCE(last_error, '')`

func scanEvent(row interface{ Scan(...any) error }) (*Event, error) {
	var e Event
	if err := row.Scan(&e.ID, &e.Type, &e.AggregateType, &e.AggregateID, &e.ProjectID,
		&e.ActorType, &e.ActorID, &e.Payload, &e.OccurredAt, &e.ProcessedAt, &e.Attempts, &e.LastError); err != nil {
		return nil, err
	}
	return &e, nil
}

// ListEvents 按时间倒序取最近事件（管理页用）。
func (s *Store) ListEvents(ctx context.Context, limit int) ([]Event, error) {
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	rows, err := s.pool.Query(ctx, `SELECT `+eventColumns+`
		FROM domain_event ORDER BY occurred_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Event, 0, limit)
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// EventSummary 是事件统计。
type EventSummary struct {
	Total   int
	Pending int
	Today   int
}

// GetEventSummary 统计事件总数、待处理与今日新增。
func (s *Store) GetEventSummary(ctx context.Context) (EventSummary, error) {
	var sum EventSummary
	err := s.pool.QueryRow(ctx, `
		SELECT count(*),
		       count(*) FILTER (WHERE processed_at IS NULL),
		       count(*) FILTER (WHERE occurred_at >= date_trunc('day', now()))
		FROM domain_event`).Scan(&sum.Total, &sum.Pending, &sum.Today)
	return sum, err
}

// ProcessEvents 认领一批事件，在锁外逐个交给 handler。
//
// 先短事务把事件标记为已认领并提交，避免长时间持有事件行锁；
// handler 失败时释放认领并记录错误，下一轮重试；崩溃后 5 分钟可被重新认领。
// 同一事件 + 处理器由 event_consumer 保证只记一次。
func (s *Store) ProcessEvents(
	ctx context.Context, handlerName string, limit int,
	fn func(context.Context, Event) error,
) (int, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	rows, err := s.pool.Query(ctx, `
		UPDATE domain_event
		SET claimed_at = now(), claimed_by = $2
		WHERE id IN (
			SELECT id FROM domain_event
			WHERE processed_at IS NULL
			  AND (claimed_at IS NULL OR claimed_at < now() - interval '5 minutes')
			ORDER BY occurred_at
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING `+eventColumns, limit, handlerName)
	if err != nil {
		return 0, err
	}
	events := make([]Event, 0, limit)
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		events = append(events, *e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	processed := 0
	for _, e := range events {
		if err := fn(ctx, e); err != nil {
			_, _ = s.pool.Exec(ctx, `
				UPDATE domain_event SET attempts = attempts + 1, last_error = $2, claimed_at = NULL
				WHERE id = $1`, e.ID, truncateText(err.Error(), 500))
			continue
		}
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO event_consumer (event_id, handler, status)
			VALUES ($1, $2, 'done') ON CONFLICT DO NOTHING`, e.ID, handlerName)
		_, _ = s.pool.Exec(ctx, `
			UPDATE domain_event
			SET processed_at = now(), attempts = attempts + 1, last_error = '', claimed_at = NULL
			WHERE id = $1`, e.ID)
		processed++
	}
	return processed, nil
}

func truncateText(s string, max int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
