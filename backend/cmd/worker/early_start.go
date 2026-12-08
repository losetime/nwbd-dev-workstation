package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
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

type blockedEarlyTask struct {
	Name string
	Role string
}

// releaseReadyEarlyTasks 检查所有带前置任务的任务类型：
// 前置全部完成、目标任务还没生成、目标阶段在当前阶段之后时：
//   - 岗位有人：生成一条「提前启动」待确认提议，不直接建任务；
//   - 岗位缺人：给部门经理生成「提前启动待加人」待办。
//
// 幂等：已有任务、已有提议、阶段未到都会跳过。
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

	agent, err := st.AgentByRole(ctx, "orchestrator")
	if err != nil {
		return err
	}
	if agent == nil {
		log.Warn("没有启用的流程管家，跳过提前启动提议", "project", project.ID)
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

	blocked := make([]blockedEarlyTask, 0, 4)
	proposed := 0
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
		ownerID, _, ownerName, role, missing, err := resolveTaskAssignment(
			ctx, st, projectID, tpl.StageKey, tt, tpl.Capability, pmID, pmJob, "", false, nil)
		if err != nil {
			return err
		}
		if missing {
			blocked = append(blocked, blockedEarlyTask{Name: tpl.Name, Role: role})
			continue
		}
		inserted, err := ensureEarlyStartProposal(ctx, st, log, project, agent, tt, tpl, ownerID, ownerName, role)
		if err != nil {
			return err
		}
		if inserted {
			proposed++
		}
	}

	syncEarlyStartBlockedTodo(ctx, st, log, project, blocked)
	if proposed > 0 {
		log.Info("生成提前启动提议", "project", project.ID, "count", proposed)
	}
	return nil
}

func ensureEarlyStartProposal(
	ctx context.Context, st *store.Store, log *slog.Logger,
	project *store.Project, agent *store.Actor,
	tt *store.TaskType, tpl *store.PlaybookTaskTemplate,
	ownerID, ownerName, role string,
) (bool, error) {
	payload, _ := json.Marshal(map[string]any{
		"stage": tpl.StageKey, "task_type_code": tt.Code,
		"depends_on": tt.DependsOn, "owner_id": ownerID,
		"owner_name": ownerName, "role": role,
	})
	reason := "前置任务已完成"
	if role != "" {
		reason += "，「" + role + "」岗位已安排 " + ownerName
	} else if ownerName != "" {
		reason += "，默认负责人 " + ownerName
	}
	reason += "，是否提前启动？"

	decisionID, inserted, err := st.CreateDecision(ctx, store.DecisionInput{
		AgentID: agent.ID, ProjectID: project.ID,
		Action: "task.early_start", TargetType: "project", TargetID: project.ID,
		Title: "提前启动「" + tpl.Name + "」", Reason: reason,
		Payload: payload, RiskLevel: "L2",
		IdempotencyKey: "proposal:early_start:" + project.ID + ":" + tt.Code,
	})
	if err != nil {
		return false, err
	}
	if inserted {
		emit(ctx, st, log, "agent", agent.ID, "task.early_start_proposed", "decision", decisionID, project.ID, map[string]any{
			"decision_id": decisionID, "task_type_code": tt.Code, "stage": tpl.StageKey,
			"owner_id": ownerID, "owner_name": ownerName,
		})
		log.Info("提前启动提议已生成", "project", project.ID, "task_type", tt.Code,
			"stage", tpl.StageKey, "owner", ownerName)
	}
	return inserted, nil
}

func syncEarlyStartBlockedTodo(
	ctx context.Context, st *store.Store, log *slog.Logger,
	project *store.Project, blocked []blockedEarlyTask,
) {
	if len(blocked) == 0 {
		if err := st.CompleteSystemTodos(ctx, project.ID, "early_start_blocked"); err != nil {
			log.Warn("完成提前启动待加人待办失败", "project", project.ID, "error", err)
		}
		return
	}
	names := make([]string, 0, len(blocked))
	roleSet := map[string]bool{}
	roles := make([]string, 0, 2)
	for _, item := range blocked {
		names = append(names, item.Name)
		if item.Role != "" && !roleSet[item.Role] {
			roleSet[item.Role] = true
			roles = append(roles, item.Role)
		}
	}
	sort.Strings(names)
	sort.Strings(roles)
	title := "提前启动待加人：" + strings.Join(names, "、")
	if len(roles) > 0 {
		title += "（缺「" + strings.Join(roles, "、") + "」岗位）"
	}

	bosses, err := st.DeptManagerIDs(ctx)
	if err != nil {
		log.Warn("读取部门经理失败，提前启动待办未生成", "project", project.ID, "error", err)
		return
	}
	for _, userID := range bosses {
		if err := st.UpsertSystemTodo(ctx, userID, project.ID, "early_start_blocked", title); err != nil {
			log.Warn("提前启动待办写入失败", "project", project.ID, "user", userID, "error", err)
		}
	}
	emit(ctx, st, log, "system", "", "project.early_start_blocked", "project", project.ID, project.ID, map[string]any{
		"tasks": blocked, "title": title,
	})
	log.Warn("提前启动岗位缺人", "project", project.ID, "title", title)
}

