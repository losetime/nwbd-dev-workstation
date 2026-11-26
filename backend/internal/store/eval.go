package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// EvalCase 是一条回归用例（golden task）：固定输入 + 预期。
type EvalCase struct {
	ID           string
	Name         string
	Kind         string
	Description  string
	Input        []byte
	Expectations []byte
	Enabled      bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
	LastStatus   string
	LastScore    int
	LastRunAt    *time.Time
}

// EvalRun 是一次用例执行。
type EvalRun struct {
	ID               string
	CaseID           string
	CaseName         string
	Kind             string
	Status           string
	Score            int
	Checks           []byte
	Output           string
	Detail           string
	Input            []byte
	Expectations     []byte
	PromptTokens     int
	CompletionTokens int
	CostUSD          float64
	CreatedAt        time.Time
	StartedAt        *time.Time
	FinishedAt       *time.Time
}

// EvalCaseInput 新建用例。
type EvalCaseInput struct {
	Name         string
	Kind         string
	Description  string
	Input        []byte
	Expectations []byte
}

func jsonOrEmpty(raw []byte) []byte {
	if len(raw) == 0 {
		return []byte("{}")
	}
	return raw
}

// CreateEvalCase 新建一条回归用例。
func (s *Store) CreateEvalCase(ctx context.Context, in EvalCaseInput) (*EvalCase, error) {
	c := EvalCase{
		ID: NewID(), Name: in.Name, Kind: in.Kind, Description: in.Description,
		Input: jsonOrEmpty(in.Input), Expectations: jsonOrEmpty(in.Expectations), Enabled: true,
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO eval_case (id, name, kind, description, input, expectations)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb)
		RETURNING created_at, updated_at`,
		c.ID, c.Name, c.Kind, c.Description, string(c.Input), string(c.Expectations)).
		Scan(&c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// ListEvalCases 用例列表，带最近一次执行结果。
func (s *Store) ListEvalCases(ctx context.Context) ([]EvalCase, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.name, c.kind, c.description, c.input, c.expectations,
			c.enabled, c.created_at, c.updated_at,
			COALESCE(r.status, ''), COALESCE(r.score, 0), r.ran_at
		FROM eval_case c
		LEFT JOIN LATERAL (
			SELECT status, score, COALESCE(finished_at, started_at, created_at) AS ran_at
			FROM eval_run WHERE case_id = c.id ORDER BY created_at DESC LIMIT 1
		) r ON true
		ORDER BY c.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]EvalCase, 0, 16)
	for rows.Next() {
		var c EvalCase
		if err := rows.Scan(&c.ID, &c.Name, &c.Kind, &c.Description, &c.Input, &c.Expectations,
			&c.Enabled, &c.CreatedAt, &c.UpdatedAt, &c.LastStatus, &c.LastScore, &c.LastRunAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpdateEvalCase 全量更新用例内容。
func (s *Store) UpdateEvalCase(ctx context.Context, id string, in EvalCaseInput) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE eval_case SET name = $2, kind = $3, description = $4,
			input = $5::jsonb, expectations = $6::jsonb, updated_at = now()
		WHERE id = $1`,
		id, in.Name, in.Kind, in.Description, string(jsonOrEmpty(in.Input)), string(jsonOrEmpty(in.Expectations)))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// SetEvalCaseEnabled 启用 / 停用用例。
func (s *Store) SetEvalCaseEnabled(ctx context.Context, id string, enabled bool) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE eval_case SET enabled = $2, updated_at = now() WHERE id = $1`, id, enabled)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// DeleteEvalCase 删除用例及其执行记录。
func (s *Store) DeleteEvalCase(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM eval_case WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// QueueEvalRun 把一条启用的用例排入执行队列。
func (s *Store) QueueEvalRun(ctx context.Context, caseID string) (string, error) {
	var enabled bool
	err := s.pool.QueryRow(ctx, `SELECT enabled FROM eval_case WHERE id = $1`, caseID).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if err != nil {
		return "", err
	}
	if !enabled {
		return "", errors.New("用例已停用")
	}
	id := NewID()
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO eval_run (id, case_id, status) VALUES ($1, $2, '待执行')`, id, caseID); err != nil {
		return "", err
	}
	return id, nil
}

