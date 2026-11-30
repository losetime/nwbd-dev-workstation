package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ListProjectTaskModes 项目级执行方式配置：任务类型 → agent / human。
func (s *Store) ListProjectTaskModes(ctx context.Context, projectID string) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT task_type_code, mode FROM project_task_mode WHERE project_id = $1`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var code, mode string
		if err := rows.Scan(&code, &mode); err != nil {
			return nil, err
		}
		out[code] = mode
	}
	return out, rows.Err()
}

// SetProjectTaskModes 覆盖项目的执行方式配置；mode 不是 human 时按 agent 处理。
func (s *Store) SetProjectTaskModes(ctx context.Context, projectID, userID string, modes map[string]string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM project_task_mode WHERE project_id = $1`, projectID); err != nil {
		return err
	}
	for code, mode := range modes {
		if code == "" {
			continue
		}
		if mode != "human" {
			mode = "agent"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO project_task_mode (project_id, task_type_code, mode, updated_by)
			VALUES ($1, $2, $3, NULLIF($4, ''))`, projectID, code, mode, userID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ResolveTaskExecutionMode 解析新建任务的执行方式：项目配置优先，默认 agent。
func (s *Store) ResolveTaskExecutionMode(ctx context.Context, projectID, taskTypeCode string) string {
	if projectID == "" || taskTypeCode == "" {
		return "agent"
	}
	var mode string
	err := s.pool.QueryRow(ctx, `
		SELECT mode FROM project_task_mode WHERE project_id = $1 AND task_type_code = $2`,
		projectID, taskTypeCode).Scan(&mode)
	if errors.Is(err, pgx.ErrNoRows) || err != nil {
		return "agent"
	}
	if mode != "human" {
		return "agent"
	}
	return mode
}
