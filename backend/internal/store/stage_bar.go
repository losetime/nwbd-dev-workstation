package store

import "context"

// ProjectStageBar 项目列表步骤条上的一个阶段。
// Name 是里程碑的阶段 key，本身就是显示名（如「测试出厂」）。
type ProjectStageBar struct {
	Name     string `json:"name"`
	Status   string `json:"status"`
	Blocking bool   `json:"blocking"`
}

// StageBarsByProjects 批量计算项目列表的阶段步骤条。
//
// 口径与执行配置、项目详情的里程碑显示一致：只包含有可执行任务的阶段——
// 没配任务模板、或任务全部被执行配置（含项目类型默认值）跳过的阶段不出现。
// 三个批量查询：里程碑（带并行标记）、项目执行规则、各流程的任务模板。
func (s *Store) StageBarsByProjects(ctx context.Context, projects []Project) (map[string][]ProjectStageBar, error) {
	out := make(map[string][]ProjectStageBar, len(projects))
	if len(projects) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(projects))
	typeByID := make(map[string]string, len(projects))
	for _, p := range projects {
		ids = append(ids, p.ID)
		typeByID[p.ID] = p.Type
	}

	rows, err := s.pool.Query(ctx, `
		SELECT m.project_id, m.stage, m.status, COALESCE(ps.blocking, TRUE)
		FROM milestone m`+blockingMilestoneJoin+`
		WHERE m.project_id = ANY($1)
		ORDER BY m.sort_order`, ids)
	if err != nil {
		return nil, err
	}
	type milestoneRow struct {
		projectID string
		stage     string
		status    string
		blocking  bool
	}
	var milestones []milestoneRow
	for rows.Next() {
		var r milestoneRow
		if err := rows.Scan(&r.projectID, &r.stage, &r.status, &r.blocking); err != nil {
			rows.Close()
			return nil, err
		}
		milestones = append(milestones, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rules, err := s.projectTaskRulesByProjects(ctx, ids)
	if err != nil {
		return nil, err
	}

	// 每个项目类型只解析一次流程模板：类型 → 阶段 → 任务类型集合。
	typeByType := make(map[string]map[string]map[string]bool, len(projects))
	for _, p := range projects {
		if _, ok := typeByType[p.Type]; ok {
			continue
		}
		stages := make(map[string]map[string]bool)
		book, err := s.PlaybookForProjectType(ctx, p.Type)
		if err != nil {
			return nil, err
		}
		if book != nil {
			tpls, err := s.ListAllTaskTemplates(ctx, book.ID)
			if err != nil {
				return nil, err
			}
			for _, t := range tpls {
				codes, ok := stages[t.StageKey]
				if !ok {
					codes = make(map[string]bool)
					stages[t.StageKey] = codes
				}
				codes[t.TaskTypeCode] = true
			}
		}
		typeByType[p.Type] = stages
	}

	for _, m := range milestones {
		projectType := typeByID[m.projectID]
		runnable := false
		for code := range typeByType[projectType][m.stage] {
			if skipTaskByRules(rules, m.projectID, m.stage, code, projectType) {
				continue
			}
			runnable = true
			break
		}
		if !runnable {
			continue
		}
		out[m.projectID] = append(out[m.projectID], ProjectStageBar{
			Name: m.stage, Status: m.status, Blocking: m.blocking,
		})
	}
	return out, nil
}

// projectTaskRulesByProjects 批量取多个项目的执行规则：
// 项目 ID →（任务类型 + NUL + 阶段 → 是否跳过）。
func (s *Store) projectTaskRulesByProjects(ctx context.Context, ids []string) (map[string]map[string]bool, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT project_id, stage_key, task_type_code, skip
		FROM project_task_rule WHERE project_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]map[string]bool, len(ids))
	for rows.Next() {
		var projectID, stageKey, code string
		var skip bool
		if err := rows.Scan(&projectID, &stageKey, &code, &skip); err != nil {
			return nil, err
		}
		byKey, ok := out[projectID]
		if !ok {
			byKey = make(map[string]bool)
			out[projectID] = byKey
		}
		byKey[code+"\x00"+stageKey] = skip
	}
	return out, rows.Err()
}

// skipTaskByRules 按 TaskRuleSkipped 同款优先级判定跳过：
// 项目规则（精确阶段优先于空阶段）覆盖项目类型默认值。
func skipTaskByRules(rules map[string]map[string]bool, projectID, stage, code, projectType string) bool {
	if byKey := rules[projectID]; byKey != nil {
		if skip, ok := byKey[code+"\x00"+stage]; ok {
			return skip
		}
		if skip, ok := byKey[code+"\x00"]; ok {
			return skip
		}
	}
	return !DefaultTaskEnabled(projectType, code)
}
