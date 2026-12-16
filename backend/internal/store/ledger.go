package store

import (
	"context"
	"time"
)

// LedgerRow 是台账里的一条记录（按项目汇总的历史时间线）。
type LedgerRow struct {
	ID          string
	ProjectID   string
	ProjectName string
	Kind        string // decision / gate / review / run / task
	Title       string
	Detail      string
	Actor       string
	At          time.Time
	Level       string
	Status      string
}

// ListLedger 按项目汇总历史：提议、门禁、复核、执行、任务处理动作。
// projectID 为空时返回全部项目。
func (s *Store) ListLedger(ctx context.Context, projectID string, limit int) ([]LedgerRow, error) {
	return s.listLedger(ctx, projectID, nil, nil, limit)
}

// ListLedgerForProjects 按项目集合与类型取台账，用于待办里的执行监控。
func (s *Store) ListLedgerForProjects(ctx context.Context, projectIDs []string, kinds []string, limit int) ([]LedgerRow, error) {
	return s.listLedger(ctx, "", projectIDs, kinds, limit)
}

func (s *Store) listLedger(ctx context.Context, projectID string, projectIDs []string, kinds []string, limit int) ([]LedgerRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, project_id, project_name, kind, title, detail, actor, at, level, status
		FROM (
			SELECT d.id, d.project_id, p.name AS project_name, 'decision' AS kind,
				d.title, COALESCE(d.reason, '') AS detail,
				COALESCE(du.name, da.name, '') AS actor,
				COALESCE(d.decided_at, d.proposed_at) AS at,
				COALESCE(d.risk_level, '') AS level, d.status
			FROM decision d
			JOIN project p ON p.id = d.project_id
			LEFT JOIN app_user du ON du.id = d.decided_by
			LEFT JOIN actor da ON da.id = d.decided_by
			UNION ALL
			SELECT g.id, g.project_id, p.name, 'gate',
				'门禁：' || g.stage_key, left(COALESCE(g.result::text, ''), 300),
				COALESCE(gu.name, ga.name, ''),
				COALESCE(g.decided_at, g.created_at),
				COALESCE(g.risk_level, ''), g.status
			FROM gate g
			JOIN project p ON p.id = g.project_id
			LEFT JOIN app_user gu ON gu.id = g.decided_by
			LEFT JOIN actor ga ON ga.id = g.decided_by
			UNION ALL
			SELECT r.id, t.project_id, p.name, 'review',
				'复核：' || r.verdict, left(COALESCE(r.comments, ''), 300),
				COALESCE(a.name, ''), r.created_at, '', r.verdict
			FROM review r
			JOIN task t ON t.id = r.task_id
			JOIN project p ON p.id = t.project_id
			LEFT JOIN actor a ON a.id = r.reviewer_actor_id
			UNION ALL
			SELECT rn.id, t.project_id, p.name, 'run',
				CASE rn.status WHEN '运行中' THEN '执行中' WHEN '成功' THEN '执行完成' WHEN '等待输入' THEN '等待输入' ELSE '执行失败' END,
				COALESCE(NULLIF(rn.error, ''), NULLIF(rn.skill_name, ''), NULLIF(rn.model_name, ''), ''),
				COALESCE(a.name, ''), rn.started_at, '', rn.status
			FROM run rn
			JOIN task t ON t.id = rn.task_id
			JOIN project p ON p.id = t.project_id
			LEFT JOIN actor a ON a.id = rn.executor_actor_id
			WHERE rn.executor_kind <> 'reviewer'
			UNION ALL
			SELECT e.id, t.project_id, p.name, 'task',
				e.message, '', COALESCE(e.actor_name, ''), e.created_at, '', e.type
			FROM task_event e
			JOIN task t ON t.id = e.task_id
			JOIN project p ON p.id = t.project_id
		) ledger
		WHERE ($1 = '' OR project_id = $1)
		  AND EXISTS (SELECT 1 FROM project p2 WHERE p2.id = ledger.project_id AND p2.deleted_at IS NULL)
		  AND ($2::text[] IS NULL OR kind = ANY($2))
		  AND ($3::text[] IS NULL OR project_id = ANY($3))
		ORDER BY at DESC
		LIMIT $4`, projectID, kinds, projectIDs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]LedgerRow, 0, limit)
	for rows.Next() {
		var row LedgerRow
		if err := rows.Scan(&row.ID, &row.ProjectID, &row.ProjectName, &row.Kind, &row.Title,
			&row.Detail, &row.Actor, &row.At, &row.Level, &row.Status); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
