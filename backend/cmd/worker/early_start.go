package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"nwbd-dev-workstation/internal/store"
)

// stageOrderMap 把阶段 key 和显示名都映射到顺序号，兼容历史数据里两种写法。
func stageOrderMap(book *store.Playbook) map[string]int {
	out := map[string]int{}
	if book == nil {
		return out
	}
	for _, stage := range book.Stages {
		if strings.TrimSpace(stage.Key) != "" {
			out[stage.Key] = stage.SortOrder
		}
		if strings.TrimSpace(stage.Name) != "" {
			out[stage.Name] = stage.SortOrder
		}
	}
	return out
}

func stageOrderOf(book *store.Playbook, stage string) (int, bool) {
	stage = strings.TrimSpace(stage)
	if stage == "" {
		return 0, false
	}
	order, ok := stageOrderMap(book)[stage]
	return order, ok
}

// releaseReadyEarlyTasks 检查所有带前置任务的任务类型：
// 前置全部完成、目标任务还没生成、目标阶段在当前阶段之后，就提前生成。
// 幂等：已有任务、阶段未到、岗位缺人都会跳过。
func releaseReadyEarlyTasks(ctx context.Context, st *store.Store, log *slog.Logger, projectID string) error {
	project, err := st.GetProject(ctx, projectID)
	if err != nil {
		return err
	}
	if project == nil {
		return nil
	}
	book, err := st.PlaybookForProjectType(ctx, project.Type)
	if err != nil {
		return err
	}
	if book == nil {
		return nil
	}
	currentOrder, ok := stageOrderOf(book, project.CurrentStage)
	if !ok {
		return nil
	}

	milestones, err := st.ListMilestones(ctx, projectID)
	if err != nil {
		return err
	}
	milestoneStatus := map[string]string{}
	milestoneDue := map[string]*time.Time{}
	for _, milestone := range milestones {
		milestoneStatus[milestone.Stage] = milestone.Status
		milestoneDue[milestone.Stage] = milestone.PlanDue
	}

	types, err := st.ListTaskTypes(ctx, true)
	if err != nil {
		return err
	}
	typeByCode := make(map[string]*store.TaskType, len(types))
	for i := range types {
		typeByCode[types[i].Code] = &types[i]
	}

	today := time.Now()
	created := 0
	for i := range types {
		tt := &types[i]
		if !tt.Enabled || len(tt.DependsOn) == 0 {
			continue
		}
		tpl, err := st.TaskTemplateByType(ctx, book.ID, tt.Code)
		if err != nil {
			return err
		}
		if tpl == nil {
			continue
		}
		targetOrder, ok := stageOrderOf(book, tpl.StageKey)
		if !ok || targetOrder <= currentOrder {
			continue
		}
		if milestoneStatus[tpl.StageKey] == "不适用" {
			continue
		}
		if st.TaskRuleSkipped(ctx, projectID, tpl.StageKey, tt.Code) {
			continue
		}
		exists, err := st.TaskTypeExistsInProject(ctx, projectID, tt.Code)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		satisfied, err := dependenciesSatisfied(ctx, st, projectID, book, tt.DependsOn, typeByCode)
		if err != nil {
			return err
		}
		if !satisfied {
			continue
		}

		pmID, pmJob, _, err := pickOwner(ctx, st, projectID, "")
		if err != nil {
			return err
		}
		ownerID, ownerJob, ownerName, role, missing, err := resolveTaskAssignment(
			ctx, st, projectID, tpl.StageKey, tt, tpl.Capability, pmID, pmJob, "", false, nil)
		if err != nil {
			return err
		}
		if missing {
			notifyEarlyStartBlocked(ctx, st, log, project, tt, role)
			continue
		}

		start := today
		due := today.AddDate(0, 0, 7)
		if stageDue := milestoneDue[tpl.StageKey]; stageDue != nil {
			due = *stageDue
			if due.Before(today) {
				due = today.AddDate(0, 0, 7)
			}
		}
		execMode, _ := st.ResolveTaskRule(ctx, projectID, tpl.StageKey, tt.Code)
		id, err := st.CreateTask(ctx, projectID, store.TaskInput{
			Name: tpl.Name, Stage: tpl.StageKey, OwnerID: ownerID, JobType: ownerJob,
			PlanStart: &start, PlanDue: &due, EstimateHours: tpl.EstimateHours,
			CreatedBy: pmID, TaskType: tt.Name, TaskTypeCode: tt.Code,
			ArchiveFolder: tt.ArchiveFolder, ArchiveTarget: tt.ArchiveTarget,
			RecommendedPlatform: tt.RecommendedPlatform, RecommendedModel: tt.RecommendedModel,
			Skills:        mergeTaskSkills(tt.Skills, parseSkills(tpl.Skills)),
			ExecutionMode: execMode,
		})
		if err != nil {
			if isDuplicateTaskError(err) {
				continue
			}
			return err
		}
		created++
		_ = st.AddTaskEvent(ctx, id, "early_start",
			"提前启动：前置任务已完成，可先于「"+tpl.StageKey+"」阶段开始", "", "system", "info", 0)
		_, _ = st.CreateNotification(ctx, ownerID, "task_assigned",
			"提前任务："+tpl.Name,
			"项目「"+project.Name+"」的前置任务已完成，可以提前开始。",
			"/tasks/"+id, "task_assigned:"+id)
		emit(ctx, st, log, "system", "", "task.created", "task", id, project.ID, map[string]any{
			"name": tpl.Name, "stage": tpl.StageKey, "task_type_code": tt.Code,
			"owner_id": ownerID, "early_start": true, "depends_on": tt.DependsOn,
		})
		log.Info("提前启动任务", "project", project.ID, "task", id, "task_type", tt.Code,
			"stage", tpl.StageKey, "owner", ownerName)
	}
	if created > 0 {
		log.Info("提前启动任务完成", "project", project.ID, "count", created)
	}
	return nil
}

