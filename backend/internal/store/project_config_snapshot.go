package store

import (
	"context"
	"strings"
)

// ProjectConfigTask 是阶段下的一个任务类型配置。
type ProjectConfigTask struct {
	Code string `json:"code"`
	Name string `json:"name"`
	Skip bool   `json:"skip"`
}

// ProjectConfigStage 是项目配置中的一个阶段及其任务类型。
type ProjectConfigStage struct {
	Stage string              `json:"stage"`
	Tasks []ProjectConfigTask `json:"tasks"`
}

// ProjectConfigSkippedTask 是被项目配置跳过的任务类型。
type ProjectConfigSkippedTask struct {
	Stage string `json:"stage"`
	Code  string `json:"code"`
	Name  string `json:"name"`
}

// ProjectConfigSnapshot 是项目配置的有效阶段快照，供技能严格按项目配置的阶段生成文档。
type ProjectConfigSnapshot struct {
	ProjectID     string                    `json:"project_id"`
	ProjectName   string                    `json:"project_name"`
	Stages        []string                  `json:"stages"`
	SkippedStages []string                  `json:"skipped_stages"`
	StageTasks    []ProjectConfigStage      `json:"stage_tasks"`
	SkippedTasks  []ProjectConfigSkippedTask `json:"skipped_tasks"`
}

// ProjectConfigSnapshot 按项目配置和里程碑顺序计算有效阶段清单。
// 与项目步骤条同口径：阶段下存在至少一个未跳过任务时才视为启用阶段。
func (s *Store) ProjectConfigSnapshot(ctx context.Context, projectID string) (*ProjectConfigSnapshot, error) {
	project, err := s.GetProject(ctx, projectID)
	if err != nil || project == nil {
		return nil, err
	}
	milestones, err := s.ListMilestones(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var templates []PlaybookTaskTemplate
	if book, err := s.PlaybookForProjectType(ctx, project.Type); err != nil {
		return nil, err
	} else if book != nil {
		if templates, err = s.ListAllTaskTemplates(ctx, book.ID); err != nil {
			return nil, err
		}
	}
	types, err := s.ListTaskTypes(ctx, true)
	if err != nil {
		return nil, err
	}
	typeName := make(map[string]string, len(types))
	for _, t := range types {
		typeName[t.Code] = t.Name
	}
	tasksByStage := make(map[string][]PlaybookTaskTemplate, len(milestones))
	for _, tpl := range templates {
		stage := strings.TrimSpace(tpl.StageKey)
		if stage != "" {
			tasksByStage[stage] = append(tasksByStage[stage], tpl)
		}
	}
	rules, err := s.projectTaskRulesByProjects(ctx, []string{projectID})
	if err != nil {
		return nil, err
	}

	snap := &ProjectConfigSnapshot{
		ProjectID: project.ID, ProjectName: project.Name,
		Stages: []string{}, SkippedStages: []string{},
		StageTasks: []ProjectConfigStage{}, SkippedTasks: []ProjectConfigSkippedTask{},
	}
	seen := map[string]bool{}
	for _, milestone := range milestones {
		stage := strings.TrimSpace(milestone.Stage)
		if stage == "" || seen[stage] {
			continue
		}
		seen[stage] = true
		activeTasks := make([]ProjectConfigTask, 0, len(tasksByStage[stage]))
		stageHasActive := false
		for _, tpl := range tasksByStage[stage] {
			code := strings.TrimSpace(tpl.TaskTypeCode)
			if code == "" {
				continue
			}
			name := typeName[code]
			if name == "" {
				name = tpl.Name
			}
			skip := skipTaskByRules(rules, projectID, stage, code, project.Type)
			activeTasks = append(activeTasks, ProjectConfigTask{Code: code, Name: name, Skip: skip})
			if skip {
				snap.SkippedTasks = append(snap.SkippedTasks, ProjectConfigSkippedTask{
					Stage: stage, Code: code, Name: name,
				})
			} else {
				stageHasActive = true
			}
		}
		if stageHasActive {
			snap.Stages = append(snap.Stages, stage)
			snap.StageTasks = append(snap.StageTasks, ProjectConfigStage{Stage: stage, Tasks: activeTasks})
		} else {
			snap.SkippedStages = append(snap.SkippedStages, stage)
		}
	}
	return snap, nil
}
