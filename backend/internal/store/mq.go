package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// OutboxInsert 是一条待写入事务性发件箱的消息。
type OutboxInsert struct {
	EventKey    string
	EventType   string
	TargetQueue string
	Payload     []byte
}

// OutboxMessage 是中继认领到的一条发件箱消息。
type OutboxMessage struct {
	ID          string
	EventKey    string
	EventType   string
	TargetQueue string
	Payload     []byte
	Attempts    int
	CreatedAt   time.Time
}

func insertOutboxTx(ctx context.Context, tx pgx.Tx, in OutboxInsert) error {
	if in.EventKey == "" || in.EventType == "" || in.TargetQueue == "" || len(in.Payload) == 0 {
		return fmt.Errorf("发件箱消息字段不完整")
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO mq_outbox (id, event_key, event_type, target_queue, payload)
		VALUES ($1, $2, $3, $4, $5::jsonb)
		ON CONFLICT (event_key, target_queue) DO NOTHING`,
		NewID(), in.EventKey, in.EventType, in.TargetQueue, string(in.Payload))
	return err
}

func insertOutboxRowsTx(ctx context.Context, tx pgx.Tx, rows []OutboxInsert) error {
	for _, row := range rows {
		if err := insertOutboxTx(ctx, tx, row); err != nil {
			return err
		}
	}
	return nil
}

// ClaimOutboxBatch 认领一批到期的待发送消息；认领时写入租约，避免并发重复发送。
func (s *Store) ClaimOutboxBatch(ctx context.Context, limit int, lease time.Duration) ([]OutboxMessage, error) {
	if limit <= 0 {
		limit = 20
	}
	if lease <= 0 {
		lease = 30 * time.Second
	}
	rows, err := s.pool.Query(ctx, `
		WITH picked AS (
			SELECT id
			FROM mq_outbox
			WHERE status = 'pending'
			  AND (next_retry_at IS NULL OR next_retry_at <= now())
			ORDER BY created_at, id
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE mq_outbox o
		SET next_retry_at = $2
		FROM picked
		WHERE o.id = picked.id
		RETURNING o.id, o.event_key, o.event_type, o.target_queue, o.payload, o.attempts, o.created_at`,
		limit, time.Now().Add(lease))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]OutboxMessage, 0, limit)
	for rows.Next() {
		var m OutboxMessage
		if err := rows.Scan(&m.ID, &m.EventKey, &m.EventType, &m.TargetQueue,
			&m.Payload, &m.Attempts, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MarkOutboxSent 标记消息已发布成功。
func (s *Store) MarkOutboxSent(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE mq_outbox
		SET status = 'sent', attempts = attempts + 1, last_error = '',
		    sent_at = now(), next_retry_at = NULL
		WHERE id = $1`, id)
	return err
}

// MarkOutboxFailed 记录一次发布失败；达到最大次数后置为 failed，否则按延迟重试。
func (s *Store) MarkOutboxFailed(ctx context.Context, id, errText string, maxAttempts int, retryDelay time.Duration) error {
	if maxAttempts <= 0 {
		maxAttempts = 1
	}
	if len([]rune(errText)) > 4000 {
		errText = string([]rune(errText)[:4000])
	}
	var retryAt *time.Time
	if retryDelay > 0 {
		t := time.Now().Add(retryDelay)
		retryAt = &t
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE mq_outbox
		SET attempts = attempts + 1,
		    last_error = $2,
		    status = CASE WHEN attempts + 1 >= $3 THEN 'failed' ELSE 'pending' END,
		    next_retry_at = CASE WHEN attempts + 1 >= $3 THEN NULL ELSE $4::timestamptz END
		WHERE id = $1`, id, errText, maxAttempts, retryAt)
	return err
}

// ---------- 入站消息处理（消费幂等 + 业务落库同一事务） ----------

var (
	ErrInboundProjectNotFound = errors.New("未找到对应项目")
	ErrInboundTT34NotFound    = errors.New("项目下未找到可用的 TT34 采购任务")
	ErrInboundTT34Ambiguous   = errors.New("项目下存在多个 TT34 采购任务，无法唯一定位")
	ErrInboundOwnerMissing    = errors.New("TT34 采购任务未设置负责人")
	ErrInboundManagerMissing  = errors.New("项目未设置项目经理")
)

// ProcurementPriceCompareEvent 是 procurement.price_compare.completed 的业务字段。
type ProcurementPriceCompareEvent struct {
	EventKey    string
	MessageID   string
	ProjectCode string
	Title       string
	Content     string
	FileURL     string
}

// QualityReviewRejectedEvent 是 quality.review.rejected 的业务字段。
type QualityReviewRejectedEvent struct {
	EventKey    string
	MessageID   string
	ProjectCode string
	Title       string
	Content     string
}

type tt34Candidate struct {
	ID           string
	OwnerID      string
	Status       string
	AttemptCount int
}

// HandleProcurementPriceCompareEvent 处理采购比价完成消息。
// 幂等：mq_processed_event(event_type, event_key) 与 inbound_notice(source, external_event_id) 双重保证。
func (s *Store) HandleProcurementPriceCompareEvent(ctx context.Context, in ProcurementPriceCompareEvent) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	inserted, err := markProcessedTx(ctx, tx, "procurement.price_compare.completed", in.EventKey, in.MessageID)
	if err != nil {
		return false, err
	}
	if !inserted {
		return true, nil
	}

	var projectID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM project
		WHERE code = $1 AND deleted_at IS NULL LIMIT 1`, in.ProjectCode).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("%w：%s", ErrInboundProjectNotFound, in.ProjectCode)
	}
	if err != nil {
		return false, err
	}

	task, err := findActiveTT34Tx(ctx, tx, projectID)
	if err != nil {
		return false, err
	}
	if task == nil {
		return false, ErrInboundTT34NotFound
	}
	if task.OwnerID == "" {
		return false, ErrInboundOwnerMissing
	}

	title := in.Title
	if title == "" {
		title = "比价完成，请确认"
	}
	noticeID := NewID()
	tag, err := tx.Exec(ctx, `
		INSERT INTO inbound_notice (
			id, source, kind, external_event_id, project_id, task_id, target_user_id,
			title, content, file_url
		) VALUES ($1, 'procurement', 'price_compare', $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (source, external_event_id) DO NOTHING`,
		noticeID, in.EventKey, projectID, task.ID, task.OwnerID,
		truncateText(title, 255), truncateText(in.Content, 1000), truncateText(in.FileURL, 1024))
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO task_event (id, task_id, type, message, actor_id, actor_name, level, attempt)
			VALUES ($1, $2, 'inbound_notice', $3, NULL, '采购部', 'info', $4)`,
			NewID(), task.ID, truncateText("收到采购比价通知，待负责人确认："+title, 4000), task.AttemptCount); err != nil {
			return false, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO task_assist_prepare_job (id, project_id, task_id, event_id, file_url)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (task_id, event_id) DO NOTHING`,
			NewID(), projectID, task.ID, truncateText(in.EventKey, 128), truncateText(in.FileURL, 1024)); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return false, nil
}