func isDuplicateTaskError(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func dependenciesSatisfied(
	ctx context.Context, st *store.Store, projectID string, book *store.Playbook,
	deps []string, typeByCode map[string]*store.TaskType,
) (bool, error) {
	for _, code := range deps {
		if typeByCode[code] != nil {
			tpl, err := st.TaskTemplateByType(ctx, book.ID, code)
			if err != nil {
				return false, err
			}
			if tpl != nil && st.TaskRuleSkipped(ctx, projectID, tpl.StageKey, code) {
				continue
			}
		}
		ok, err := st.HasCompletedTaskType(ctx, projectID, code)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func notifyEarlyStartBlocked(
	ctx context.Context, st *store.Store, log *slog.Logger,
	project *store.Project, tt *store.TaskType, role string,
) {
	title := "提前任务待分配：" + tt.Name
	body := "项目「" + project.Name + "」的「" + tt.Name + "」前置任务已完成，但「" +
		role + "」岗位还没有人。请先在「项目人员」里添加。"
	link := "/projects/" + project.ID
	dedup := "early_start_role:" + project.ID + ":" + tt.Code

	seen := map[string]bool{}
	notify := func(userIDs []string) {
		for _, userID := range userIDs {
			if userID == "" || seen[userID] {
				continue
			}
			seen[userID] = true
			if _, err := st.CreateNotification(ctx, userID, "system_todo", title, body, link, dedup); err != nil {
				log.Warn("提前任务缺人通知失败", "project", project.ID, "user", userID, "error", err)
			}
		}
	}
	if ids, err := st.ProjectManagerIDs(ctx, project.ID); err == nil {
		notify(ids)
	}
	if ids, err := st.DeptManagerIDs(ctx); err == nil {
		notify(ids)
	}
	emit(ctx, st, log, "system", "", "project.early_start_blocked", "project", project.ID, project.ID, map[string]any{
		"task_type": tt.Code, "role": role,
	})
	log.Warn("提前任务岗位缺人", "project", project.ID, "task_type", tt.Code, "role", role)
}
