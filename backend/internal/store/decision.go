package store

import (
	"context"
	"time"
)

// Decision 是智能体的提议/决策记录。
type Decision struct {
	ID             string
	AgentID        string
	AgentName      string
	EventID        string
	ProjectID      string
	ProjectName    string
	Action         string
	TargetType     string
	TargetID       string
	Title          string
	Reason         string
	Evidence       []byte
	Payload        []byte
	Status         string
	RiskLevel      string
	IdempotencyKey string
	ProposedAt     time.Time
	DecidedBy      string
	DecidedAt      *time.Time
	ExecutedAt     *time.Time
	Error          string
}

// DecisionInput 是写入提议的参数。
type DecisionInput struct {
	AgentID        string
	EventID        string
	ProjectID      string
	Action         string
	TargetType     string
	TargetID       string
	Title          string
	Reason         string
	Evidence       []byte
	Payload        []byte
	RiskLevel      string
	IdempotencyKey string
}

// CreateDecision 写入一条提议；幂等键重复时返回已存在的 ID。返回 (id, 是否新插入, error)。
func (s *Store) CreateDecision(ctx context.Context, in DecisionInput) (string, bool, error) {
	if in.RiskLevel == "" {
		in.RiskLevel = "L1"
	}
	evidence := in.Evidence
	if len(evidence) == 0 {
		evidence = []byte("{}")
	}
	payload := in.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	id := NewID()
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO decision (id, agent_id, event_id, project_id, action, target_type, target_id,
			title, reason, evidence, payload, risk_level, idempotency_key)
		VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), $5, $6, $7, $8, $9, $10::jsonb, $11::jsonb, $12, $13)
		ON CONFLICT (idempotency_key) DO NOTHING`,
		id, in.AgentID, in.EventID, in.ProjectID, in.Action, in.TargetType, in.TargetID,
		in.Title, in.Reason, string(evidence), string(payload), in.RiskLevel, in.IdempotencyKey)
	if err != nil {
		return "", false, err
	}
	if tag.RowsAffected() > 0 {
		return id, true, nil
	}
	var existing string
	if err := s.pool.QueryRow(ctx, `
		SELECT id FROM decision WHERE idempotency_key = $1`, in.IdempotencyKey).Scan(&existing); err != nil {
		return "", false, err
	}
	return existing, false, nil
}

const decisionColumns = `d.id, d.agent_id, COALESCE(a.name, ''), COALESCE(d.event_id, ''),
	COALESCE(d.project_id, ''), COALESCE(p.name, ''), d.action, d.target_type, d.target_id,
	d.title, d.reason, d.evidence, d.payload, d.status, d.risk_level, d.idempotency_key,
	d.proposed_at, COALESCE(d.decided_by, ''), d.decided_at, d.executed_at, COALESCE(d.error, '')`

func scanDecision(row interface{ Scan(...any) error }) (*Decision, error) {
	var d Decision
	if err := row.Scan(&d.ID, &d.AgentID, &d.AgentName, &d.EventID, &d.ProjectID, &d.ProjectName,
		&d.Action, &d.TargetType, &d.TargetID, &d.Title, &d.Reason, &d.Evidence, &d.Payload,
		&d.Status, &d.RiskLevel, &d.IdempotencyKey, &d.ProposedAt, &d.DecidedBy, &d.DecidedAt,
		&d.ExecutedAt, &d.Error); err != nil {
		return nil, err
	}
	return &d, nil
}

// ListDecisions 按状态取提议（空状态 = 全部）。
func (s *Store) ListDecisions(ctx context.Context, status string, limit int) ([]Decision, error) {
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	sql := `SELECT ` + decisionColumns + `
		FROM decision d
		LEFT JOIN actor a ON a.id = d.agent_id
		LEFT JOIN project p ON p.id = d.project_id
		WHERE (d.project_id IS NULL OR p.deleted_at IS NULL)`
	args := []any{limit}
	if status != "" {
		sql += ` AND d.status = $2`
		args = append(args, status)
	}
	sql += ` ORDER BY d.proposed_at DESC LIMIT $1`

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Decision, 0, limit)
	for rows.Next() {
		d, err := scanDecision(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

// SetDecisionStatus 更新提议状态（M0 仅记录，不执行动作）。
func (s *Store) SetDecisionStatus(ctx context.Context, id, status, actorID string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE decision SET status = $2, decided_by = NULLIF($3, ''), decided_at = now()
		WHERE id = $1 AND status = '提议'`, id, status, actorID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// GetDecision 按 ID 取一条提议。
func (s *Store) GetDecision(ctx context.Context, id string) (*Decision, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+decisionColumns+`
		FROM decision d
		LEFT JOIN actor a ON a.id = d.agent_id
		LEFT JOIN project p ON p.id = d.project_id
		WHERE d.id = $1 AND (d.project_id IS NULL OR p.deleted_at IS NULL)`, id)
	d, err := scanDecision(row)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// MarkDecisionExecuted 标记提议已执行。
func (s *Store) MarkDecisionExecuted(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE decision SET status = '已执行', executed_at = now(), error = ''
		WHERE id = $1`, id)
	return err
}

// MarkDecisionFailed 标记提议执行失败。
func (s *Store) MarkDecisionFailed(ctx context.Context, id, message string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE decision SET status = '失败', error = $2
		WHERE id = $1`, id, truncateText(message, 500))
	return err
}

// AutoApproveDecision 策略自动批准（L1）。
func (s *Store) AutoApproveDecision(ctx context.Context, id, decidedBy string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE decision SET status = '已批准', decided_by = NULLIF($2, ''), decided_at = now()
		WHERE id = $1 AND status = '提议'`, id, decidedBy)
	return err
}

// StageBatchApproved 判断某阶段「生成其余任务」的提议是否已经批准（含已执行）。
// 项目策划阶段的任务只在部门经理批准后生成；批准之后补人重试时不再拦截。
func (s *Store) StageBatchApproved(ctx context.Context, projectID, stage string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM decision
			WHERE project_id = $1 AND action = 'stage.tasks_generate'
			  AND target_id = $2 AND status IN ('已批准', '已执行')
		)`, projectID, stage).Scan(&ok)
	return ok, err
}

// ListProjectDecisions 项目下的提议（空状态 = 全部）。
func (s *Store) ListProjectDecisions(ctx context.Context, projectID, status string, limit int) ([]Decision, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	sql := `SELECT ` + decisionColumns + `
		FROM decision d
		LEFT JOIN actor a ON a.id = d.agent_id
		LEFT JOIN project p ON p.id = d.project_id
		WHERE d.project_id = $1`
	args := []any{projectID, limit}
	if status != "" {
		sql += ` AND d.status = $3`
		args = append(args, status)
	}
	sql += ` ORDER BY d.proposed_at DESC LIMIT $2`

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Decision, 0, limit)
	for rows.Next() {
		d, err := scanDecision(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}
