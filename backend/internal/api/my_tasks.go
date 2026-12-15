package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/domain"
	"nwbd-dev-workstation/internal/metrics"
	"nwbd-dev-workstation/internal/store"
)

// notifyTransfer 转派后给新负责人和旧负责人各写一条通知，并清掉旧负责人的未读。
func (a *API) notifyTransfer(ctx context.Context, task *store.BoardTask, newOwnerID, newOwnerName string) {
	link := "/tasks/" + task.ID
	key := fmt.Sprintf("task_transfer:%s:%s:%d", task.ID, newOwnerID, time.Now().UnixNano())
	_, _ = a.store.CreateNotification(ctx, newOwnerID, "task_transfer",
		"「"+task.Name+"」已转给你负责",
		"「"+task.OwnerName+"」把任务转给你了，请注意查收任务待办。", link, key)
	if task.OwnerID != "" {
		// 先清掉旧负责人与该任务相关的未读，再写「已转出」，避免把这条也标成已读。
		if err := a.store.MarkTaskNotificationsRead(ctx, task.OwnerID, task.ID); err != nil {
			a.log.Warn("清理旧负责人未读通知失败", "task", task.ID, "error", err)
		}
		_, _ = a.store.CreateNotification(ctx, task.OwnerID, "task_transfer",
			"「"+task.Name+"」已转出",
			"已转为「"+newOwnerName+"」负责，后续不会再收到该任务待办。", link, key+":old")
	}
}

// taskView 是看板接口的任务结构。
func taskView(t *store.BoardTask) map[string]any {
	var result any
	if t.ResultSummary != "" || len(t.Artifacts) > 0 {
		result = map[string]any{
			"summary":     t.ResultSummary,
			"artifacts":   t.Artifacts,
			"agent":       t.ResultAgent,
			"finished_at": t.FinishedAt,
		}
	}
	return map[string]any{
		"id":                   t.ID,
		"project_id":           t.ProjectID,
		"project_name":         t.ProjectName,
		"stage":                t.Stage,
		"name":                 t.Name,
		"description":          t.Description,
		"priority":             t.Priority,
		"tags":                 t.Tags,
		"links":                t.Links,
		"owner_id":             t.OwnerID,
		"owner_name":           t.OwnerName,
		"job_type":             t.JobType,
		"plan_start":           t.PlanStart,
		"plan_due":             t.PlanDue,
		"actual_done":          t.ActualDone,
		"status":               t.Status,
		"void_reason":          t.VoidReason,
		"estimate_hours":       t.EstimateHours,
		"actual_hours":         t.ActualHours,
		"overdue":              metrics.IsTaskOverdue(t.Status, t.PlanDue, time.Now()),
		"result":               result,
		"skill":                skillView(t),
		"skills":               skillsView(t),
		"attempt_count":        t.AttemptCount,
		"last_event_at":        t.LastEventAt,
		"updated_at":           t.UpdatedAt,
		"created_at":           t.CreatedAt,
		"created_by":           t.CreatedBy,
		"creator_name":         t.CreatorName,
		"task_type":            t.TaskType,
		"task_type_code":       t.TaskTypeCode,
		"archive_folder":       t.ArchiveFolder,
		"recommended_platform": t.RecommendedPlatform,
		"recommended_model":    t.RecommendedModel,
		"subtask_total":        t.SubtaskTotal,
		"subtask_done":         t.SubtaskDone,
		"approval_instance_id": t.ApprovalInstanceID,
		"approval_status":      t.ApprovalStatus,
		"approval_node_name":   t.ApprovalNodeName,
		"restart_requested_at": t.RestartRequestedAt,
		"review_status":        t.ReviewStatus,
		"review_rounds":        t.ReviewRounds,
		"reviewer_actor_id":    t.ReviewerActorID,
		"executor_feedback":    t.ExecutorFeedback,
		"archive_status":       t.ArchiveStatus,
		"archive_error":        t.ArchiveError,
		"agent_state":          t.AgentState,
		"input_request_id":     t.InputRequestID,
		"executor_actor_id":    t.ExecutorActorID,
		"executor_error":       t.ExecutorError,
		"execution_mode":       t.ExecutionMode,
		"input_requirements":   json.RawMessage(inputRequirements(t)),
	}
}

