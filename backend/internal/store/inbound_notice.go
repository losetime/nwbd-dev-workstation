package store

import (
	"context"
	"errors"
	"strings"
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

type InboundNoticeInput struct {
	Source          string
	Kind            string
	ExternalEventID string
	ProjectID       string
	TaskID          string
	TargetUserID    string
	Title           string
	Content         string
	FileURL         string
}

func (s *Store) CreateInboundNotice(ctx context.Context, in InboundNoticeInput) (*InboundNotice, bool, error) {
	id := NewID()
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO inbound_notice (
			id, source, kind, external_event_id, project_id, task_id, target_user_id,
			title, content, file_url
		) VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8,$9,$10)
		ON CONFLICT (source, external_event_id) DO NOTHING`,
		id, in.Source, in.Kind, in.ExternalEventID, in.ProjectID, in.TaskID, in.TargetUserID,
		truncateText(in.Title, 255), truncateText(in.Content, 1000), truncateText(in.FileURL, 1024),
	)
	if err != nil {
		return nil, false, err
	}
	if tag.RowsAffected() == 0 {
		existing, err := s.GetInboundNoticeByEvent(ctx, in.Source, in.ExternalEventID)
		if err != nil {
			return nil, false, err
		}
		return existing, true, nil
	}
	n, err := s.GetInboundNotice(ctx, id)
	return n, false, err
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

func (s *Store) DecideInboundNotice(ctx context.Context, id, userID, status, reason string) (*InboundNotice, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE inbound_notice
		SET status = $3, reject_reason = $4, decided_at = now()
		WHERE id = $1 AND target_user_id = $2 AND status = '待处理'
		RETURNING id`, id, userID, status, truncateText(reason, 1000))
	var outID string
	if err := row.Scan(&outID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return s.GetInboundNotice(ctx, outID)
}

// FindActiveTT34Task 定位项目下的采购清单(TT34)任务。
// 规则：排除已废弃；优先未完成；若仍有多条则返回歧义错误。
func (s *Store) FindActiveTT34Task(ctx context.Context, projectID string) (*BoardTask, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+boardTaskColumns+`
		FROM task t
		JOIN project p ON p.id = t.project_id
		JOIN app_user u ON u.id = t.owner_id
		LEFT JOIN app_user cu ON cu.id = t.created_by
		WHERE t.project_id = $1 AND t.task_type_code = 'TT34' AND t.status <> '已废弃'
		ORDER BY (t.status = '已完成') ASC, t.created_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]BoardTask, 0, 4)
	for rows.Next() {
		t, err := scanBoardTask(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, nil
	}
	// 优先未完成的唯一一条
	open := make([]BoardTask, 0, len(items))
	for i := range items {
		if items[i].Status != "已完成" {
			open = append(open, items[i])
		}
	}
	pick := items
	if len(open) > 0 {
		pick = open
	}
	if len(pick) > 1 {
		return nil, errors.New("项目下存在多个 TT34 采购任务，无法唯一定位")
	}
	return &pick[0], nil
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

func normalizeInboundText(v string, max int) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	return truncateText(v, max)
}
