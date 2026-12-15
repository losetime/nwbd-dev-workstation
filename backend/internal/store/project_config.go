package store

import (
	"context"
	"errors"
	"strings"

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
	// 编码/自测试由本地 nwai CLI 执行，默认人机协同。
	if IsCodingTaskType(taskTypeCode) {
		mode = "human"
	}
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
//
// 没有显式规则时按项目类型的默认值：合同实施项目只默认生成核心任务，
// 其余任务默认跳过（可在项目执行配置里手动打开）。
func (s *Store) TaskRuleSkipped(ctx context.Context, projectID, stageKey, taskTypeCode string) bool {
	if projectID == "" || taskTypeCode == "" {
		return false
	}
	var skipped bool
	err := s.pool.QueryRow(ctx, `
		SELECT skip FROM project_task_rule
		WHERE project_id = $1 AND task_type_code = $2 AND stage_key IN ($3, '')
		ORDER BY (stage_key = $3) DESC LIMIT 1`, projectID, taskTypeCode, stageKey).Scan(&skipped)
	if err == nil {
		return skipped
	}
	if err != pgx.ErrNoRows {
		return false
	}
	var projectType string
	if err := s.pool.QueryRow(ctx, `SELECT type FROM project WHERE id = $1`, projectID).Scan(&projectType); err != nil {
		return false
	}
	return !DefaultTaskEnabled(projectType, taskTypeCode)
}

// IsProjectStarted 判断项目是否已启动：状态离开未开始、已确认启动，或已经产生任务/里程碑进展。
func (s *Store) IsProjectStarted(ctx context.Context, projectID string) (bool, error) {
	if strings.TrimSpace(projectID) == "" {
		return false, nil
	}
	var started bool
	err := s.pool.QueryRow(ctx, `
		SELECT p.status <> '未开始'
			OR p.exec_confirmed_at IS NOT NULL
			OR EXISTS (SELECT 1 FROM task t WHERE t.project_id = p.id)
			OR EXISTS (SELECT 1 FROM milestone m WHERE m.project_id = p.id AND m.status <> '未开始')
		FROM project p WHERE p.id = $1 AND p.deleted_at IS NULL`, projectID).Scan(&started)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return started, err
}

// LockProjectExecutionConfig 在部门经理确认项目启动时固化项目配置。
//
// 把当前生效的执行规则（显式规则 + 项目类型默认值）按 playbook 任务模板补齐，
// 并记录确认时间/确认人。启动后任务跳过以这份固化结果为准，不再允许修改。
func (s *Store) LockProjectExecutionConfig(ctx context.Context, projectID, userID string) error {
	project, err := s.GetProject(ctx, projectID)
	if err != nil || project == nil {
		return err
	}
	var confirmed bool
	if err := s.pool.QueryRow(ctx,
		`SELECT exec_confirmed_at IS NOT NULL FROM project WHERE id = $1`, projectID).Scan(&confirmed); err != nil {
		return err
	}
	if confirmed {
		return nil
	}

	rules, err := s.ListProjectTaskRules(ctx, projectID)
	if err != nil {
		return err
	}
	ruleByKey := make(map[string]ProjectTaskRule, len(rules))
	for _, rule := range rules {
		ruleByKey[rule.StageKey+"|"+rule.TaskTypeCode] = rule
	}

	var templates []PlaybookTaskTemplate
	if book, err := s.PlaybookForProjectType(ctx, project.Type); err != nil {
		return err
	} else if book != nil {
		if templates, err = s.ListAllTaskTemplates(ctx, book.ID); err != nil {
			return err
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, tpl := range templates {
		code := strings.TrimSpace(tpl.TaskTypeCode)
		stage := strings.TrimSpace(tpl.StageKey)
		if code == "" || stage == "" {
			continue
		}
		if _, exists := ruleByKey[stage+"|"+code]; exists {
			continue
		}
		mode := "agent"
		if IsCodingTaskType(code) {
			mode = "human"
		}
		ownerID := ""
		skip := !DefaultTaskEnabled(project.Type, code)
		if parent, exists := ruleByKey["|"+code]; exists {
			mode = "agent"
			if parent.Mode == "human" {
				mode = "human"
			}
			ownerID = parent.OwnerID
			skip = parent.Skip
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO project_task_rule (project_id, stage_key, task_type_code, mode, owner_id, skip, updated_by)
			VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, NULLIF($7, ''))
			ON CONFLICT (project_id, stage_key, task_type_code) DO NOTHING`,
			projectID, stage, code, mode, ownerID, skip, userID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE project SET exec_confirmed_at = now(), exec_confirmed_by = NULLIF($2, ''), updated_at = now()
		WHERE id = $1`, projectID, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// contractDefaultTasks 是「合同实施项目」默认生成的任务类型。
// 未列出的任务类型默认跳过，部门经理/项目经理可在项目执行配置里手动打开。
//
// 与 2026-12-10 确认的流程图一致：只保留核心任务，
// 验收汇报PPT按例外保留（图上未标红但需要生成）。
// 2026-12-11 追加需求评审、软件设计评审、验收意见三个归零任务。
// 2026-12-14 默认跳过 TT19 自测试、TT23 出厂测试、TT32 验收汇报PPT；需要时在项目执行配置里手动打开。
var contractDefaultTasks = map[string]bool{
	"TT01": true, // 项目策划
	"TT02": true, // 首次对接
	"TT07": true, // 需求对接
	"TT08": true, // 需求规格说明书文档
	"TT10": true, // 需求评审意见归零
	"TT11": true, // 总体技术方案文档
	"TT15": true, // 软件设计说明文档
	"TT17": true, // 软件设计说明评审意见归零
	"TT18": true, // 编码
	"TT20": true, // 软件测试用例文档
	"TT31": true, // 研制总结报告文档
	"TT33": true, // 验收意见归零
	"TT34": true, // 项目硬件采购清单
}

// DefaultTaskEnabled 返回某项目类型下任务类型是否默认生成。
// 目前只有「合同实施项目」有默认跳过规则，其它项目类型保持全部生成。
func DefaultTaskEnabled(projectType, taskTypeCode string) bool {
	if projectType != "合同实施项目" {
		return true
	}
	return contractDefaultTasks[taskTypeCode]
}