func inputRequirements(t *store.BoardTask) []byte {
	if len(t.InputRequirements) == 0 {
		return []byte("[]")
	}
	return t.InputRequirements
}

func skillView(t *store.BoardTask) any { // 兼容字段：旧脚本只认 skill，取第一个绑定的技能。
	if len(t.Skills) > 0 {
		return map[string]any{"name": t.Skills[0].Name, "version": t.Skills[0].Version}
	}
	if t.SkillName == "" {
		return nil
	}
	return map[string]any{"name": t.SkillName, "version": t.SkillVersion}
}

// skillsView 任务绑定的多个技能（总是数组，空时返回 []）。
func skillsView(t *store.BoardTask) []store.TaskSkill {
	if t.Skills == nil {
		return []store.TaskSkill{}
	}
	return t.Skills
}

// normalizeSkills 规整技能列表：去空白、按名称去重、最多 10 个；nil 表示调用方未提交该字段。
func normalizeSkills(in *[]store.TaskSkill) *[]store.TaskSkill {
	if in == nil {
		return nil
	}
	out := make([]store.TaskSkill, 0, len(*in))
	seen := map[string]bool{}
	for _, sk := range *in {
		name := strings.TrimSpace(sk.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, store.TaskSkill{Name: name, Version: sk.Version})
		if len(out) >= 10 {
			break
		}
	}
	return &out
}

// GET /api/my/tasks
func (a *API) listMyTasks(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	filter := store.BoardFilter{
		OwnerID: user.ID,
		Status:  strings.TrimSpace(r.URL.Query().Get("status")),
		Keyword: strings.TrimSpace(r.URL.Query().Get("keyword")),
		All:     isBoss(user) && r.URL.Query().Get("scope") == "all",
	}
	items, stats, err := a.store.ListBoardTasks(r.Context(), filter)
	if err != nil {
		a.fail(w, "读取任务失败", err)
		return
	}
	views := make([]map[string]any, 0, len(items))
	for i := range items {
		views = append(views, taskView(&items[i]))
	}
	writeOK(w, map[string]any{"items": views, "stats": stats})
}

// GET /api/my/tasks/{id}
func (a *API) getMyTask(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, "读取任务失败", err)
		return
	}
	if task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return
	}
	canView, err := a.canViewTask(r, user, task)
	if err != nil {
		a.fail(w, "校验任务权限失败", err)
		return
	}
	if !canView {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只能查看自己名下的任务", nil)
		return
	}
	events, err := a.store.ListTaskEvents(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "读取任务时间线失败", err)
		return
	}
	artifacts, err := a.store.ListArtifacts(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "读取产出失败", err)
		return
	}
	subtasks, err := a.store.ListSubtasks(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "读取子任务失败", err)
		return
	}
	review, err := a.store.LatestReview(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "读取复核记录失败", err)
		return
	}
	canReview := false
	if task.ReviewStatus == "待确认" {
		if isBoss(user) || task.OwnerID == user.ID {
			canReview = true
		} else if manager, err := a.store.IsProjectManager(r.Context(), task.ProjectID, user.ID); err == nil {
			canReview = manager
		}
	}
	canDelete := task.Source == "manual"
	if canDelete && !isBoss(user) {
		manager, merr := a.store.IsProjectManager(r.Context(), task.ProjectID, user.ID)
		canDelete = merr == nil && manager
	}
	templateName, templatePath := "", ""
	if tt, terr := a.store.GetTaskType(r.Context(), task.TaskTypeCode); terr == nil && tt != nil {
		templatePath = strings.TrimSpace(tt.TemplatePath)
		if templatePath != "" {
			templateName = path.Base(templatePath)
		}
	}
	projectRepoURL, projectBranch, projectCode := "", "", ""
	if project, perr := a.store.GetProject(r.Context(), task.ProjectID); perr == nil && project != nil {
		projectRepoURL = strings.TrimSpace(project.RepoURL)
		projectBranch = project.DefaultBranch
		projectCode = project.Code
	}
	writeOK(w, map[string]any{
		"task":          taskView(task),
		"events":        events,
		"artifacts":     artifactsView(artifacts),
		"subtasks":      subtasks,
		"review":        reviewView(review),
		"can_edit":      a.canEditTask(r.Context(), user, task),
		"can_delete":    canDelete,
		"can_operate":   task.OwnerID == user.ID,
		"can_review":    canReview,
		"is_owner":      task.OwnerID == user.ID,
		"creator_name":  task.CreatorName,
		"template_name": templateName,
		"template_path": templatePath,
		// 项目代码仓库（事实来源）：编码任务未绑定仓库时不允许开始，MCP 也不展示任务包
		"project_code":   projectCode,
		"repo_url":       projectRepoURL,
		"default_branch": projectBranch,
		// 技能库地址：任务详情里的技能可以跳到线上技能库页
		"skills_base": a.cfg.SkillsBase,
	})
}

