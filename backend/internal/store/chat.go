package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ChatMessage 是一条任务对话消息。
type ChatMessage struct {
	ID            string
	TaskID        string
	Role          string
	Source        string
	Content       string
	JobID         string
	CreatedBy     string
	CreatedByName string
	CreatedAt     time.Time
	JobStatus     string
	JobError      string
	Route         string
}

// ChatJob 是一次对话执行。
type ChatJob struct {
	ID        string
	TaskID    string
	MessageID string
	Kind      string
	Status    string
	Error     string
	CreatedAt time.Time
}

// ListChatMessages 任务的对话消息（含每条消息的执行状态）。
func (s *Store) ListChatMessages(ctx context.Context, taskID string, limit int) ([]ChatMessage, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT m.id, m.task_id, m.role, m.source, m.content, COALESCE(m.job_id, ''),
			COALESCE(m.created_by, ''), COALESCE(u.name, ''), m.created_at,
			COALESCE(j.status, ''), COALESCE(j.error, ''), COALESCE(m.meta->>'route', '')
		FROM task_message m
		LEFT JOIN app_user u ON u.id = m.created_by
		LEFT JOIN task_chat_job j ON j.id = m.job_id
		WHERE m.task_id = $1
		ORDER BY m.created_at
		LIMIT $2`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ChatMessage, 0, limit)
	for rows.Next() {
		var m ChatMessage
		if err := rows.Scan(&m.ID, &m.TaskID, &m.Role, &m.Source, &m.Content, &m.JobID,
			&m.CreatedBy, &m.CreatedByName, &m.CreatedAt, &m.JobStatus, &m.JobError, &m.Route); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CreateChatMessage 写入一条用户消息和一个待执行 job；同一任务有未完成的 job 时拒绝。
func (s *Store) CreateChatMessage(ctx context.Context, taskID, content, userID string) (string, string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var busy bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM task_chat_job WHERE task_id = $1 AND status IN ('排队', '运行中'))`,
		taskID).Scan(&busy); err != nil {
		return "", "", err
	}
	if busy {
		return "", "", ErrChatBusy
	}

	messageID := NewID()
	if _, err := tx.Exec(ctx, `
		INSERT INTO task_message (id, task_id, role, source, content, created_by)
		VALUES ($1, $2, 'user', 'chat', $3, NULLIF($4, ''))`,
		messageID, taskID, content, userID); err != nil {
		return "", "", err
	}
	jobID := NewID()
	if _, err := tx.Exec(ctx, `
		INSERT INTO task_chat_job (id, task_id, message_id) VALUES ($1, $2, $3)`,
		jobID, taskID, messageID); err != nil {
		return "", "", err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE task_message SET job_id = $2 WHERE id = $1`, messageID, jobID); err != nil {
		return "", "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", "", err
	}
	return messageID, jobID, nil
}

// ErrChatBusy 同一任务已有未完成的对话任务。
var ErrChatBusy = errors.New("任务正在对话中")

// ClaimChatJob 认领一条排队中的对话任务；超时未完成的先标失败。
func (s *Store) ClaimChatJob(ctx context.Context, lease time.Duration) (*ChatJob, *BoardTask, error) {
	if lease <= 0 {
		lease = 20 * time.Minute
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE task_chat_job SET status = '失败', error = '对话超时', finished_at = now()
		WHERE status = '运行中' AND claimed_at IS NOT NULL AND claimed_at < now() - $1::interval`,
		intervalText(lease))

	var id string
	err := s.pool.QueryRow(ctx, `
		UPDATE task_chat_job SET status = '运行中', claimed_at = now()
		WHERE id = (
			SELECT id FROM task_chat_job WHERE status = '排队'
			ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED
		)
		RETURNING id`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}

	var job ChatJob
	if err := s.pool.QueryRow(ctx, `
		SELECT id, task_id, COALESCE(message_id, ''), kind, status, COALESCE(error, ''), created_at
		FROM task_chat_job WHERE id = $1`, id).
		Scan(&job.ID, &job.TaskID, &job.MessageID, &job.Kind, &job.Status, &job.Error, &job.CreatedAt); err != nil {
		return nil, nil, err
	}
	task, err := s.GetBoardTask(ctx, job.TaskID)
	if err != nil || task == nil {
		_ = s.FinishChatJob(ctx, job.ID, "失败", "任务不存在", "", nil)
		return nil, nil, err
	}
	return &job, task, nil
}

