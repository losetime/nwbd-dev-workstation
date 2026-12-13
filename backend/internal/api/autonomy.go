package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"nwbd-dev-workstation/internal/store"
)

var autonomyActions = map[string]string{
	"task.mark_delayed":           "逾期任务标记为已延期",
	"task.auto_assign":            "按能力与负载自动派单",
	"task.auto_split":             "按模板自动拆子任务",
	"template.calibrate_estimate": "按历史工时校准估算",
	"stage.skip":                  "跳过不适用阶段",
}

// GET /api/admin/autonomy 自治开关、项目开关与最近自动动作。
func (a *API) getAutonomy(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	global, err := a.store.GetGlobalAutonomy(r.Context())
	if err != nil {
		a.fail(w, "读取自治设置失败", err)
		return
	}
	projects, err := a.store.ListAutonomyProjects(r.Context())
	if err != nil {
		a.fail(w, "读取项目开关失败", err)
		return
	}
	actions, err := a.store.ListAutonomyActions(r.Context(), 50)
	if err != nil {
		a.fail(w, "读取自动动作失败", err)
		return
	}

	projectItems := make([]map[string]any, 0, len(projects))
	for _, p := range projects {
		projectItems = append(projectItems, map[string]any{
			"id": p.ID, "name": p.Name, "code": p.Code, "status": p.Status,
			"enabled": p.Enabled, "updated_at": p.UpdatedAt,
		})
	}
	actionItems := make([]map[string]any, 0, len(actions))
	for _, act := range actions {
		actionItems = append(actionItems, autonomyActionView(act))
	}
	labels := make([]map[string]any, 0, len(autonomyActions))
	for key, label := range autonomyActions {
		labels = append(labels, map[string]any{"key": key, "label": label, "enabled": global.Actions[key]})
	}
	writeOK(w, map[string]any{
		"global": map[string]any{
			"enabled": global.Enabled, "actions": global.Actions,
			"note": global.Note, "updated_at": global.UpdatedAt,
		},
		"action_labels": labels,
		"projects":      projectItems,
		"actions":       actionItems,
	})
}

