package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type InboundNotice struct {
	ID              string     `json:"id"`
	Source          string     `json:"source"`
	Kind            string     `json:"kind"`
	ExternalEventID string     `json:"external_event_id"`
	ProjectID       string     `json:"project_id"`
	ProjectName     string     `json:"project_name"`
	TaskID          string     `json:"task_id"`
	TaskName        string     `json:"task_name"`
	TargetUserID    string     `json:"target_user_id"`
	Title           string     `json:"title"`
	Content         string     `json:"content"`
	FileURL         string     `json:"file_url"`
	Status          string     `json:"status"`
	RejectReason    string     `json:"reject_reason"`
	DecidedAt       *time.Time `json:"decided_at"`
	CreatedAt       time.Time  `json:"created_at"`
}

const inboundNoticeColumns = `n.id, n.source, n.kind, n.external_event_id, n.project_id,
	COALESCE(p.name, ''), COALESCE(n.task_id, ''), COALESCE(t.name, ''),
	n.target_user_id, n.title, COALESCE(n.content, ''), COALESCE(n.file_url, ''),
	n.status, COALESCE(n.reject_reason, ''), n.decided_at, n.created_at`

func scanInboundNotice(row pgx.Row) (InboundNotice, error) {
	var n InboundNotice
	err := row.Scan(&n.ID, &n.Source, &n.Kind, &n.ExternalEventID, &n.ProjectID,
		&n.ProjectName, &n.TaskID, &n.TaskName,
		&n.TargetUserID, &n.Title, &n.Content, &n.FileURL,
		&n.Status, &n.RejectReason, &n.DecidedAt, &n.CreatedAt)
	return n, err
}

func (s *Store) GetInboundNotice(ctx context.Context, id string) (*InboundNotice, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT `+inboundNoticeColumns+`
		FROM inbound_notice n
		JOIN project p ON p.id = n.project_id
		LEFT JOIN task t ON t.id = n.task_id
		WHERE n.id = $1`, id)
	n, err := scanInboundNotice(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func (s *Store) GetInboundNoticeByEvent(ctx context.Context, source, eventID string) (*InboundNotice, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT `+inboundNoticeColumns+`
		FROM inbound_notice n
		JOIN project p ON p.id = n.project_id
		LEFT JOIN task t ON t.id = n.task_id
		WHERE n.source = $1 AND n.external_event_id = $2`, source, eventID)
	n, err := scanInboundNotice(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func (s *Store) ListPendingInboundNotices(ctx context.Context, userID string) ([]InboundNotice, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+inboundNoticeColumns+`
		FROM inbound_notice n
		JOIN project p ON p.id = n.project_id
		LEFT JOIN task t ON t.id = n.task_id
		WHERE n.target_user_id = $1 AND n.status = '待处理' AND p.deleted_at IS NULL
		ORDER BY n.created_at DESC
		LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]InboundNotice, 0, 8)
	for rows.Next() {
		n, err := scanInboundNotice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// TaskEventInput 是随入站事项处理一起写入的任务时间线记录。
type TaskEventInput struct {
	TaskID    string
	Type      string
	Message   string
	ActorID   string
	ActorName string
	Level     string
	Attempt   int
}

// DecideInboundNoticeWithOutbox 在事务内处理入站事项（确认/拒绝），
// 同时写入外发消息发件箱（可选）和任务时间线（可选），返回更新后的事项。
// 并发/重复操作时返回 (nil, nil)，不会重复写消息。
func (s *Store) DecideInboundNoticeWithOutbox(
	ctx context.Context, id, userID, status, reason string,
	outbox *OutboxInsert, taskEvent *TaskEventInput,
) (*InboundNotice, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE inbound_notice
		SET status = $3, reject_reason = $4, decided_at = now()
		WHERE id = $1 AND target_user_id = $2 AND status = '待处理'`,
		id, userID, status, truncateText(reason, 1000))
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, nil
	}
	if outbox != nil {
		if err := insertOutboxTx(ctx, tx, *outbox); err != nil {
			return nil, err
		}
	}
	if taskEvent != nil && taskEvent.TaskID != "" {
		level := taskEvent.Level
		if level == "" {
			level = "info"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO task_event (id, task_id, type, message, actor_id, actor_name, level, attempt)
			VALUES ($1, $2, $3, $4, NULLIF($5, ''), NULLIF($6, ''), $7, $8)`,
			NewID(), taskEvent.TaskID, taskEvent.Type, taskEvent.Message,
			taskEvent.ActorID, taskEvent.ActorName, level, taskEvent.Attempt); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetInboundNotice(ctx, id)
}

// LatestProcurementEventID 取任务下最近一次采购比价入站事件，用于只保留最新一次辅助任务。
func (s *Store) LatestProcurementEventID(ctx context.Context, taskID string) (string, error) {
	var eventID string
	err := s.pool.QueryRow(ctx, `
		SELECT external_event_id
		FROM inbound_notice
		WHERE source = 'procurement' AND kind = 'price_compare' AND task_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT 1`, taskID).Scan(&eventID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return eventID, err
}
