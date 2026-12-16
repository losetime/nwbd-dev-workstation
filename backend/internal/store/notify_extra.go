package store

import (
	"context"
	"time"
)

// IssueNotice 是用于站内通知的困难记录。
type IssueNotice struct {
	ID          string
	ProjectID   string
	ProjectName string
	Title       string
	Severity    string
	ReportedAt  time.Time
}

// ListPendingIssues 待处理的困难（按上报时间）。
func (s *Store) ListPendingIssues(ctx context.Context, limit int) ([]IssueNotice, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT i.id, i.project_id, p.name, i.title, COALESCE(i.severity, ''),
			COALESCE(i.reported_on::timestamptz, i.created_at)
		FROM issue i JOIN project p ON p.id = i.project_id
		WHERE i.status = '待处理' AND p.deleted_at IS NULL
		ORDER BY 6 DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]IssueNotice, 0, limit)
	for rows.Next() {
		var item IssueNotice
		if err := rows.Scan(&item.ID, &item.ProjectID, &item.ProjectName, &item.Title,
			&item.Severity, &item.ReportedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListPendingSystemTodos 全部人待处理的系统待办（用于站内通知）。
func (s *Store) ListPendingSystemTodos(ctx context.Context, limit int) ([]SystemTodo, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.user_id, COALESCE(t.project_id, ''), COALESCE(p.name, ''),
			t.kind, t.title, t.status, t.created_at
		FROM todo t LEFT JOIN project p ON p.id = t.project_id
		WHERE t.status = '待处理' AND p.deleted_at IS NULL
		ORDER BY t.created_at DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SystemTodo, 0, limit)
	for rows.Next() {
		var item SystemTodo
		if err := rows.Scan(&item.ID, &item.UserID, &item.ProjectID, &item.ProjectName,
			&item.Kind, &item.Title, &item.Status, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ApprovalNotice 是任务/变更审批的状态提醒。
type ApprovalNotice struct {
	ID          string
	Kind        string // task / change
	Title       string
	ProjectID   string
	ProjectName string
	UserID      string
	Status      string
	At          time.Time
}

// ListApprovalNotices 审批中与刚出结果的单据，用于站内提醒。
func (s *Store) ListApprovalNotices(ctx context.Context, limit int) ([]ApprovalNotice, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, 'task', t.name, t.project_id, p.name,
			COALESCE(t.created_by, ''), t.approval_status, t.created_at
		FROM task t JOIN project p ON p.id = t.project_id
		WHERE COALESCE(t.approval_status, '') IN ('审批中', '已通过', '已驳回')
		  AND p.deleted_at IS NULL
		UNION ALL
		SELECT c.id, 'change', COALESCE(c.content, ''), c.project_id, p.name,
			COALESCE(c.applicant_id, ''), c.approval_status,
			COALESCE(c.applied_on::timestamptz, now())
		FROM change c JOIN project p ON p.id = c.project_id
		WHERE COALESCE(c.approval_status, '') IN ('审批中', '已通过', '已驳回')
		  AND p.deleted_at IS NULL
		ORDER BY 8 DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ApprovalNotice, 0, limit)
	for rows.Next() {
		var item ApprovalNotice
		if err := rows.Scan(&item.ID, &item.Kind, &item.Title, &item.ProjectID,
			&item.ProjectName, &item.UserID, &item.Status, &item.At); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
