package store

import (
	"context"
	"strings"
)

// BumpPlanFinalizeAttempt 记录一次策划收尾失败，返回当前失败次数。
func (s *Store) BumpPlanFinalizeAttempt(ctx context.Context, taskID, message string) (int, error) {
	var attempts int
	err := s.pool.QueryRow(ctx, `
		UPDATE task
		SET plan_finalize_attempts = plan_finalize_attempts + 1,
			plan_finalize_error = $2,
			updated_at = now()
		WHERE id = $1
		RETURNING plan_finalize_attempts`,
		taskID, truncateText(strings.TrimSpace(message), 500)).Scan(&attempts)
	return attempts, err
}

// ResetPlanFinalize 收尾成功后清零失败计数。
func (s *Store) ResetPlanFinalize(ctx context.Context, taskID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET plan_finalize_attempts = 0, plan_finalize_error = '', updated_at = now()
		WHERE id = $1 AND (plan_finalize_attempts <> 0 OR plan_finalize_error <> '')`, taskID)
	return err
}

// HasDomainEvent 判断某聚合上是否已有指定类型的事件。
func (s *Store) HasDomainEvent(ctx context.Context, eventType, aggregateID string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM domain_event WHERE type = $1 AND aggregate_id = $2
		)`, eventType, aggregateID).Scan(&exists)
	return exists, err
}