// executeEarlyStartDecision 部门经理/项目经理批准提前启动提议后创建任务。
func executeEarlyStartDecision(ctx context.Context, st *store.Store, log *slog.Logger, d *store.Decision) error {
	var payload struct {
		Stage        string `json:"stage"`
		TaskTypeCode string `json:"task_type_code"`
	}
	if err := json.Unmarshal(d.Payload, &payload); err != nil {
		return decisionError{"提前启动提议内容不合法"}
	}
	code := strings.TrimSpace(payload.TaskTypeCode)
	if code == "" {
		return decisionError{"提前启动提议缺少任务类型"}
	}
	project, err := st.GetProject(ctx, d.ProjectID)
	if err != nil || project == nil {
		return decisionError{"项目不存在"}
	}
	book, err := st.PlaybookForProjectType(ctx, project.Type)
	if err != nil || book == nil {
		return decisionError{"项目类型没有已发布的流程定义"}
	}
	tt, err := st.GetTaskType(ctx, code)
	if err != nil {
		return err
	}
	if tt == nil {
		return decisionError{"任务类型不存在：" + code}
	}
	tpl, err := st.TaskTemplateByType(ctx, book.ID, code)
	if err != nil {
		return err
	}
	if tpl == nil {
		return decisionError{"任务类型不在当前项目流程里：" + code}
	}

	exists, err := st.TaskTypeExistsInProject(ctx, project.ID, code)
	if err != nil {
		return err
	}
	if exists {
		if err := st.MarkDecisionExecuted(ctx, d.ID); err != nil {
			return err
		}
		emit(ctx, st, log, "agent", d.AgentID, "decision.executed", "decision", d.ID, project.ID, map[string]any{
			"action": d.Action, "task_type_code": code, "noop": true,
		})
		return nil
	}
	if st.TaskRuleSkipped(ctx, project.ID, tpl.StageKey, code) {
		return decisionError{"该任务所在阶段已被执行配置跳过"}
	}
	milestones, err := st.ListMilestones(ctx, project.ID)
	if err != nil {
		return err
	}
	milestoneDue := map[string]*time.Time{}
	for _, milestone := range milestones {
		milestoneDue[milestone.Stage] = milestone.PlanDue
		if milestone.Stage == tpl.StageKey && milestone.Status == "不适用" {
			return decisionError{"该任务所在阶段已标记为不适用"}
		}
	}

	types, err := st.ListTaskTypes(ctx, true)
	if err != nil {
		return err
	}
	typeByCode := make(map[string]*store.TaskType, len(types))
	for i := range types {
		typeByCode[types[i].Code] = &types[i]
	}
	satisfied, err := dependenciesSatisfied(ctx, st, project.ID, book, tt.DependsOn, typeByCode)
	if err != nil {
		return err
	}
	if !satisfied {
		return decisionError{"前置任务还没有全部完成，暂时不能提前启动"}
	}

	pmID, pmJob, _, err := pickOwner(ctx, st, project.ID, "")
	if err != nil {
		return err
	}
	ownerID, ownerJob, ownerName, role, missing, err := resolveTaskAssignment(
		ctx, st, project.ID, tpl.StageKey, tt, tpl.Capability, pmID, pmJob, "", false, nil)
	if err != nil {
		return err
	}
	if missing {
		return decisionError{"岗位「" + role + "」还没有项目成员，请先在「项目人员」里添加"}
	}

	start := time.Now()
	due := start.AddDate(0, 0, 7)
	if stageDue := milestoneDue[tpl.StageKey]; stageDue != nil {
		due = *stageDue
		if due.Before(start) {
			due = start.AddDate(0, 0, 7)
		}
	}
	execMode, _ := st.ResolveTaskRule(ctx, project.ID, tpl.StageKey, tt.Code)
	createdBy := d.DecidedBy
	if createdBy == "" {
		createdBy = ownerID
	}
	id, err := createEarlyTask(ctx, st, log, project, tt, tpl, ownerID, ownerJob, ownerName, createdBy, execMode, start, due)
	if err != nil {
		if isDuplicateTaskError(err) {
			_ = st.MarkDecisionExecuted(ctx, d.ID)
			return nil
		}
		return err
	}
	if err := st.MarkDecisionExecuted(ctx, d.ID); err != nil {
		return err
	}
	emit(ctx, st, log, "agent", d.AgentID, "decision.executed", "decision", d.ID, project.ID, map[string]any{
		"action": d.Action, "task_type_code": code, "task_id": id,
	})
	return nil
}

func createEarlyTask(
	ctx context.Context, st *store.Store, log *slog.Logger,
	project *store.Project, tt *store.TaskType, tpl *store.PlaybookTaskTemplate,
	ownerID, ownerJob, ownerName, createdBy, execMode string, start, due time.Time,
) (string, error) {
	id, err := st.CreateTask(ctx, project.ID, store.TaskInput{
		Name: tpl.Name, Stage: tpl.StageKey, OwnerID: ownerID, JobType: ownerJob,
		PlanStart: &start, PlanDue: &due, EstimateHours: tpl.EstimateHours,
		CreatedBy: createdBy, TaskType: tt.Name, TaskTypeCode: tt.Code,
		ArchiveFolder: tt.ArchiveFolder, ArchiveTarget: tt.ArchiveTarget,
		RecommendedPlatform: tt.RecommendedPlatform, RecommendedModel: tt.RecommendedModel,
		Skills:        mergeTaskSkills(tt.Skills, parseSkills(tpl.Skills)),
		ExecutionMode: execMode,
	})
	if err != nil {
		return "", err
	}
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
	return id, nil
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
