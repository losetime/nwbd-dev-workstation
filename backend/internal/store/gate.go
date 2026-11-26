package store

import (
	"context"
	"time"
)

// Gate 是阶段门禁的评估结果（每个项目每个阶段一条）。
type Gate struct {
	ID        string
	ProjectID string
	StageKey  string
	Status    string
	RiskLevel string
	Criteria  []byte
	Result    []byte
	UpdatedAt time.Time
}

// UpsertGate 写入或更新阶段门禁结果。
func (s *Store) UpsertGate(
	ctx context.Context, projectID, stageKey, status, riskLevel string,
	criteria, result []byte,
) (string, error) {
	if len(criteria) == 0 {
		criteria = []byte("{}")
	}
	if len(result) == 0 {
		result = []byte("{}")
	}
	var id string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO gate (id, project_id, stage_key, status, risk_level, criteria, result, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7::jsonb, now())
		ON CONFLICT (project_id, stage_key) DO UPDATE SET
			status = EXCLUDED.status,
			risk_level = EXCLUDED.risk_level,
			criteria = EXCLUDED.criteria,
			result = EXCLUDED.result,
			updated_at = now()
		RETURNING id`,
		NewID(), projectID, stageKey, status, riskLevel, string(criteria), string(result)).Scan(&id)
	return id, err
}

// ListGates 项目的所有阶段门禁。
func (s *Store) ListGates(ctx context.Context, projectID string) ([]Gate, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, project_id, stage_key, status, risk_level, criteria, result, updated_at
		FROM gate WHERE project_id = $1 ORDER BY updated_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Gate, 0, 8)
	for rows.Next() {
		var g Gate
		if err := rows.Scan(&g.ID, &g.ProjectID, &g.StageKey, &g.Status, &g.RiskLevel,
			&g.Criteria, &g.Result, &g.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// StageTask 是门禁评估需要的阶段任务信息。
type StageTask struct {
	ID            string
	Name          string
	TaskTypeCode  string
	Status        string
	ReviewStatus  string
	ResultSummary string
	Artifacts     int
}

// StageTaskStatus 取某阶段全部任务（不含已取消）。
func (s *Store) StageTaskStatus(ctx context.Context, projectID, stage string) ([]StageTask, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.name, COALESCE(t.task_type_code, ''), t.status,
			COALESCE(t.review_status, ''), COALESCE(t.result_summary, ''),
			(SELECT count(*) FROM task_artifact a WHERE a.task_id = t.id)
		FROM task t
		WHERE t.project_id = $1 AND t.stage = $2 AND t.status <> '已取消'
		ORDER BY t.created_at`, projectID, stage)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]StageTask, 0, 8)
	for rows.Next() {
		var t StageTask
		if err := rows.Scan(&t.ID, &t.Name, &t.TaskTypeCode, &t.Status,
			&t.ReviewStatus, &t.ResultSummary, &t.Artifacts); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