// canViewTask 负责人 / 本项目 PM / 部门经理。
func (a *API) canViewTask(r *http.Request, user *store.Person, task *store.BoardTask) (bool, error) {
	if isBoss(user) || task.OwnerID == user.ID {
		return true, nil
	}
	return a.store.IsProjectManager(r.Context(), task.ProjectID, user.ID)
}

// canEditTask 任务下发人、部门经理（旧数据兜底）或本项目项目经理可以编辑内容。
// 智能体按提议生成的任务下发人是批准人，项目经理需要能接手调整负责人和计划。
func (a *API) canEditTask(ctx context.Context, user *store.Person, task *store.BoardTask) bool {
	if task.CreatedBy == user.ID {
		return true
	}
	if task.CreatedBy == "" && isBoss(user) {
		return true
	}
	manager, err := a.store.IsProjectManager(ctx, task.ProjectID, user.ID)
	return err == nil && manager
}

// PATCH /api/my/tasks/{id}/status
func (a *API) updateMyTaskStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	var payload struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &payload); err != nil || !domain.IsValid(domain.TaskStatuses, payload.Status) {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_STATUS", "任务状态取值不合法", nil)
		return
	}
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil || task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return
	}
	if rejectIfVoided(w, task.Status) {
		return
	}
	if task.OwnerID != user.ID {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "任务状态由负责人操作", nil)
		return
	}
	if payload.Status == "已废弃" {
		manager, _ := a.store.IsProjectManager(r.Context(), task.ProjectID, user.ID)
		if !manager && !isBoss(user) {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "取消任务需要项目经理操作", nil)
			return
		}
	}
	if payload.Status == "已完成" {
		if gate := a.taskPackageGate(r.Context(), task); gate != "" {
			writeError(w, http.StatusConflict, "PACKAGES_NOT_READY", gate, nil)
			return
		}
	}

	if err := a.store.UpdateTaskStatus(r.Context(), task.ID, payload.Status, nil); err != nil {
		a.fail(w, "更新任务状态失败", err)
		return
	}
	if payload.Status == "已完成" {
		_ = a.store.RecordManualLabor(r.Context(), task.ID, store.LaborActionOther, user.ID, user.Name, "手动完成任务")
		_ = a.store.AutoSettleLaborOnComplete(r.Context(), task.ID, user.ID, user.Name)
	}
	a.store.AddTaskEvent(r.Context(), task.ID, "status",
		"状态 "+task.Status+" → "+payload.Status, user.ID, user.Name, "info", task.AttemptCount)
	eventType := "task.status_changed"
	if payload.Status == "已完成" {
		eventType = "task.completed"
	}
	a.emitEvent(r, eventType, "task", task.ID, task.ProjectID, map[string]any{
		"name": task.Name, "stage": task.Stage, "owner_id": task.OwnerID,
		"task_type": task.TaskType, "task_type_code": task.TaskTypeCode,
		"from": task.Status, "to": payload.Status,
	})
	writeOK(w, map[string]any{"ok": true})
}

