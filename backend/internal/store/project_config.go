package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// ProjectTaskRule 项目里某个里程碑下某任务类型的执行规则。
type ProjectTaskRule struct {
	ProjectID    string
	StageKey     string
	TaskTypeCode string
	Mode         string
	OwnerID      string
	Skip         bool
}

// ListProjectTaskRules 读取项目全部执行规则。
func (s *Store) ListProjectTaskRules(ctx context.Context, projectID string) ([]ProjectTaskRule, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT project_id, stage_key, task_type_code, mode, COALESCE(owner_id, ''), skip
		FROM project_task_rule WHERE project_id = $1`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ProjectTaskRule, 0, 32)
	for rows.Next() {
		var rule ProjectTaskRule
		if err := rows.Scan(&rule.ProjectID, &rule.StageKey, &rule.TaskTypeCode, &rule.Mode, &rule.OwnerID, &rule.Skip); err != nil {
			return nil, err
		}
		out = append(out, rule)
	}
	return out, rows.Err()
}

// SetProjectTaskRules 覆盖项目的执行规则；mode 不是 human 时按 agent 处理。
func (s *Store) SetProjectTaskRules(ctx context.Context, projectID, userID string, rules []ProjectTaskRule) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM project_task_rule WHERE project_id = $1`, projectID); err != nil {
		return err
	}
	for _, rule := range rules {
		if rule.TaskTypeCode == "" {
			continue
		}
		mode := rule.Mode
		if mode != "human" {
			mode = "agent"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO project_task_rule (project_id, stage_key, task_type_code, mode, owner_id, skip, updated_by)
			VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, NULLIF($7, ''))`,
			projectID, rule.StageKey, rule.TaskTypeCode, mode, rule.OwnerID, rule.Skip, userID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ResolveTaskRule 解析新建任务的执行方式与默认负责人：
// 里程碑规则优先，其次项目级规则（stage 为空），没有则默认 agent、不指定负责人。
func (s *Store) ResolveTaskRule(ctx context.Context, projectID, stageKey, taskTypeCode string) (mode, ownerID string) {
	mode = "agent"
	if projectID == "" || taskTypeCode == "" {
		return mode, ""
	}
	row := s.pool.QueryRow(ctx, `
		SELECT mode, COALESCE(owner_id, '') FROM project_task_rule
		WHERE project_id = $1 AND task_type_code = $2 AND stage_key IN ($3, '')
		ORDER BY (stage_key = $3) DESC
		LIMIT 1`, projectID, taskTypeCode, stageKey)
	var resolvedMode, resolvedOwner string
	if err := row.Scan(&resolvedMode, &resolvedOwner); err != nil {
		if err == pgx.ErrNoRows {
			return mode, ""
		}
		return mode, ""
	}
	if resolvedMode == "human" {
		mode = "human"
	}
	return mode, resolvedOwner
}

// TaskRuleSkipped 项目在某个里程碑下是否跳过了该任务类型。
func (s *Store) TaskRuleSkipped(ctx context.Context, projectID, stageKey, taskTypeCode string) bool {
	if projectID == "" || taskTypeCode == "" {
		return false
	}
	var skipped bool
	err := s.pool.QueryRow(ctx, `
		SELECT skip FROM project_task_rule
		WHERE project_id = $1 AND task_type_code = $2 AND stage_key IN ($3, '')
		ORDER BY (stage_key = $3) DESC LIMIT 1`, projectID, taskTypeCode, stageKey).Scan(&skipped)
	return err == nil && skipped
}