// HandleQualityReviewRejectedEvent 处理质量审查不通过消息。
func (s *Store) HandleQualityReviewRejectedEvent(ctx context.Context, in QualityReviewRejectedEvent) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	inserted, err := markProcessedTx(ctx, tx, "quality.review.rejected", in.EventKey, in.MessageID)
	if err != nil {
		return false, err
	}
	if !inserted {
		return true, nil
	}

	var projectID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM project WHERE code = $1 AND deleted_at IS NULL LIMIT 1`, in.ProjectCode).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("%w：%s", ErrInboundProjectNotFound, in.ProjectCode)
	}
	if err != nil {
		return false, err
	}

	rows, err := tx.Query(ctx, `
		SELECT user_id FROM project_member
		WHERE project_id = $1 AND project_role = '项目经理' AND status = '参与中'`, projectID)
	if err != nil {
		return false, err
	}
	var managerIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return false, err
		}
		managerIDs = append(managerIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	if len(managerIDs) == 0 {
		return false, ErrInboundManagerMissing
	}

	title := in.Title
	if title == "" {
		title = "质量审查不通过，请确认"
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO inbound_notice (
			id, source, kind, external_event_id, project_id, target_user_id,
			title, content
		) VALUES ($1, 'quality', 'quality_review_reject', $2, $3, $4, $5, $6)
		ON CONFLICT (source, external_event_id) DO NOTHING`,
		NewID(), in.EventKey, projectID, managerIDs[0],
		truncateText(title, 255), truncateText(in.Content, 1000)); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return false, nil
}

