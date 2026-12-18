package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// ClaimAgentTask 认领一条 agent 执行的任务：置为进行中、attempt+1、写认领时间和执行者。
// runner 必须先有空闲槽位再调用，避免认领后排队。租约到期后可被重新认领。
func (s *Store) ClaimAgentTask(ctx context.Context, agentID string, lease time.Duration) (*BoardTask, error) {
	if lease <= 0 {
		lease = 30 * time.Minute
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id string
	err = tx.QueryRow(ctx, `
		UPDATE task SET
			executor_claimed_at = now(),
			executor_actor_id = $1,
			status = CASE WHEN status = '未开始' THEN '进行中' ELSE status END,
			agent_state = '执行中',
			attempt_count = attempt_count + 1,
			updated_at = now()
		WHERE id = (
			SELECT id FROM task
			WHERE COALESCE(execution_mode, 'agent') = 'agent'
			  AND project_id IN (SELECT id FROM project WHERE deleted_at IS NULL)
			  AND status IN ('未开始', '进行中', '已延期')
			  AND COALESCE(review_status, '') = ''
			  AND COALESCE(agent_state, '') IN ('', '待执行')
			  AND (executor_claimed_at IS NULL OR executor_claimed_at < now() - $2::interval)
			ORDER BY created_at
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id`, agentID, fmt.Sprintf("%d seconds", int(lease.Seconds()))).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := s.enqueueOATaskStatusTx(ctx, tx, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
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

// FailAgentTask 停止自动重试，任务停在「执行失败」等人工处理。
func (s *Store) FailAgentTask(ctx context.Context, taskID, message string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET executor_claimed_at = NULL, executor_error = $2,
			agent_state = '执行失败', updated_at = now()
		WHERE id = $1`, taskID, truncateText(message, 500))
	return err
}

// CountRecentFailures 统计任务最近一段时间内失败的执行次数，用于判断是否停止自动重试。
func (s *Store) CountRecentFailures(ctx context.Context, taskID string, window time.Duration) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM run
		WHERE task_id = $1 AND status = '失败' AND finished_at > now() - $2::interval`,
		taskID, fmt.Sprintf("%d seconds", int(window.Seconds()))).Scan(&count)
	return count, err
}

// RunInput 是一次平台执行的参数。
type RunInput struct {
	TaskID          string
	Attempt         int
	ExecutorActorID string
	ModelProvider   string
	ModelName       string
	// 技能执行：记录本次实际使用的技能包版本与沙箱容器。
	SkillName    string
	SkillVersion int
	SkillSHA     string
	SandboxID    string
	// Lease 是认领租约；技能任务耗时长，需要放大。
	Lease time.Duration
	// Kind 是执行记录类型：agent（执行）/ reviewer（复核）。
	Kind string
}

// StartRun 创建执行记录；同一任务已有活跃 run 时先清理超时的。
func (s *Store) StartRun(ctx context.Context, in RunInput) (string, error) {
	_, _ = s.pool.Exec(ctx, `
		UPDATE run SET status = '失败', error = '执行超时', finished_at = now()
		WHERE task_id = $1 AND status IN ('排队', '运行中') AND lease_until IS NOT NULL AND lease_until < now()`,
		in.TaskID)

	lease := in.Lease
	if lease <= 0 {
		lease = 15 * time.Minute
	}
	kind := in.Kind
	if kind == "" {
		kind = "agent"
	}
	id := NewID()
	_, err := s.pool.Exec(ctx, `
		INSERT INTO run (id, task_id, attempt, executor_actor_id, executor_kind,
			model_provider, model_name, status, lease_until,
			skill_name, skill_version, skill_sha, sandbox_id)
		VALUES ($1, $2, $3, NULLIF($4, ''), $5, $6, $7, '运行中', $8,
			$9, NULLIF($10, 0), $11, $12)`,
		id, in.TaskID, in.Attempt, in.ExecutorActorID, kind, in.ModelProvider, in.ModelName,
		time.Now().Add(lease), in.SkillName, in.SkillVersion, in.SkillSHA, in.SandboxID)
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
			cost_usd = $5, error = $6, finished_at = now(), heartbeat_at = NULL
		WHERE id = $1`, id, status, promptTokens, completionTokens, costUSD, truncateText(errText, 500))
	return err
}

// UpdateRunProgress 写入执行进度（runner 心跳），供待办页执行监控读取。
func (s *Store) UpdateRunProgress(ctx context.Context, id, text string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE run SET progress_text = $2, heartbeat_at = now()
		WHERE id = $1 AND status = '运行中'`, id, truncateText(text, 300))
	return err
}

// TouchRun 只刷新运行心跳，不改进度文本。
func (s *Store) TouchRun(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE run SET heartbeat_at = now()
		WHERE id = $1 AND status = '运行中'`, id)
	return err
}

// SaveRunLog 保存执行日志尾部，workspace 清理后仍可排查。
// FailAllActiveRuns runner 启动时清理残留的排队/运行中执行记录，
// 避免重启后旧记录占用「同一任务只能有一个活动执行」的唯一约束。
func (s *Store) FailAllActiveRuns(ctx context.Context, message string) (int, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE run SET status = '失败', error = $1, finished_at = now()
		WHERE finished_at IS NULL AND status IN ('排队', '运行中')`, message)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s *Store) SaveRunLog(ctx context.Context, id, log string) error {
	if len(log) > 8192 {
		log = log[len(log)-8192:]
	}
	_, err := s.pool.Exec(ctx, `UPDATE run SET log_tail = $2 WHERE id = $1`, id, log)
	return err
}