// DELETE /api/my/tasks/{id} 删除人工下发的任务（仅项目经理 / 部门经理）。
func (a *API) deleteMyTask(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, "读取任务失败", err)
		return
	}
	if task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return
	}
	if !isBoss(user) {
		manager, err := a.store.IsProjectManager(r.Context(), task.ProjectID, user.ID)
		if err != nil {
			a.fail(w, "校验项目权限失败", err)
			return
		}
		if !manager {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "只有项目经理或部门经理可以删除任务", nil)
			return
		}
	}
	if task.Source != "manual" {
		writeError(w, http.StatusConflict, "NOT_MANUAL_TASK", "只能删除人工下发的任务", nil)
		return
	}
	deleted, err := a.store.DeleteManualTask(r.Context(), task.ID)
	if err != nil {
		if errors.Is(err, store.ErrTaskRunning) {
			writeError(w, http.StatusConflict, "TASK_RUNNING", "任务正在执行中，暂时不能删除", nil)
			return
		}
		a.fail(w, "删除任务失败", err)
		return
	}
	if !deleted {
		writeError(w, http.StatusConflict, "DELETE_REJECTED", "任务不是人工下发任务或已被删除", nil)
		return
	}
	a.writeAudit(r, "task.delete", "task", task.ID, map[string]any{
		"name": task.Name, "project_id": task.ProjectID, "actor": user.Name,
	})
	writeOK(w, map[string]any{"ok": true})
}

