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

type blockedTaskOwner struct {
	Name string
	Role string
}

// issueReadyTasks 按统一依赖规则检查所有任务：
//   - 没有前置的任务在阶段启动时下发；
//   - 有前置的任务等前置全部完成后处理；
//   - 目标阶段在当前阶段或之前：有负责人直接下发；
//   - 目标阶段在当前阶段之后：有负责人生成跨阶段下发提议；
//   - 缺负责人：给部门经理生成「任务缺少负责人」待办。
//
// 幂等：已有任务、已有提议、前置未完成都会跳过。
func issueReadyTasks(ctx context.Context, st *store.Store, log *slog.Logger, projectID string) error {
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
	currentStageHasPlan := stageHasPlanTask(ctx, st, project, project.CurrentStage)
	// 项目策划阶段的任务由部门经理确认后生成，批准之前不自动补；
	// 批准之后（含已执行）补人重试要走正常依赖规则，避免任务被静默丢弃。
	batchApproved := false
	if currentStageHasPlan {
		batchApproved, err = st.StageBatchApproved(ctx, projectID, project.CurrentStage)
		if err != nil {
			return err
		}
	}
	agent, _ := st.AgentByRole(ctx, "orchestrator")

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

	pmID, pmJob, _, ownerErr := pickOwner(ctx, st, projectID, "")
	if ownerErr != nil {
		log.Warn("项目没有在任项目经理，按依赖下发时仅使用岗位负责人", "project", projectID, "error", ownerErr)
		pmID, pmJob = "", ""
	}

	blocked := make([]blockedTaskOwner, 0, 4)
	created, proposed := 0, 0
	for i := range types {
		tt := &types[i]
		if !tt.Enabled {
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
		if !ok {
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
		// 并行支线阶段（blocking=false）：start_after 完成后自动启动并创建任务，
		// 不参与阶段顺序判断、不发跨阶段提案、不改 current_stage。
		parallel := isParallelStage(book, tpl.StageKey)
		if parallel {
			if !parallelStageReady(book, milestoneStatus, tpl.StageKey) {
				continue // 启动时机未到，本轮不下发
			}
			if milestoneStatus[tpl.StageKey] == "未开始" &&
				markStageInProgress(ctx, st, log, project.ID, tpl.StageKey, milestones) {
				milestoneStatus[tpl.StageKey] = "进行中"
			}
		}
		// 项目策划阶段的其余任务由部门经理确认后生成，不在这里补。
		if targetOrder == currentOrder && currentStageHasPlan && !batchApproved &&
			tt.Code != store.TaskTypeProjectPlanCode {
			continue
		}

		if len(tt.DependsOn) > 0 {
			satisfied, err := dependenciesSatisfied(ctx, st, projectID, book, tt.DependsOn, typeByCode)
			if err != nil {
				return err
			}
			if !satisfied {
				continue
			}
		} else if targetOrder > currentOrder && !parallel {
			// 后续阶段的无前置任务，等阶段启动时统一下发（并行支线已就绪则直接下发）。
			continue
		}

		ownerID, ownerJob, ownerName, role, missing, err := resolveTaskAssignment(
			ctx, st, projectID, tpl.StageKey, tt, tpl.Capability, pmID, pmJob, "", false, nil)
		if err != nil {
			return err
		}
		if missing || ownerID == "" {
			blocked = append(blocked, blockedTaskOwner{Name: tpl.Name, Role: role})
			continue
		}

		if targetOrder > currentOrder && !parallel {
			if agent == nil {
				log.Warn("没有启用的流程管家，跨阶段任务未生成提议", "project", projectID, "task_type", tt.Code)
				continue
			}
			inserted, err := ensureCrossStageProposal(ctx, st, log, project, agent, tt, tpl, ownerID, ownerName, role)
			if err != nil {
				return err
			}
			if inserted {
				proposed++
			}
			continue
		}

		start, due := taskWindow(tpl.StageKey, milestoneDue)
		execMode, _ := st.ResolveTaskRule(ctx, projectID, tpl.StageKey, tt.Code)
		createdBy := pmID
		if createdBy == "" {
			createdBy = ownerID
		}
		if _, err := createTaskFromTemplate(ctx, st, log, project, tt, tpl,
			ownerID, ownerJob, ownerName, createdBy, execMode, start, due); err != nil {
			if isDuplicateTaskError(err) {
				continue
			}
			return err
		}
		created++
	}

	syncMissingOwnerTodo(ctx, st, log, project, blocked)
	if created > 0 || proposed > 0 {
		log.Info("按依赖处理任务完成", "project", projectID, "created", created, "proposed", proposed)
	}
	return nil
}

func ensureCrossStageProposal(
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
	// 与提议展示共用同一份文案生成，保证提议上显示的负责人就是批准后下发的人
	reason := store.CrossStageIssueReason(tpl.StageKey, role, ownerName)

	idempotencyKey := "proposal:cross_stage_issue:" + project.ID + ":" + tt.Code
	input := store.DecisionInput{
		AgentID: agent.ID, ProjectID: project.ID,
		Action: "task.cross_stage_issue", TargetType: "project", TargetID: project.ID,
		Title: "跨阶段下发「" + tpl.Name + "」", Reason: reason,
		Payload: payload, RiskLevel: "L2",
		IdempotencyKey: idempotencyKey,
	}
	decisionID, inserted, err := st.CreateDecision(ctx, input)
	if err != nil {
		return false, err
	}
	if !inserted {
		// 幂等键被上一轮消费（提案已执行 / 执行失败）时，旧提案不会再产出任务；
		// 释放旧键让既有流程再出一轮提案（仍需项目经理确认），避免任务静默丢失。
		released, relErr := st.ReleaseConsumedProposalKey(ctx, idempotencyKey)
		if relErr != nil {
			log.Warn("释放跨阶段提案幂等键失败", "project", project.ID, "task_type", tt.Code, "error", relErr)
		} else if released {
			decisionID, inserted, err = st.CreateDecision(ctx, input)
			if err != nil {
				return false, err
			}
		}
	}
	if inserted {
		emit(ctx, st, log, "agent", agent.ID, "task.cross_stage_issue_proposed", "decision", decisionID, project.ID, map[string]any{
			"decision_id": decisionID, "task_type_code": tt.Code, "stage": tpl.StageKey,
			"owner_id": ownerID, "owner_name": ownerName,
		})
		log.Info("跨阶段下发提议已生成", "project", project.ID, "task_type", tt.Code,
			"stage", tpl.StageKey, "owner", ownerName)
	}
	return inserted, nil
}

func syncMissingOwnerTodo(
	ctx context.Context, st *store.Store, log *slog.Logger,
	project *store.Project, blocked []blockedTaskOwner,
) {
	if len(blocked) == 0 {
		if err := st.CompleteSystemTodos(ctx, project.ID, "task_missing_owner"); err != nil {
			log.Warn("完成任务缺少负责人待办失败", "project", project.ID, "error", err)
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
	title := "任务缺少负责人：" + strings.Join(names, "、")
	if len(roles) > 0 {
		title += "（缺「" + strings.Join(roles, "、") + "」岗位）"
	}

	bosses, err := st.DeptManagerIDs(ctx)
	if err != nil {
		log.Warn("读取部门经理失败，任务缺少负责人待办未生成", "project", project.ID, "error", err)
		return
	}
	for _, userID := range bosses {
		if err := st.UpsertSystemTodo(ctx, userID, project.ID, "task_missing_owner", title); err != nil {
			log.Warn("任务缺少负责人待办写入失败", "project", project.ID, "user", userID, "error", err)
		}
	}
	emit(ctx, st, log, "system", "", "project.task_missing_owner", "project", project.ID, project.ID, map[string]any{
		"tasks": blocked, "title": title,
	})
	log.Warn("任务缺少负责人", "project", project.ID, "title", title)
}

// executeCrossStageIssueDecision 批准跨阶段下发提议后创建任务。
func executeCrossStageIssueDecision(ctx context.Context, st *store.Store, log *slog.Logger, d *store.Decision) error {
	var payload struct {
		Stage        string `json:"stage"`
		TaskTypeCode string `json:"task_type_code"`
	}
	if err := json.Unmarshal(d.Payload, &payload); err != nil {
		return decisionError{"跨阶段下发提议内容不合法"}
	}
	code := strings.TrimSpace(payload.TaskTypeCode)
	if code == "" {
		return decisionError{"跨阶段下发提议缺少任务类型"}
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
		return decisionError{"前置任务还没有全部完成，暂时不能下发"}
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
	if missing || ownerID == "" {
		return decisionError{"岗位「" + role + "」还没有项目成员，请先在「项目人员」里添加"}
	}

	start, due := taskWindow(tpl.StageKey, milestoneDue)
	execMode, _ := st.ResolveTaskRule(ctx, project.ID, tpl.StageKey, tt.Code)
	createdBy := d.DecidedBy
	if createdBy == "" {
		createdBy = ownerID
	}
	id, err := createTaskFromTemplate(ctx, st, log, project, tt, tpl,
		ownerID, ownerJob, ownerName, createdBy, execMode, start, due)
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

func createTaskFromTemplate(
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
	_ = st.AddTaskEvent(ctx, id, "dependency",
		"前置任务已完成，按依赖下发；阶段："+tpl.StageKey, "", "system", "info", 0)
	_, _ = st.CreateNotification(ctx, ownerID, "task_assigned",
		"任务已下发："+tpl.Name,
		"项目「"+project.Name+"」的前置任务已完成，任务已下发。",
		"/tasks/"+id, "task_assigned:"+id)
	remindTaskTemplate(ctx, st, log, project.ID, id, ownerID, tpl.Name, tt)
	emit(ctx, st, log, "system", "", "task.created", "task", id, project.ID, map[string]any{
		"name": tpl.Name, "stage": tpl.StageKey, "task_type_code": tt.Code,
		"owner_id": ownerID, "depends_on": tt.DependsOn,
	})
	log.Info("按依赖下发任务", "project", project.ID, "task", id, "task_type", tt.Code,
		"stage", tpl.StageKey, "owner", ownerName)
	return id, nil
}

func taskWindow(stage string, milestoneDue map[string]*time.Time) (time.Time, time.Time) {
	now := time.Now()
	due := now.AddDate(0, 0, 7)
	if stageDue := milestoneDue[stage]; stageDue != nil {
		due = *stageDue
		if due.Before(now) {
			due = now.AddDate(0, 0, 7)
		}
	}
	return now, due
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
