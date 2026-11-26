package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// DeriveProjectStatus 按阶段和任务派生项目状态：
// 全部阶段完成 → 已结束；有阶段/任务开始 → 进行中；否则未开始。
// 暂停中 / 已取消 / 售后中 保持人工设置。
func (s *Store) DeriveProjectStatus(ctx context.Context, projectID string) (string, bool, error) {
	var current string
	err := s.pool.QueryRow(ctx, `
		SELECT status FROM project WHERE id = $1 AND deleted_at IS NULL`, projectID).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	switch current {
	case "暂停中", "已取消", "售后中":
		return current, false, nil
	}

	rows, err := s.pool.Query(ctx, `SELECT status FROM milestone WHERE project_id = $1`, projectID)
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
	if err := s.pool.QueryRow(ctx, `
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
	if _, err := s.pool.Exec(ctx, `
		UPDATE project SET status = $2, updated_at = now() WHERE id = $1`, projectID, target); err != nil {
		return "", false, err
	}
	return target, true, nil
}