// ExecutionRow 是一次执行的展示数据。
type ExecutionRow struct {
	RunID       string
	TaskID      string
	TaskName    string
	ProjectID   string
	ProjectName string
	Status      string
	Actor       string
	ModelName   string
	SkillName   string
	Progress    string
	LogTail     string
	Error       string
	Attempt     int
	StartedAt   time.Time
	FinishedAt  *time.Time
	HeartbeatAt *time.Time
}

// ListRunningExecutions 正在执行的记录（按开始时间）。
func (s *Store) ListRunningExecutions(ctx context.Context, projectIDs []string, limit int) ([]ExecutionRow, error) {
	return s.listExecutions(ctx, projectIDs, "r.status = '运行中'", limit)
}

// ListRecentExecutions 最近的执行记录（运行中 + 已结束）。
func (s *Store) ListRecentExecutions(ctx context.Context, projectIDs []string, limit int) ([]ExecutionRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	return s.listExecutions(ctx, projectIDs, "1=1", limit)
}

func (s *Store) listExecutions(ctx context.Context, projectIDs []string, where string, limit int) ([]ExecutionRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	query := `
		SELECT r.id, t.id, t.name, p.id, p.name, r.status,
			COALESCE(a.name, ''), COALESCE(r.model_name, ''), COALESCE(r.skill_name, ''),
			COALESCE(r.progress_text, ''), COALESCE(r.log_tail, ''), COALESCE(r.error, ''),
			r.started_at, r.finished_at, r.heartbeat_at, r.attempt
		FROM run r
		JOIN task t ON t.id = r.task_id
		JOIN project p ON p.id = t.project_id
		LEFT JOIN actor a ON a.id = r.executor_actor_id
		WHERE r.executor_kind <> 'reviewer' AND p.deleted_at IS NULL AND ` + where
	args := []any{}
	if projectIDs != nil {
		query += ` AND t.project_id = ANY($1)`
		args = append(args, projectIDs)
	}
	query += ` ORDER BY (r.status = '运行中') DESC, r.started_at DESC LIMIT $` + strconv.Itoa(len(args)+1)
	args = append(args, limit)

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ExecutionRow, 0, limit)
	for rows.Next() {
		var row ExecutionRow
		if err := rows.Scan(&row.RunID, &row.TaskID, &row.TaskName, &row.ProjectID, &row.ProjectName,
			&row.Status, &row.Actor, &row.ModelName, &row.SkillName, &row.Progress, &row.LogTail, &row.Error,
			&row.StartedAt, &row.FinishedAt, &row.HeartbeatAt, &row.Attempt); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// AddArtifactWithContent 保存平台生成的产出（文件本体在平台，不依赖文件管理）。
// meta 记录生成时用到的知识引用（[K1]…），复核时按同一编号核对。
func (s *Store) AddArtifactWithContent(
	ctx context.Context, taskID string, attempt int, name, folder, contentType string,
	size int64, content []byte, userID string, meta []byte,
) (*TaskArtifact, error) {
	name = TimestampedArtifactName(name, time.Now())
	art := TaskArtifact{
		ID: NewID(), TaskID: taskID, Name: name, Folder: folder,
		SizeBytes: size, ContentType: contentType, Attempt: attempt, CreatedAt: time.Now(),
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO task_artifact (id, task_id, name, folder, size_bytes, content_type, uploaded_by, attempt, meta)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''), $8, $9::jsonb)`,
		art.ID, taskID, name, folder, size, contentType, userID, attempt, string(jsonOrEmpty(meta))); err != nil {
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
		WHERE project_id = $1 AND task_type_code = $2 AND name = $3 AND status <> '已废弃'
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
