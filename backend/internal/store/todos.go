package store

import (
	"context"
	"time"
)

// TodoApproval 是我发起、还在审批中的单据（任务 04 / 变更 05）。
type TodoApproval struct {
	ID          string
	Kind        string // task | change
	Title       string
	ProjectID   string
	ProjectName string
	AppliedOn   *time.Time
	Status      string
}

// ListTodoApprovals 我发起且审批中的任务与变更。
func (s *Store) ListTodoApprovals(ctx context.Context, userID string) ([]TodoApproval, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, 'task', t.name, t.project_id, p.name, t.created_at, COALESCE(t.approval_status, '')
		FROM task t JOIN project p ON p.id = t.project_id
		WHERE t.created_by = $1 AND t.approval_status = '审批中' AND p.deleted_at IS NULL
		UNION ALL
		SELECT c.id, 'change', COALESCE(c.content, ''), c.project_id, p.name,
		       c.applied_on::timestamptz, COALESCE(c.approval_status, '')
		FROM change c JOIN project p ON p.id = c.project_id
		WHERE c.applicant_id = $1 AND c.approval_status = '审批中' AND p.deleted_at IS NULL
		ORDER BY 6 DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TodoApproval, 0, 8)
	for rows.Next() {
		var item TodoApproval
		if err := rows.Scan(&item.ID, &item.Kind, &item.Title, &item.ProjectID,
			&item.ProjectName, &item.AppliedOn, &item.Status); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
