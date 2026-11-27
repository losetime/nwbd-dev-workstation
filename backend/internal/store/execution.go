package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ClaimAgentTask 认领一条由智能体执行的任务：置为进行中、attempt+1、写认领时间。
// 30 分钟租约，崩溃后可被重新认领。
func (s *Store) ClaimAgentTask(ctx context.Context, agentID string) (*BoardTask, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
		UPDATE task SET
			executor_claimed_at = now(),
			status = CASE WHEN status = '未开始' THEN '进行中' ELSE status END,
			agent_state = '执行中',
			attempt_count = attempt_count + 1,
			updated_at = now()
		WHERE id = (
			SELECT id FROM task
			WHERE executor_actor_id = $1
			  AND status IN ('未开始', '进行中', '已延期')
			  AND COALESCE(review_status, '') = ''
			  AND COALESCE(agent_state, '') IN ('', '待执行')
			  AND (executor_claimed_at IS NULL OR executor_claimed_at < now() - interval '30 minutes')
			ORDER BY created_at
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id`, agentID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetBoardTask(ctx, id)
}

// ReleaseAgentTask 释放认领并记录错误（保留进行中状态，下一轮重试）。
func (s *Store) ReleaseAgentTask(ctx context.Context, taskID, message string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET executor_claimed_at = NULL, executor_error = $2,
			agent_state = CASE WHEN agent_state = '执行中' THEN '待执行' ELSE agent_state END,
			updated_at = now()
		WHERE id = $1`, taskID, truncateText(message, 500))
	return err
}

// DeferAgentTask 保留认领 30 分钟再重试，避免模型故障时每 5 秒重试。
func (s *Store) DeferAgentTask(ctx context.Context, taskID, message string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET executor_claimed_at = now(), executor_error = $2,
			agent_state = CASE WHEN agent_state = '执行中' THEN '待执行' ELSE agent_state END,
			updated_at = now()
		WHERE id = $1`, taskID, truncateText(message, 500))
	return err
}

// ClearAgentTask 清除认领与错误（执行成功后）。
func (s *Store) ClearAgentTask(ctx context.Context, taskID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET executor_claimed_at = NULL, executor_error = '', agent_state = '',
			updated_at = now()
		WHERE id = $1`, taskID)
	return err
}

// RunInput 是一次平台执行的参数。
type RunInput struct {
	TaskID          string
	Attempt         int
	ExecutorActorID string
	ModelProvider   string
	ModelName       string
}

// StartRun 创建执行记录；同一任务已有活跃 run 时先清理超时的。
func (s *Store) StartRun(ctx context.Context, in RunInput) (string, error) {
	_, _ = s.pool.Exec(ctx, `
		UPDATE run SET status = '失败', error = '执行超时', finished_at = now()
		WHERE task_id = $1 AND status IN ('排队', '运行中') AND lease_until IS NOT NULL AND lease_until < now()`,
		in.TaskID)

	id := NewID()
	_, err := s.pool.Exec(ctx, `
		INSERT INTO run (id, task_id, attempt, executor_actor_id, executor_kind,
			model_provider, model_name, status, lease_until)
		VALUES ($1, $2, $3, NULLIF($4, ''), 'agent', $5, $6, '运行中', $7)`,
		id, in.TaskID, in.Attempt, in.ExecutorActorID, in.ModelProvider, in.ModelName,
		time.Now().Add(15*time.Minute))
	if err != nil {
		return "", err
	}
	return id, nil
}

// FinishRun 结束执行记录。
func (s *Store) FinishRun(
	ctx context.Context, id, status string,
	promptTokens, completionTokens int, costUSD float64, errText string,
) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE run SET status = $2, prompt_tokens = $3, completion_tokens = $4,
			cost_usd = $5, error = $6, finished_at = now()
		WHERE id = $1`, id, status, promptTokens, completionTokens, costUSD, truncateText(errText, 500))
	return err
}

// AddArtifactWithContent 保存平台生成的产出（文件本体在平台，不依赖文件管理）。
// meta 记录生成时用到的知识引用（[K1]…），复核时按同一编号核对。
func (s *Store) AddArtifactWithContent(
	ctx context.Context, taskID string, attempt int, fmFileID, name, folder, contentType string,
	size int64, content []byte, userID string, meta []byte,
) (*TaskArtifact, error) {
	art := TaskArtifact{
		ID: NewID(), TaskID: taskID, FMFileID: fmFileID, Name: name, Folder: folder,
		SizeBytes: size, ContentType: contentType, Attempt: attempt, CreatedAt: time.Now(),
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO task_artifact (id, task_id, fm_file_id, name, folder, size_bytes, content_type, uploaded_by, attempt, meta)
		VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), NULLIF($8, ''), $9, $10::jsonb)`,
		art.ID, taskID, fmFileID, name, folder, size, contentType, userID, attempt, string(jsonOrEmpty(meta))); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO task_artifact_blob (artifact_id, content) VALUES ($1, $2)`, art.ID, content); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &art, nil
}

// GetArtifactContent 取平台保存的产出原文。
func (s *Store) GetArtifactContent(ctx context.Context, artifactID string) ([]byte, error) {
	var content []byte
	err := s.pool.QueryRow(ctx, `SELECT content FROM task_artifact_blob WHERE artifact_id = $1`, artifactID).Scan(&content)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return content, err
}

// FindTaskByTypeName 按项目 + 类型 + 名称找未取消的任务（周报去重）。
func (s *Store) FindTaskByTypeName(ctx context.Context, projectID, typeCode, name string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
		SELECT id FROM task
		WHERE project_id = $1 AND task_type_code = $2 AND name = $3 AND status <> '已取消'
		ORDER BY created_at DESC LIMIT 1`, projectID, typeCode, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// LatestCompletedBoardTaskByType 取某类型最近一次完成的任务（周报引用上周）。
func (s *Store) LatestCompletedBoardTaskByType(ctx context.Context, projectID, typeCode string) (*BoardTask, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
		SELECT id FROM task
		WHERE project_id = $1 AND task_type_code = $2 AND status = '已完成'
		ORDER BY finished_at DESC NULLS LAST, created_at DESC LIMIT 1`, projectID, typeCode).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetBoardTask(ctx, id)
}

// WeekProjectHours 项目某周工时合计。
func (s *Store) WeekProjectHours(ctx context.Context, projectID string, start, end time.Time) (float64, error) {
	var total float64
	err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(sum(hours), 0) FROM timesheet
		WHERE project_id = $1 AND work_date >= $2 AND work_date < $3`, projectID, start, end).Scan(&total)
	return total, err
}
