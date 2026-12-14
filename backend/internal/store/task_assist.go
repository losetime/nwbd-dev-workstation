package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// 辅助任务状态。
const (
	TaskAssistPending = "待执行"
	TaskAssistRunning = "执行中"
	TaskAssistDone    = "已完成"
	TaskAssistFailed  = "失败"
)

// 辅助任务类型。
const (
	TaskAssistKindProcurementReview = "procurement_review"
)

// TaskAssist 是挂在任务下的辅助任务（如采购结果智能核对）。
// 输入/结果是二进制大字段，接口层不应原样返回。
type TaskAssist struct {
	ID                string
	TaskID            string
	Kind              string
	SkillName         string
	SourceType        string
	SourceEventID     string
	Status            string
	InputResultName   string
	InputResult       []byte
	InputContractName string
	InputContract     []byte
	InputPlanName     string
	InputPlan         []byte
	ResultFileName    string
	ResultContent     []byte
	Summary           []byte
	Error             string
	CreatedAt         time.Time
	UpdatedAt         time.Time
	FinishedAt        *time.Time
}

// TaskAssistInput 是一次辅助任务的输入。
type TaskAssistInput struct {
	TaskID            string
	Kind              string
	SkillName         string
	SourceType        string
	SourceEventID     string
	Status            string
	InputResultName   string
	InputResult       []byte
	InputContractName string
	InputContract     []byte
	InputPlanName     string
	InputPlan         []byte
	// Error / Summary 只在准备阶段直接落失败记录时使用；正常任务留空。
	Error   string
	Summary []byte
}

const taskAssistColumns = `id, task_id, kind, skill_name, source_type, source_event_id, status,
	input_result_name, input_result, input_contract_name, input_contract,
	input_plan_name, input_plan, result_file_name, result_content,
	summary, error, created_at, updated_at, finished_at`

func scanTaskAssist(row pgx.Row) (TaskAssist, error) {
	var a TaskAssist
	err := row.Scan(&a.ID, &a.TaskID, &a.Kind, &a.SkillName, &a.SourceType, &a.SourceEventID, &a.Status,
		&a.InputResultName, &a.InputResult, &a.InputContractName, &a.InputContract,
		&a.InputPlanName, &a.InputPlan, &a.ResultFileName, &a.ResultContent,
		&a.Summary, &a.Error, &a.CreatedAt, &a.UpdatedAt, &a.FinishedAt)
	return a, err
}

// UpsertTaskAssist 按 task_id + kind 覆盖旧辅助任务：
// 输入、状态和来源全部替换，旧结果/错误/完成时间清空，只保留最新一次。
func (s *Store) UpsertTaskAssist(ctx context.Context, in TaskAssistInput) (*TaskAssist, error) {
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = TaskAssistPending
	}
	summary := "{}"
	if len(in.Summary) > 0 && json.Valid(in.Summary) {
		summary = string(in.Summary)
	}
	row := s.pool.QueryRow(ctx, `
		INSERT INTO task_assist_task (
			id, task_id, kind, skill_name, source_type, source_event_id, status,
			input_result_name, input_result, input_contract_name, input_contract,
			input_plan_name, input_plan, result_file_name, result_content,
			summary, error, created_at, updated_at, finished_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,'',NULL,$14::jsonb,$15,now(),now(),NULL)
		ON CONFLICT (task_id, kind) DO UPDATE SET
			skill_name = EXCLUDED.skill_name,
			source_type = EXCLUDED.source_type,
			source_event_id = EXCLUDED.source_event_id,
			status = EXCLUDED.status,
			input_result_name = EXCLUDED.input_result_name,
			input_result = EXCLUDED.input_result,
			input_contract_name = EXCLUDED.input_contract_name,
			input_contract = EXCLUDED.input_contract,
			input_plan_name = EXCLUDED.input_plan_name,
			input_plan = EXCLUDED.input_plan,
			result_file_name = '',
			result_content = NULL,
			summary = EXCLUDED.summary,
			error = EXCLUDED.error,
			finished_at = NULL,
			updated_at = now()
		RETURNING `+taskAssistColumns,
		NewID(), in.TaskID, in.Kind, truncateText(in.SkillName, 120),
		truncateText(in.SourceType, 40), truncateText(in.SourceEventID, 120), status,
		truncateText(in.InputResultName, 255), in.InputResult,
		truncateText(in.InputContractName, 255), in.InputContract,
		truncateText(in.InputPlanName, 255), in.InputPlan,
		summary, truncateText(in.Error, 4000),
	)
	a, err := scanTaskAssist(row)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// GetTaskAssist 取任务下指定类型的最新辅助任务；不存在返回 (nil, nil)。
func (s *Store) GetTaskAssist(ctx context.Context, taskID, kind string) (*TaskAssist, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT `+taskAssistColumns+`
		FROM task_assist_task
		WHERE task_id = $1 AND kind = $2`, taskID, kind)
	a, err := scanTaskAssist(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// ClaimTaskAssist 认领一条待执行辅助任务并置为执行中；没有任务时返回 (nil, nil)。
func (s *Store) ClaimTaskAssist(ctx context.Context) (*TaskAssist, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	row := tx.QueryRow(ctx, `
		SELECT `+taskAssistColumns+`
		FROM task_assist_task
		WHERE status = $1
		ORDER BY created_at
		LIMIT 1
		FOR UPDATE SKIP LOCKED`, TaskAssistPending)
	a, err := scanTaskAssist(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE task_assist_task
		SET status = $2, updated_at = now()
		WHERE id = $1`, a.ID, TaskAssistRunning); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	a.Status = TaskAssistRunning
	a.UpdatedAt = time.Now()
	return &a, nil
}

// ResetRunningTaskAssist 把 runner 重启前残留的「执行中」辅助任务放回待执行。
func (s *Store) ResetRunningTaskAssist(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE task_assist_task
		SET status = $1, updated_at = now()
		WHERE status = $2`, TaskAssistPending, TaskAssistRunning)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ErrTaskAssistStale 表示执行期间又来了新的比价事件，旧结果被丢弃。
var ErrTaskAssistStale = errors.New("辅助任务已更新，旧执行结果已丢弃")

// FinishTaskAssist 写回执行结果；只有仍处于「执行中」的记录才允许写回，
// 避免新的比价事件覆盖后，旧沙箱结果又把最新记录盖掉。summary 非法或为空时写 {}。
func (s *Store) FinishTaskAssist(
	ctx context.Context, id, status, resultName string, result []byte, summary []byte, errText string,
) error {
	summaryText := "{}"
	if len(summary) > 0 && json.Valid(summary) {
		summaryText = string(summary)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE task_assist_task
		SET status = $2::varchar,
			result_file_name = $3,
			result_content = $4,
			summary = $5::jsonb,
			error = $6,
			updated_at = now(),
			finished_at = CASE WHEN $2::text IN ($7::text, $8::text) THEN now() ELSE finished_at END
		WHERE id = $1 AND status = $9`,
		id, status, truncateText(resultName, 255), result, summaryText,
		truncateText(errText, 4000), TaskAssistDone, TaskAssistFailed, TaskAssistRunning)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrTaskAssistStale
	}
	return nil
}

// FailTaskAssist 把辅助任务标记为失败。
func (s *Store) FailTaskAssist(
	ctx context.Context, id, errText string, summary []byte,
) error {
	return s.FinishTaskAssist(ctx, id, TaskAssistFailed, "", nil, summary, errText)
}