// FinishChatJob 结束对话任务；成功时写入 assistant 消息。
func (s *Store) FinishChatJob(ctx context.Context, jobID, status, errText, reply string, meta map[string]any) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var taskID string
	if err := tx.QueryRow(ctx, `SELECT task_id FROM task_chat_job WHERE id = $1`, jobID).Scan(&taskID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE task_chat_job SET status = $2, error = $3, finished_at = now() WHERE id = $1`,
		jobID, status, truncateText(errText, 500)); err != nil {
		return err
	}
	if status == "成功" && reply != "" {
		rawMeta, _ := json.Marshal(meta)
		if _, err := tx.Exec(ctx, `
			INSERT INTO task_message (id, task_id, role, source, content, job_id, meta)
			VALUES ($1, $2, 'assistant', 'chat', $3, $4, $5::jsonb)`,
			NewID(), taskID, reply, jobID, string(rawMeta)); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// AppendExecutionMessage 记录一次 agent 执行的结果，供对话查看。
func (s *Store) AppendExecutionMessage(ctx context.Context, taskID, content string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO task_message (id, task_id, role, source, content, created_by)
		VALUES ($1, $2, 'assistant', 'execution', $3, NULL)`, NewID(), taskID, truncateText(content, 4000))
	return err
}

// SetChatSession 记录任务的 OpenCode 会话 id。
func (s *Store) SetChatSession(ctx context.Context, taskID, sessionID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE task SET chat_session_id = $2 WHERE id = $1`, taskID, sessionID)
	return err
}

// ChatSession 读取任务会话 id（可能为空）。
func (s *Store) ChatSession(ctx context.Context, taskID string) (string, error) {
	var sid string
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(chat_session_id, '') FROM task WHERE id = $1`, taskID).Scan(&sid)
	return sid, err
}

func intervalText(d time.Duration) string {
	return fmt.Sprintf("%d seconds", int(d.Seconds()))
}

// CreateSaveChatJob 让 runner 把对话工作区的产出保存为任务产出。
func (s *Store) CreateSaveChatJob(ctx context.Context, taskID string) (string, error) {
	var busy bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM task_chat_job WHERE task_id = $1 AND status IN ('排队', '运行中'))`,
		taskID).Scan(&busy); err != nil {
		return "", err
	}
	if busy {
		return "", ErrChatBusy
	}
	id := NewID()
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO task_chat_job (id, task_id, kind) VALUES ($1, $2, 'save')`, id, taskID); err != nil {
		return "", err
	}
	return id, nil
}

// GetChatMessageContent 取一条消息正文。
func (s *Store) GetChatMessageContent(ctx context.Context, id string) (string, error) {
	var content string
	err := s.pool.QueryRow(ctx, `SELECT content FROM task_message WHERE id = $1`, id).Scan(&content)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return content, err
}

// ChatTaskRef 用于清理对话工作区。
type ChatTaskRef struct {
	ID     string
	Status string
}

// ListChatSessionTasks 有对话会话的任务及状态。
func (s *Store) ListChatSessionTasks(ctx context.Context) ([]ChatTaskRef, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, status FROM task WHERE COALESCE(chat_session_id, '') <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ChatTaskRef, 0, 16)
	for rows.Next() {
		var ref ChatTaskRef
		if err := rows.Scan(&ref.ID, &ref.Status); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// HasChatOutput 任务是否有对话工作区（由 runner 本地判断，这里只占位文档）。

// ChatBusy 任务是否有排队/运行中的对话任务。
func (s *Store) ChatBusy(ctx context.Context, taskID string) (bool, error) {
	var busy bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM task_chat_job WHERE task_id = $1 AND status IN ('排队', '运行中'))`,
		taskID).Scan(&busy)
	return busy, err
}
