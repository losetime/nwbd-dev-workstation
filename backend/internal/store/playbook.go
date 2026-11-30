package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Playbook 是项目类型的流程定义（版本化）。
type Playbook struct {
	ID          string
	ProjectType string
	Version     int
	Status      string
	GatePolicy  []byte
	Stages      []PlaybookStage
}

// PlaybookStage 是 playbook 里的一个阶段。
type PlaybookStage struct {
	Key       string
	Name      string
	SortOrder int
	Optional  bool
	SkipOnly  bool
}

// ListPlaybooks 返回全部 playbook 及阶段，按类型与版本倒序。
func (s *Store) ListPlaybooks(ctx context.Context) ([]Playbook, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, project_type, version, status, gate_policy
		FROM playbook ORDER BY project_type, version DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Playbook, 0, 8)
	for rows.Next() {
		var p Playbook
		if err := rows.Scan(&p.ID, &p.ProjectType, &p.Version, &p.Status, &p.GatePolicy); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range out {
		stages, err := s.ListPlaybookStages(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Stages = stages
	}
	return out, nil
}

// ListPlaybookStages 取某个 playbook 的阶段。
func (s *Store) ListPlaybookStages(ctx context.Context, playbookID string) ([]PlaybookStage, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT stage_key, name, sort_order, optional, skip_only FROM playbook_stage
		WHERE playbook_id = $1 ORDER BY sort_order`, playbookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]PlaybookStage, 0, 12)
	for rows.Next() {
		var st PlaybookStage
		if err := rows.Scan(&st.Key, &st.Name, &st.SortOrder, &st.Optional, &st.SkipOnly); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// PlaybookForProjectType 取项目类型当前已发布的 playbook。
func (s *Store) PlaybookForProjectType(ctx context.Context, projectType string) (*Playbook, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, project_type, version, status, gate_policy
		FROM playbook WHERE project_type = $1 AND status = '已发布'
		ORDER BY version DESC LIMIT 1`, projectType)
	var p Playbook
	err := row.Scan(&p.ID, &p.ProjectType, &p.Version, &p.Status, &p.GatePolicy)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	stages, err := s.ListPlaybookStages(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	p.Stages = stages
	return &p, nil
}

// PlaybookTaskTemplate 是某阶段要生成的任务模板。
type PlaybookTaskTemplate struct {
	ID            string
	StageKey      string
	TaskTypeCode  string
	Name          string
	Capability    string
	EstimateHours float64
	Acceptance    []byte
	Skills        []byte
	Subtasks      []byte
	SortOrder     int
}

// ListTaskTemplates 取 playbook 里某阶段的任务模板。
func (s *Store) ListTaskTemplates(ctx context.Context, playbookID, stageKey string) ([]PlaybookTaskTemplate, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, stage_key, task_type_code, name, capability, estimate_hours, acceptance, skills, subtasks, sort_order
		FROM playbook_task_template
		WHERE playbook_id = $1 AND stage_key = $2
		ORDER BY sort_order`, playbookID, stageKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]PlaybookTaskTemplate, 0, 8)
	for rows.Next() {
		var t PlaybookTaskTemplate
		if err := rows.Scan(&t.ID, &t.StageKey, &t.TaskTypeCode, &t.Name, &t.Capability,
			&t.EstimateHours, &t.Acceptance, &t.Skills, &t.Subtasks, &t.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListTemplatesByTaskType 取所有流程里某任务类型的模板（估算校准用）。
func (s *Store) ListTemplatesByTaskType(ctx context.Context, taskTypeCode string) ([]PlaybookTaskTemplate, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, stage_key, task_type_code, name, capability, estimate_hours, acceptance, skills, subtasks, sort_order
		FROM playbook_task_template
		WHERE task_type_code = $1
		ORDER BY playbook_id, sort_order`, taskTypeCode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]PlaybookTaskTemplate, 0, 8)
	for rows.Next() {
		var t PlaybookTaskTemplate
		if err := rows.Scan(&t.ID, &t.StageKey, &t.TaskTypeCode, &t.Name, &t.Capability,
			&t.EstimateHours, &t.Acceptance, &t.Skills, &t.Subtasks, &t.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdateTemplateEstimate 调整模板估算工时。
func (s *Store) UpdateTemplateEstimate(ctx context.Context, templateID string, hours float64) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE playbook_task_template SET estimate_hours = $2 WHERE id = $1`, templateID, hours)
	return err
}

// ListAllTaskTemplates 取 playbook 全部阶段的任务模板（执行配置按里程碑分组）。
func (s *Store) ListAllTaskTemplates(ctx context.Context, playbookID string) ([]PlaybookTaskTemplate, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, stage_key, task_type_code, name, capability, estimate_hours, acceptance, skills, subtasks, sort_order
		FROM playbook_task_template WHERE playbook_id = $1
		ORDER BY stage_key, sort_order`, playbookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]PlaybookTaskTemplate, 0, 32)
	for rows.Next() {
		var item PlaybookTaskTemplate
		if err := rows.Scan(&item.ID, &item.StageKey, &item.TaskTypeCode, &item.Name, &item.Capability,
			&item.EstimateHours, &item.Acceptance, &item.Skills, &item.Subtasks, &item.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