// POST /api/my/tasks/{id}/log 记录一条进展。
func (a *API) logMyTask(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	var payload struct {
		Message string `json:"message"`
	}
	if err := decodeJSON(r, &payload); err != nil || strings.TrimSpace(payload.Message) == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "进展内容不能为空", nil)
		return
	}
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil || task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return
	}
	if rejectIfVoided(w, task.Status) {
		return
	}
	if task.OwnerID != user.ID && !isBoss(user) {
		manager, _ := a.store.IsProjectManager(r.Context(), task.ProjectID, user.ID)
		if !manager {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "只能记录自己名下任务的进展", nil)
			return
		}
	}
	if err := a.store.AddTaskEvent(r.Context(), task.ID, "log", payload.Message, user.ID, user.Name, "info", task.AttemptCount); err != nil {
		a.fail(w, "记录进展失败", err)
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

// POST /api/my/tasks/{id}/complete 提交结果并完成。
func (a *API) completeMyTask(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	var payload struct {
		Summary string `json:"summary"`
		// Artifacts 仅为兼容旧客户端保留：结果里的产出由服务端按执行轮次选取，
		// 只收本次执行上传的文件，不再采用调用方传来的清单。
		Artifacts []string `json:"artifacts"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "请求体不合法", nil)
		return
	}
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil || task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return
	}
	if rejectIfVoided(w, task.Status) {
		return
	}
	if task.OwnerID != user.ID && !isBoss(user) {
		manager, _ := a.store.IsProjectManager(r.Context(), task.ProjectID, user.ID)
		if !manager {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "只能完成自己名下的任务", nil)
			return
		}
	}

	// 结果里的产出由服务端按本次执行轮次选取（见 store.CompleteTask），
	// 不采用 payload.Artifacts，避免历史产出串进本次结果。
	// 「项目策划」任务至少要有一版策划书产出（本次轮次优先；重开未重跑时可沿用历史产出）。
	isPlan := isPlanTask(task)
	reusedPlanAttempt := 0
	if isPlan {
		arts, artErr := a.store.ListArtifacts(r.Context(), task.ID)
		if artErr != nil {
			a.fail(w, "读取产出失败", artErr)
			return
		}
		hasCurrentPlan := false
		latestPrev := 0
		for i := range arts {
			if !strings.HasSuffix(strings.ToLower(arts[i].Name), ".docx") {
				continue
			}
			if arts[i].Attempt == task.AttemptCount {
				hasCurrentPlan = true
				break
			}
			if arts[i].Attempt > latestPrev {
				latestPrev = arts[i].Attempt
			}
		}
		if !hasCurrentPlan {
			if latestPrev > 0 {
				reusedPlanAttempt = latestPrev
			} else {
				writeError(w, http.StatusUnprocessableEntity, "PLAN_REQUIRED",
					"请先在「产出」里上传项目策划书（.docx）再完成任务", nil)
				return
			}
		}
	}
	if gate := a.taskPackageGate(r.Context(), task); gate != "" {
		writeError(w, http.StatusConflict, "PACKAGES_NOT_READY", gate, nil)
		return
	}
	_ = a.store.RecordManualLabor(r.Context(), task.ID, store.LaborActionOther, user.ID, user.Name, "手动完成任务")
	if err := a.store.CompleteTask(r.Context(), task.ID, "已完成", payload.Summary, user.Name); err != nil {
		a.fail(w, "提交结果失败", err)
		return
	}
	a.store.AddTaskEvent(r.Context(), task.ID, "done", "任务已完成", user.ID, user.Name, "success", task.AttemptCount)
	if reusedPlanAttempt > 0 {
		a.store.AddTaskEvent(r.Context(), task.ID, "artifact", fmt.Sprintf("沿用第 %d 次执行的项目策划书产出完成任务", reusedPlanAttempt), user.ID, user.Name, "info", task.AttemptCount)
	}

	// 策划书内容写回项目：进度计划 → 阶段计划，经费计划 → 预算
	if isPlan {
		if n, applyErr := a.applyPlanToProject(r.Context(), task.ProjectID); applyErr != nil {
			a.log.Warn("按策划书回填项目失败", "project", task.ProjectID, "task", task.ID, "error", applyErr)
			a.store.AddTaskEvent(r.Context(), task.ID, "plan",
				"策划书已上传，但内容写入项目失败："+applyErr.Error(), "", "system", "warn", task.AttemptCount)
		} else {
			a.store.AddTaskEvent(r.Context(), task.ID, "plan",
				fmt.Sprintf("已按策划书填充阶段计划与预算（阶段 %d 项）", n), "", "system", "info", task.AttemptCount)
		}
	}
	// 任务结果进项目知识库
	if summary := strings.TrimSpace(payload.Summary); summary != "" {
		content := fmt.Sprintf("任务：%s\n阶段：%s\n负责人：%s\n结果：%s", task.Name, task.Stage, task.OwnerName, summary)
		if err := a.store.IndexKnowledge(r.Context(), store.KnowledgeInput{
			ProjectID: task.ProjectID, SourceType: "task_result", SourceID: task.ID,
			Title: "任务结果：" + task.Name, Content: content,
			Metadata: map[string]any{"task_id": task.ID, "stage": task.Stage, "task_type": task.TaskType},
		}); err != nil {
			a.log.Warn("索引任务结果失败", "task", task.ID, "error", err)
		}
	}
	a.emitEvent(r, "task.completed", "task", task.ID, task.ProjectID, map[string]any{
		"name": task.Name, "stage": task.Stage, "owner_id": task.OwnerID,
		"task_type": task.TaskType, "task_type_code": task.TaskTypeCode,
		"summary": payload.Summary,
	})
	writeOK(w, map[string]any{"ok": true})
}

// PATCH /api/my/tasks/{id} 编辑任务内容。
func (a *API) updateMyTask(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil || task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return
	}
	if rejectIfVoided(w, task.Status) {
		return
	}
	if !a.canEditTask(r.Context(), user, task) {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有任务下发人或项目经理可以编辑任务内容", nil)
		return
	}

	var payload struct {
		Name          *string            `json:"name"`
		Description   *string            `json:"description"`
		Priority      *string            `json:"priority"`
		Tags          *[]string          `json:"tags"`
		Links         *[]store.TaskLink  `json:"links"`
		Skills        *[]store.TaskSkill `json:"skills"`
		PlanStart     *string            `json:"plan_start"`
		PlanDue       *string            `json:"plan_due"`
		EstimateHours *float64           `json:"estimate_hours"`
		Stage         *string            `json:"stage"`
		OwnerID       *string            `json:"owner_id"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "请求体不合法", nil)
		return
	}
	if payload.Priority != nil && !domain.IsValid([]string{"P0", "P1", "P2"}, *payload.Priority) {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_PRIORITY", "优先级取值不合法", nil)
		return
	}

	in := store.TaskEditInput{
		Name: payload.Name, Description: payload.Description,
		Priority: payload.Priority, Tags: payload.Tags, Links: payload.Links,
		Skills:        normalizeSkills(payload.Skills),
		EstimateHours: payload.EstimateHours, Stage: payload.Stage,
	}
	if payload.PlanStart != nil {
		if in.PlanStart, err = parseDate(*payload.PlanStart); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "INVALID_DATE", "计划开始格式应为 YYYY-MM-DD", nil)
			return
		}
	}
	if payload.PlanDue != nil {
		if in.PlanDue, err = parseDate(*payload.PlanDue); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "INVALID_DATE", "计划完成格式应为 YYYY-MM-DD", nil)
			return
		}
	}

	// 改负责人 = 转派：必须是本项目参与中的成员。
	transferred := false
	newOwnerName := ""
	if payload.OwnerID != nil {
		ownerID := strings.TrimSpace(*payload.OwnerID)
		if ownerID != task.OwnerID {
			if task.Status == "已完成" || task.Status == "已废弃" {
				writeError(w, http.StatusConflict, "TASK_CLOSED", "已完成/已废弃的任务不能转派", nil)
				return
			}
			owner, err := a.store.GetPerson(r.Context(), ownerID)
			if err != nil || owner == nil {
				writeError(w, http.StatusUnprocessableEntity, "INVALID_OWNER", "负责人不存在", nil)
				return
			}
			member, err := a.store.IsProjectMember(r.Context(), task.ProjectID, ownerID)
			if err != nil {
				a.fail(w, "校验项目成员失败", err)
				return
			}
			if !member {
				writeError(w, http.StatusUnprocessableEntity, "NOT_MEMBER", "负责人必须是本项目的参与成员", nil)
				return
			}
			in.OwnerID = &ownerID
			in.OwnerJobType = &owner.JobType
			transferred = true
			newOwnerName = owner.Name
		}
	}

	if err := a.store.UpdateTaskContent(r.Context(), task.ID, in); err != nil {
		a.fail(w, "保存任务失败", err)
		return
	}
	a.store.AddTaskEvent(r.Context(), task.ID, "edit", "任务内容已更新", user.ID, user.Name, "info", task.AttemptCount)
	if transferred {
		a.store.AddTaskEvent(r.Context(), task.ID, "transfer",
			"任务转派："+task.OwnerName+" → "+newOwnerName, user.ID, user.Name, "info", task.AttemptCount)
		a.writeAudit(r, "task.transfer", "task", task.ID,
			map[string]any{"from": task.OwnerID, "to": *in.OwnerID})
		a.notifyTransfer(r.Context(), task, *in.OwnerID, newOwnerName)
	}
	writeOK(w, map[string]any{"ok": true, "transferred": transferred})
}