// PUT /api/admin/autonomy/global 保存全局开关与动作开关。
func (a *API) saveAutonomyGlobal(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "sysadmin")
	if !ok {
		return
	}
	var body struct {
		Enabled bool            `json:"enabled"`
		Actions map[string]bool `json:"actions"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BODY", "请求格式错误", nil)
		return
	}
	actions := map[string]bool{}
	for key := range autonomyActions {
		actions[key] = body.Actions[key]
	}
	if err := a.store.SaveGlobalAutonomy(r.Context(), body.Enabled, actions, user.ID); err != nil {
		a.fail(w, "保存自治设置失败", err)
		return
	}
	a.emitEvent(r, "autonomy.setting_changed", "autonomy", "global", "", map[string]any{
		"enabled": body.Enabled, "actions": actions,
	})
	writeOK(w, map[string]any{"ok": true})
}

// PATCH /api/admin/autonomy/projects/{id} 开关单个项目的自治。
func (a *API) setProjectAutonomy(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "sysadmin")
	if !ok {
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil || body.Enabled == nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BODY", "需要 enabled 字段", nil)
		return
	}
	projectID := r.PathValue("id")
	if err := a.store.SetProjectAutonomy(r.Context(), projectID, *body.Enabled, user.ID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
			return
		}
		a.fail(w, "更新项目自治失败", err)
		return
	}
	a.emitEvent(r, "autonomy.project_changed", "project", projectID, projectID, map[string]any{
		"enabled": *body.Enabled,
	})
	writeOK(w, map[string]any{"ok": true})
}

// POST /api/admin/autonomy/actions/{id}/rollback 回滚一次自动动作。
func (a *API) rollbackAutonomyAction(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "sysadmin")
	if !ok {
		return
	}
	act, err := a.store.GetAutonomyAction(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, "读取自动动作失败", err)
		return
	}
	if act == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "自动动作不存在", nil)
		return
	}
	if act.Status != "已执行" {
		writeError(w, http.StatusConflict, "ALREADY_ROLLED_BACK", "该动作已经回滚", nil)
		return
	}
	if !act.Reversible {
		writeError(w, http.StatusConflict, "NOT_REVERSIBLE", "该动作不可回滚", nil)
		return
	}

	note := ""
	switch act.Action {
	case "task.mark_delayed":
		var before struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal(act.Before, &before)
		changed, err := a.store.RestoreTaskStatusFromDelay(r.Context(), act.TargetID, before.Status)
		if err != nil {
			writeError(w, http.StatusConflict, "ROLLBACK_FAILED", "恢复任务状态失败："+err.Error(), nil)
			return
		}
		if !changed {
			writeError(w, http.StatusConflict, "ROLLBACK_FAILED", "任务已不是「已延期」或被删除，无法回滚", nil)
			return
		}
		_ = a.store.AddTaskEvent(r.Context(), act.TargetID, "autonomy",
			"已回滚逾期标记，恢复为「"+before.Status+"」", user.ID, user.Name, "info", 0)
		note = "恢复任务状态为「" + before.Status + "」"
	case "weekly_report.create":
		changed, status, err := a.store.CancelAutoTask(r.Context(), act.TargetID)
		if err != nil {
			writeError(w, http.StatusConflict, "ROLLBACK_FAILED", "取消任务失败："+err.Error(), nil)
			return
		}
		if !changed {
			if status == "" {
				status = "已删除"
			}
			writeError(w, http.StatusConflict, "ROLLBACK_FAILED",
				"任务已开始执行或已结束（当前 "+status+"），不能自动取消", nil)
			return
		}
		_ = a.store.AddTaskEvent(r.Context(), act.TargetID, "autonomy",
			"已回滚自动创建的周报任务，任务已废弃", user.ID, user.Name, "info", 0)
		note = "取消自动创建的周报任务"
	case "task.auto_assign":
		var before struct {
			OwnerID   string `json:"owner_id"`
			OwnerName string `json:"owner_name"`
			JobType   string `json:"job_type"`
		}
		_ = json.Unmarshal(act.Before, &before)
		changed, err := a.store.ReassignTaskOwner(r.Context(), act.TargetID, before.OwnerID, before.JobType)
		if err != nil {
			writeError(w, http.StatusConflict, "ROLLBACK_FAILED", "恢复负责人失败："+err.Error(), nil)
			return
		}
		if !changed {
			writeError(w, http.StatusConflict, "ROLLBACK_FAILED", "任务不存在，无法恢复负责人", nil)
			return
		}
		_ = a.store.AddTaskEvent(r.Context(), act.TargetID, "autonomy",
			"已回滚自动派单，负责人恢复为 "+before.OwnerName, user.ID, user.Name, "info", 0)
		note = "负责人恢复为「" + before.OwnerName + "」"
	case "task.auto_split":
		var after struct {
			SubtaskIDs []string `json:"subtask_ids"`
		}
		_ = json.Unmarshal(act.After, &after)
		deleted, kept, err := a.store.DeleteOpenSubtasks(r.Context(), act.TargetID, after.SubtaskIDs)
		if err != nil {
			writeError(w, http.StatusConflict, "ROLLBACK_FAILED", "删除子任务失败："+err.Error(), nil)
			return
		}
		if deleted == 0 && kept == 0 {
			writeError(w, http.StatusConflict, "ROLLBACK_FAILED", "子任务已被删除或不存在", nil)
			return
		}
		note = "删除 " + itoa(deleted) + " 个未完成子任务"
		if kept > 0 {
			note += "，保留 " + itoa(kept) + " 个已完成子任务"
		}
		_ = a.store.AddTaskEvent(r.Context(), act.TargetID, "autonomy",
			"已回滚自动拆任务："+note, user.ID, user.Name, "info", 0)
	case "template.calibrate_estimate":
		var before struct {
			EstimateHours float64 `json:"estimate_hours"`
		}
		_ = json.Unmarshal(act.Before, &before)
		if err := a.store.UpdateTemplateEstimate(r.Context(), act.TargetID, before.EstimateHours); err != nil {
			writeError(w, http.StatusConflict, "ROLLBACK_FAILED", "恢复模板估算失败："+err.Error(), nil)
			return
		}
		note = "模板估算恢复为 " + strconv.FormatFloat(before.EstimateHours, 'f', 1, 64) + "h"
	default:
		writeError(w, http.StatusConflict, "NOT_REVERSIBLE", "该动作暂不支持回滚", nil)
		return
	}

	if err := a.store.MarkAutonomyRolledBack(r.Context(), act.ID, "已回滚", user.ID, note); err != nil {
		a.fail(w, "标记回滚失败", err)
		return
	}
	a.emitEvent(r, "autonomy.rolled_back", "autonomy_action", act.ID, act.ProjectID, map[string]any{
		"action": act.Action, "target_id": act.TargetID, "note": note,
	})
	writeOK(w, map[string]any{"ok": true, "note": note})
}

// POST /api/admin/exceptions/tasks/{id}/retry-archive 重新尝试归档。
func (a *API) retryTaskArchive(w http.ResponseWriter, r *http.Request) {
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
	if !isBoss(user) && task.OwnerID != user.ID {
		if pm, _ := a.store.IsProjectManager(r.Context(), task.ProjectID, user.ID); !pm {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "只有任务负责人或项目经理可以重新归档", nil)
			return
		}
	}
	if task.ReviewStatus != "通过" || (task.ArchiveStatus != "待归档" && task.ArchiveStatus != "待审批") {
		writeError(w, http.StatusConflict, "NOT_RETRYABLE", "任务不在待归档状态", nil)
		return
	}
	if task.ApprovalInstanceID != "" && task.ApprovalStatus != "已通过" {
		writeError(w, http.StatusConflict, "APPROVAL_PENDING", "04 项目策划审批尚未通过，不能归档", nil)
		return
	}
	if err := a.store.SetTaskArchive(r.Context(), task.ID, "待归档", ""); err != nil {
		a.fail(w, "重新排队归档失败", err)
		return
	}
	_ = a.store.AddTaskEvent(r.Context(), task.ID, "plan", "手动重试归档，已重新排队", user.ID, user.Name, "info", task.AttemptCount)
	a.emitEvent(r, "task.archive_retry_requested", "task", task.ID, task.ProjectID, map[string]any{
		"name": task.Name, "by": user.Name,
	})
	writeOK(w, map[string]any{"ok": true})
}

// GET /api/admin/exceptions 例外看板：逾期、门禁驳回、复核升级、执行失败、待确认提议。
func (a *API) listExceptions(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	ctx := r.Context()
	overdue, err := a.store.ListOverdueTasks(ctx, "", 50)
	if err != nil {
		a.fail(w, "读取逾期任务失败", err)
		return
	}
	gates, err := a.store.ListGateRejections(ctx, 20)
	if err != nil {
		a.fail(w, "读取门禁驳回失败", err)
		return
	}
	reviews, err := a.store.ListReviewEscalations(ctx, 20)
	if err != nil {
		a.fail(w, "读取复核升级失败", err)
		return
	}
	failures, err := a.store.ListExecutionFailures(ctx, 20)
	if err != nil {
		a.fail(w, "读取执行失败失败", err)
		return
	}
	decisions, err := a.store.ListPendingDecisions(ctx, 20)
	if err != nil {
		a.fail(w, "读取待确认提议失败", err)
		return
	}
	archives, err := a.store.ListArchivePending(ctx, 20)
	if err != nil {
		a.fail(w, "读取待归档任务失败", err)
		return
	}
	needsInput, err := a.store.ListNeedsInputTasks(ctx, 20)
	if err != nil {
		a.fail(w, "读取待补充任务失败", err)
		return
	}

	overdueItems := make([]map[string]any, 0, len(overdue))
	for _, t := range overdue {
		detail := t.Stage + " · 负责人 " + t.OwnerName + " · 计划完成 " + t.PlanDue.Format("2006-01-02")
		if t.Status == "已延期" {
			detail += " · 已标记延期"
		}
		overdueItems = append(overdueItems, map[string]any{
			"id": t.ID, "project_id": t.ProjectID, "project_name": t.ProjectName,
			"kind": "overdue", "title": t.Name, "detail": detail,
			"occurred_at": t.PlanDue, "target_type": "task", "target_id": t.ID,
		})
	}
	writeOK(w, map[string]any{
		"summary": map[string]any{
			"overdue": len(overdue), "gates": len(gates), "reviews": len(reviews),
			"executions": len(failures), "decisions": len(decisions), "archives": len(archives),
			"needs_input": len(needsInput),
		},
		"overdue":     overdueItems,
		"gates":       exceptionViews(gates),
		"reviews":     exceptionViews(reviews),
		"executions":  exceptionViews(failures),
		"decisions":   exceptionViews(decisions),
		"archives":    exceptionViews(archives),
		"needs_input": exceptionViews(needsInput),
	})
}

func autonomyActionView(act store.AutonomyAction) map[string]any {
	return map[string]any{
		"id": act.ID, "project_id": act.ProjectID, "project_name": act.ProjectName,
		"action": act.Action, "target_type": act.TargetType, "target_id": act.TargetID,
		"level": act.Level, "status": act.Status, "summary": act.Summary,
		"before": rawJSON(act.Before), "after": rawJSON(act.After),
		"reversible": act.Reversible, "created_at": act.CreatedAt,
		"rolled_back_at": act.RolledBackAt, "rolled_back_by": act.RolledBackBy,
		"rollback_note": act.RollbackNote,
	}
}

func exceptionViews(items []store.ExceptionRow) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, map[string]any{
			"id": item.ID, "project_id": item.ProjectID, "project_name": item.ProjectName,
			"kind": item.Kind, "title": item.Title, "detail": item.Detail,
			"level": item.Level, "occurred_at": item.OccurredAt,
			"target_type": item.TargetType, "target_id": item.TargetID,
		})
	}
	return out
}

// POST /api/admin/exceptions/tasks/{id}/retry 让平台执行失败的任务重新排队。
func (a *API) retryAgentTask(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "sysadmin")
	if !ok {
		return
	}
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil || task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return
	}
	changed, err := a.store.ResetAgentTaskForRetry(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "重试任务失败", err)
		return
	}
	if !changed {
		writeError(w, http.StatusConflict, "NOT_RETRYABLE",
			"任务不是平台执行任务，或已完成 / 已废弃 / 正在复核", nil)
		return
	}
	_ = a.store.AddTaskEvent(r.Context(), task.ID, "autonomy",
		"已清除执行错误，重新排队等待平台执行", user.ID, user.Name, "info", task.AttemptCount)
	a.emitEvent(r, "task.execution_retry_requested", "task", task.ID, task.ProjectID, map[string]any{
		"name": task.Name, "by": user.Name,
	})
	writeOK(w, map[string]any{"ok": true})
}

// GET /api/admin/insights 效能洞察：任务类型估算偏差与成员负载。
func (a *API) getInsights(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	stats, err := a.store.ListTaskTypeStats(r.Context(), 90)
	if err != nil {
		a.fail(w, "读取任务类型统计失败", err)
		return
	}
	loads, err := a.store.ListMemberLoads(r.Context(), 10)
	if err != nil {
		a.fail(w, "读取成员负载失败", err)
		return
	}
	typeItems := make([]map[string]any, 0, len(stats))
	for _, s := range stats {
		typeItems = append(typeItems, map[string]any{
			"code": s.Code, "name": s.Name, "done": s.Done, "samples": s.Samples,
			"rework": s.Rework, "on_time": s.OnTime,
			"avg_estimate": round1(s.AvgEstimate), "avg_actual": round1(s.AvgActual),
			"ratio": round1(s.Ratio),
		})
	}
	loadItems := make([]map[string]any, 0, len(loads))
	for _, m := range loads {
		loadItems = append(loadItems, map[string]any{
			"user_id": m.UserID, "name": m.Name, "job_type": m.JobType,
			"open_tasks": m.OpenTasks, "overdue": m.Overdue, "projects": m.Projects,
		})
	}
	writeOK(w, map[string]any{
		"window_days": 90, "task_types": typeItems, "member_loads": loadItems,
	})
}

func round1(value float64) float64 {
	return float64(int(value*10+0.5)) / 10
}
