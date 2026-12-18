package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ReviewRecord 是一次复核结论。
type ReviewRecord struct {
	ID              string
	TaskID          string
	RunID           string
	ReviewerActorID string
	ReviewerName    string
	Verdict         string
	Comments        string
	Evidence        []byte
	Round           int
	CreatedAt       time.Time
}

// SetReviewPending 执行完成，等待复核。
func (s *Store) SetReviewPending(ctx context.Context, taskID, reviewerID, summary string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET review_status = '待复核', reviewer_actor_id = NULLIF($2, ''),
			executor_summary = $3, review_claimed_at = NULL, updated_at = now()
		WHERE id = $1 AND status <> '已废弃'`, taskID, reviewerID, summary)
	return err
}

// ClaimReviewTask 认领一条待复核任务。
func (s *Store) ClaimReviewTask(ctx context.Context, reviewerID string) (*BoardTask, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
		UPDATE task SET review_claimed_at = now()
		WHERE id = (
			SELECT id FROM task
			WHERE review_status = '待复核'
			  AND status <> '已废弃'
			  AND (reviewer_actor_id IS NULL OR reviewer_actor_id = $1)
			  AND (review_claimed_at IS NULL OR review_claimed_at < now() - interval '5 minutes')
			ORDER BY updated_at
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id`, reviewerID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetBoardTask(ctx, id)
}

// AddReview 写入一条复核结论。
func (s *Store) AddReview(
	ctx context.Context, taskID, runID, reviewerID, verdict, comments string,
	evidence []byte, round int,
) (string, error) {
	if len(evidence) == 0 {
		evidence = []byte("{}")
	}
	id := NewID()
	_, err := s.pool.Exec(ctx, `
		INSERT INTO review (id, task_id, run_id, reviewer_actor_id, verdict, comments, evidence, round)
		VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), $5, $6, $7::jsonb, $8)`,
		id, taskID, runID, reviewerID, verdict, comments, string(evidence), round)
	return id, err
}

// LatestReview 最近一条复核结论。
func (s *Store) LatestReview(ctx context.Context, taskID string) (*ReviewRecord, error) {
	var r ReviewRecord
	err := s.pool.QueryRow(ctx, `
		SELECT r.id, r.task_id, COALESCE(r.run_id, ''), COALESCE(r.reviewer_actor_id, ''),
			COALESCE(a.name, ''), r.verdict, r.comments, r.evidence, r.round, r.created_at
		FROM review r LEFT JOIN actor a ON a.id = r.reviewer_actor_id
		WHERE r.task_id = $1 ORDER BY r.created_at DESC LIMIT 1`, taskID).
		Scan(&r.ID, &r.TaskID, &r.RunID, &r.ReviewerActorID, &r.ReviewerName,
			&r.Verdict, &r.Comments, &r.Evidence, &r.Round, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ApplyReviewPass 复核通过。
func (s *Store) ApplyReviewPass(ctx context.Context, taskID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET review_status = '通过', review_claimed_at = NULL, updated_at = now()
		WHERE id = $1`, taskID)
	return err
}

// ApplyReviewRework 返工：清空复核状态、写回意见，交给执行者下一轮。
func (s *Store) ApplyReviewRework(ctx context.Context, taskID, comments string, round int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		UPDATE task SET review_status = '', review_rounds = $2, executor_feedback = $3,
			review_claimed_at = NULL, executor_claimed_at = NULL, status = '进行中',
			agent_state = CASE WHEN executor_actor_id IS NOT NULL THEN '待执行' ELSE '' END,
			updated_at = now()
		WHERE id = $1`, taskID, round, comments); err != nil {
		return err
	}
	if err := s.enqueueOATaskStatusTx(ctx, tx, taskID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ApplyReviewPendingConfirm 复核通过但需要项目经理确认（高风险/升级）。
func (s *Store) ApplyReviewPendingConfirm(ctx context.Context, taskID, comments string, round int) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET review_status = '待确认', review_rounds = $2, executor_feedback = $3,
			review_claimed_at = NULL, updated_at = now()
		WHERE id = $1`, taskID, round, comments)
	return err
}

// ArtifactDetail 是一次执行产出的完整信息（正文 + 生成时的知识引用）。
type ArtifactDetail struct {
	ID          string
	Name        string
	ContentType string
	Content     []byte
	Meta        []byte
}

// LatestArtifact 取任务某次执行最新的平台产出，含生成时保存的知识引用。
func (s *Store) LatestArtifact(ctx context.Context, taskID string, attempt int) (*ArtifactDetail, error) {
	var a ArtifactDetail
	err := s.pool.QueryRow(ctx, `
		SELECT a.id, a.name, COALESCE(a.content_type, ''), b.content, a.meta
		FROM task_artifact a JOIN task_artifact_blob b ON b.artifact_id = a.id
		WHERE a.task_id = $1 AND a.attempt = $2
		ORDER BY a.created_at DESC LIMIT 1`, taskID, attempt).
		Scan(&a.ID, &a.Name, &a.ContentType, &a.Content, &a.Meta)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// DeferReview 复核失败时保留认领 30 分钟再重试。
func (s *Store) DeferReview(ctx context.Context, taskID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET review_claimed_at = now(), updated_at = now() WHERE id = $1`, taskID)
	return err
}