func markProcessedTx(ctx context.Context, tx pgx.Tx, eventType, eventKey, messageID string) (bool, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO mq_processed_event (event_type, event_key, message_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (event_type, event_key) DO NOTHING`,
		eventType, eventKey, truncateText(messageID, 64))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func findActiveTT34Tx(ctx context.Context, tx pgx.Tx, projectID string) (*tt34Candidate, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, COALESCE(owner_id, ''), status, COALESCE(attempt_count, 0)
		FROM task
		WHERE project_id = $1 AND task_type_code = 'TT34' AND status <> '已废弃'
		ORDER BY (status = '已完成') ASC, created_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]tt34Candidate, 0, 4)
	for rows.Next() {
		var item tt34Candidate
		if err := rows.Scan(&item.ID, &item.OwnerID, &item.Status, &item.AttemptCount); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, nil
	}
	open := make([]tt34Candidate, 0, len(items))
	for _, item := range items {
		if item.Status != "已完成" {
			open = append(open, item)
		}
	}
	pick := items
	if len(open) > 0 {
		pick = open
	}
	if len(pick) > 1 {
		return nil, ErrInboundTT34Ambiguous
	}
	return &pick[0], nil
}

// ---------- 辅助任务准备作业 ----------

// TaskAssistPrepareJob 是一条待执行的采购智能核对准备作业。
type TaskAssistPrepareJob struct {
	ID        string
	ProjectID string
	TaskID    string
	EventID   string
	FileURL   string
	Attempts  int
}

// ClaimTaskAssistPrepareJob 认领一条到期的准备作业；running 超时视为崩溃遗留可重新认领。
func (s *Store) ClaimTaskAssistPrepareJob(ctx context.Context, staleAfter time.Duration, maxAttempts int) (*TaskAssistPrepareJob, error) {
	if staleAfter <= 0 {
		staleAfter = 10 * time.Minute
	}
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	staleCutoff := time.Now().Add(-staleAfter)
	if _, err := tx.Exec(ctx, `
		UPDATE task_assist_prepare_job
		SET status = 'failed', finished_at = now(), updated_at = now(),
		    last_error = CASE WHEN last_error = '' THEN '准备作业多次超时，达到最大重试次数' ELSE last_error END
		WHERE status = 'running' AND updated_at < $1 AND attempts >= $2`,
		staleCutoff, maxAttempts); err != nil {
		return nil, err
	}

	var job TaskAssistPrepareJob
	err = tx.QueryRow(ctx, `
		SELECT id, project_id, task_id, event_id, file_url, attempts
		FROM task_assist_prepare_job
		WHERE attempts < $2
		  AND (
		        (status = 'pending' AND (next_retry_at IS NULL OR next_retry_at <= now()))
		     OR (status = 'running' AND updated_at < $1)
		  )
		ORDER BY created_at, id
		LIMIT 1
		FOR UPDATE SKIP LOCKED`, staleCutoff, maxAttempts).Scan(
		&job.ID, &job.ProjectID, &job.TaskID, &job.EventID, &job.FileURL, &job.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE task_assist_prepare_job
		SET status = 'running', attempts = attempts + 1, last_error = '', updated_at = now()
		WHERE id = $1`, job.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	job.Attempts++
	return &job, nil
}

// CompleteTaskAssistPrepareJob 标记准备作业成功完成。
func (s *Store) CompleteTaskAssistPrepareJob(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task_assist_prepare_job
		SET status = 'done', last_error = '', next_retry_at = NULL,
		    updated_at = now(), finished_at = now()
		WHERE id = $1`, id)
	return err
}

// FailTaskAssistPrepareJob 记录准备作业失败；status 为 pending（可重试）或 failed。
func (s *Store) FailTaskAssistPrepareJob(ctx context.Context, id, errText, status string, nextRetryAt *time.Time) error {
	if status != "pending" && status != "failed" {
		status = "failed"
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE task_assist_prepare_job
		SET status = $2, last_error = $3, next_retry_at = $4,
		    updated_at = now(),
		    finished_at = CASE WHEN $2 = 'failed' THEN now() ELSE finished_at END
		WHERE id = $1`, id, status, truncateText(errText, 4000), nextRetryAt)
	return err
}
