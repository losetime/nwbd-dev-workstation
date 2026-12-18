package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ProjectStatusInfo 是项目状态变更时可用于构造外发消息的快照。
type ProjectStatusInfo struct {
	ID             string
	Code           string
	Name           string
	PreviousStatus string
	Status         string
	DirName        string
}

// StatusOutboxBuilder 在状态更新事务内构造待写入发件箱的消息。
type StatusOutboxBuilder func(info ProjectStatusInfo, changedAt time.Time) ([]OutboxInsert, error)

// UpdateProjectStatusWithOutbox 在事务内更新项目状态并写入发件箱消息。
func (s *Store) UpdateProjectStatusWithOutbox(ctx context.Context, id, status string, build StatusOutboxBuilder) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var info ProjectStatusInfo
	err = tx.QueryRow(ctx, `
		SELECT id, code, name, status FROM project
		WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id).Scan(
		&info.ID, &info.Code, &info.Name, &info.PreviousStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	info.Status = status
	if _, err := tx.Exec(ctx, `
		UPDATE project SET status = $2, updated_at = now() WHERE id = $1`, id, status); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `
		SELECT dir_name FROM project_file_dir WHERE project_id = $1`, id).Scan(&info.DirName); err != nil &&
		!errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if build != nil {
		rows, err := build(info, time.Now())
		if err != nil {
			return err
		}
		if err := insertOutboxRowsTx(ctx, tx, rows); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// DeriveProjectStatusWithOutbox 按阶段和任务派生项目状态：
// 全部阶段完成 → 已结束；有阶段/任务开始 → 进行中；否则未开始。
// 暂停中 / 已取消 / 售后中 保持人工设置。
// 状态变化与发件箱写入在同一事务内完成。
func (s *Store) DeriveProjectStatusWithOutbox(ctx context.Context, projectID string, build StatusOutboxBuilder) (string, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var info ProjectStatusInfo
	err = tx.QueryRow(ctx, `
		SELECT id, code, name, status FROM project
		WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, projectID).Scan(
		&info.ID, &info.Code, &info.Name, &info.PreviousStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	current := info.PreviousStatus
	switch current {
	case "暂停中", "已取消", "售后中":
		return current, false, nil
	}

	rows, err := tx.Query(ctx, `SELECT status FROM milestone WHERE project_id = $1`, projectID)
	if err != nil {
		return "", false, err
	}
	total, done := 0, 0
	started := false
	for rows.Next() {
		var status string
		if err := rows.Scan(&status); err != nil {
			rows.Close()
			return "", false, err
		}
		total++
		switch status {
		case "已完成", "不适用":
			done++
			if status == "已完成" {
				started = true
			}
		case "进行中", "已延期":
			started = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", false, err
	}

	var taskStarted int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM task
		WHERE project_id = $1 AND status IN ('进行中', '已完成', '已延期')`, projectID).Scan(&taskStarted); err != nil {
		return "", false, err
	}

	target := "未开始"
	if total > 0 && done == total {
		target = "已结束"
	} else if started || taskStarted > 0 {
		target = "进行中"
	}
	if target == current {
		return current, false, nil
	}
	info.Status = target
	if _, err := tx.Exec(ctx, `
		UPDATE project SET status = $2, updated_at = now() WHERE id = $1`, projectID, target); err != nil {
		return "", false, err
	}
	if err := tx.QueryRow(ctx, `
		SELECT dir_name FROM project_file_dir WHERE project_id = $1`, projectID).Scan(&info.DirName); err != nil &&
		!errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	if build != nil {
		outboxRows, err := build(info, time.Now())
		if err != nil {
			return "", false, err
		}
		if err := insertOutboxRowsTx(ctx, tx, outboxRows); err != nil {
			return "", false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return "", false, err
	}
	return target, true, nil
}