// ClaimEvalRun 认领一条待执行用例；20 分钟未完成的标记为错误，避免卡死。
func (s *Store) ClaimEvalRun(ctx context.Context) (*EvalRun, error) {
	_, _ = s.pool.Exec(ctx, `
		UPDATE eval_run SET status = '错误', detail = '执行超时', finished_at = now()
		WHERE status = '执行中' AND started_at < now() - interval '20 minutes'`)

	var id string
	err := s.pool.QueryRow(ctx, `
		UPDATE eval_run SET status = '执行中', started_at = now()
		WHERE id = (
			SELECT id FROM eval_run
			WHERE status = '待执行'
			ORDER BY created_at
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var r EvalRun
	err = s.pool.QueryRow(ctx, `
		SELECT r.id, r.case_id, c.name, c.kind, r.status, r.score, r.checks, r.output, r.detail,
			c.input, c.expectations, r.prompt_tokens, r.completion_tokens, r.cost_usd,
			r.created_at, r.started_at, r.finished_at
		FROM eval_run r JOIN eval_case c ON c.id = r.case_id
		WHERE r.id = $1`, id).
		Scan(&r.ID, &r.CaseID, &r.CaseName, &r.Kind, &r.Status, &r.Score, &r.Checks, &r.Output, &r.Detail,
			&r.Input, &r.Expectations, &r.PromptTokens, &r.CompletionTokens, &r.CostUSD,
			&r.CreatedAt, &r.StartedAt, &r.FinishedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// FinishEvalRun 写入用例执行结果。
func (s *Store) FinishEvalRun(
	ctx context.Context, id, status string, score int, checks []byte, output, detail string,
	promptTokens, completionTokens int, costUSD float64,
) error {
	if len(checks) == 0 {
		checks = []byte("[]")
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE eval_run SET status = $2, score = $3, checks = $4::jsonb, output = $5,
			detail = $6, prompt_tokens = $7, completion_tokens = $8, cost_usd = $9, finished_at = now()
		WHERE id = $1`,
		id, status, score, string(checks), truncateText(output, 20000), truncateText(detail, 1000),
		promptTokens, completionTokens, costUSD)
	return err
}

// ListEvalRuns 最近的用例执行记录。
func (s *Store) ListEvalRuns(ctx context.Context, caseID string, limit int) ([]EvalRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.case_id, c.name, c.kind, r.status, r.score, r.checks, r.output, r.detail,
			r.prompt_tokens, r.completion_tokens, r.cost_usd, r.created_at, r.started_at, r.finished_at
		FROM eval_run r JOIN eval_case c ON c.id = r.case_id
		WHERE ($1 = '' OR r.case_id = $1)
		ORDER BY r.created_at DESC LIMIT $2`, caseID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]EvalRun, 0, limit)
	for rows.Next() {
		var r EvalRun
		if err := rows.Scan(&r.ID, &r.CaseID, &r.CaseName, &r.Kind, &r.Status, &r.Score, &r.Checks,
			&r.Output, &r.Detail, &r.PromptTokens, &r.CompletionTokens, &r.CostUSD,
			&r.CreatedAt, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// EvalHealth 检查启用用例的最新结果是否全绿；没有执行记录的用例视为未验证。
func (s *Store) EvalHealth(ctx context.Context) (bool, []string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.name, COALESCE(r.status, '')
		FROM eval_case c
		LEFT JOIN LATERAL (
			SELECT status FROM eval_run WHERE case_id = c.id ORDER BY created_at DESC LIMIT 1
		) r ON true
		WHERE c.enabled
		ORDER BY c.created_at`)
	if err != nil {
		return false, nil, err
	}
	defer rows.Close()

	failures := make([]string, 0, 4)
	for rows.Next() {
		var name, status string
		if err := rows.Scan(&name, &status); err != nil {
			return false, nil, err
		}
		if status != "通过" {
			if status == "" {
				status = "未执行"
			}
			failures = append(failures, name+"（"+status+"）")
		}
	}
	if err := rows.Err(); err != nil {
		return false, nil, err
	}
	return len(failures) == 0, failures, nil
}

// GetEvalCaseStats 已完成的用例执行数与通过数。
func (s *Store) GetEvalCaseStats(ctx context.Context) (total, passed int, err error) {
	err = s.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE status = '通过')
		FROM eval_run WHERE status IN ('通过', '失败', '错误')`).Scan(&total, &passed)
	return total, passed, err
}
