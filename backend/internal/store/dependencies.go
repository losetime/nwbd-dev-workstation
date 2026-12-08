package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// TaskTypeExistsInProject 判断项目里是否已经有该任务类型（已取消的不算）。
func (s *Store) TaskTypeExistsInProject(ctx context.Context, projectID, taskTypeCode string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM task
			WHERE project_id = $1 AND task_type_code = $2 AND status <> '已取消'
		)`, projectID, taskTypeCode).Scan(&ok)
	return ok, err
}

// HasCompletedTaskType 判断项目里该任务类型是否已经完成到可以放行下游的程度：
// 已完成 + 复核通过（没有复核则视为通过）+ 有产出或结果结论。
func (s *Store) HasCompletedTaskType(ctx context.Context, projectID, taskTypeCode string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM task t
			WHERE t.project_id = $1 AND t.task_type_code = $2
			  AND t.status = '已完成'
			  AND (COALESCE(t.review_status, '') = '' OR t.review_status = '通过')
			  AND (COALESCE(t.result_summary, '') <> ''
			       OR EXISTS (SELECT 1 FROM task_artifact a WHERE a.task_id = t.id))
		)`, projectID, taskTypeCode).Scan(&ok)
	return ok, err
}

// TaskTemplateByType 取项目流程里某任务类型的模板（一个任务类型通常只出现一次）。
func (s *Store) TaskTemplateByType(ctx context.Context, playbookID, taskTypeCode string) (*PlaybookTaskTemplate, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, stage_key, task_type_code, name, capability, estimate_hours, acceptance, skills, subtasks, sort_order
		FROM playbook_task_template
		WHERE playbook_id = $1 AND task_type_code = $2
		ORDER BY sort_order
		LIMIT 1`, playbookID, taskTypeCode)
	var t PlaybookTaskTemplate
	err := row.Scan(&t.ID, &t.StageKey, &t.TaskTypeCode, &t.Name, &t.Capability,
		&t.EstimateHours, &t.Acceptance, &t.Skills, &t.Subtasks, &t.SortOrder)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}
