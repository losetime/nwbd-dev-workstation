package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// TaskTypeExistsInProject 判断项目里是否已经有该任务类型（已废弃的不算）。
func (s *Store) TaskTypeExistsInProject(ctx context.Context, projectID, taskTypeCode string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM task
			WHERE project_id = $1 AND task_type_code = $2 AND status <> '已废弃'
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

// UpstreamArtifact 是上游任务的已确认产出，用于自动带入下游技能输入。
type UpstreamArtifact struct {
	TaskID      string
	TaskName    string
	ArtifactID  string
	Name        string
	ContentType string
	Content     []byte
	// FilePath 是归档到文件管理的路径；Content 为空时按此路径回读。
	FilePath string
}

// LatestConfirmedArtifactsByTaskType 取某任务类型最近已确认的产出（默认返回 10 条供按扩展名筛选）。
func (s *Store) LatestConfirmedArtifactsByTaskType(ctx context.Context, projectID, taskTypeCode string, limit int) ([]UpstreamArtifact, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.name, a.id, a.name, COALESCE(a.content_type, ''), COALESCE(b.content, ''::bytea),
			COALESCE(a.file_path, '')
		FROM task t
		JOIN task_artifact a ON a.task_id = t.id
		LEFT JOIN task_artifact_blob b ON b.artifact_id = a.id
		WHERE t.project_id = $1 AND t.task_type_code = $2
		  AND t.status = '已完成'
		  AND (COALESCE(t.review_status, '') = '' OR t.review_status = '通过')
		  AND (a.confirm_status = '已确认' OR COALESCE(a.file_path, '') <> '')
		ORDER BY a.created_at DESC
		LIMIT $3`, projectID, taskTypeCode, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]UpstreamArtifact, 0, limit)
	for rows.Next() {
		var item UpstreamArtifact
		if err := rows.Scan(&item.TaskID, &item.TaskName, &item.ArtifactID, &item.Name,
			&item.ContentType, &item.Content, &item.FilePath); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// SetTaskInputRequirements 保存技能输入清单快照，供任务详情展示。
func (s *Store) SetTaskInputRequirements(ctx context.Context, taskID string, raw []byte) error {
	if len(raw) == 0 {
		raw = []byte("[]")
	}
	_, err := s.pool.Exec(ctx, `UPDATE task SET input_requirements = $2::jsonb, updated_at = now() WHERE id = $1`, taskID, string(raw))
	return err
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
