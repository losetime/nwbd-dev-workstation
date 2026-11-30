package api

import (
	"net/http"
	"sort"
	"time"

	"nwbd-dev-workstation/internal/store"
)

// GET /api/todos 我的待办：待处理（例外）+ 执行监控。
// 普通用户只看自己参与的项目，管理员看全部。
func (a *API) listTodos(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	ctx := r.Context()
	projectIDs, err := a.scopeProjectIDs(r, user)
	if err != nil {
		a.fail(w, "读取我的项目失败", err)
		return
	}
	allowed := map[string]bool{}
	for _, id := range projectIDs {
		allowed[id] = true
	}
	boss := isBoss(user)

	keep := func(projectID string) bool {
		if boss {
			return true
		}
		return allowed[projectID]
	}

	pending := make([]map[string]any, 0, 32)

	overdue, err := a.store.ListOverdueTasks(ctx, "", 100)
	if err != nil {
		a.fail(w, "读取逾期任务失败", err)
		return
	}
	for _, t := range overdue {
		if !keep(t.ProjectID) {
			continue
		}
		detail := t.Stage + " · 负责人 " + t.OwnerName + " · 计划完成 " + t.PlanDue.Format("2006-01-02")
		if t.Status == "已延期" {
			detail += " · 已标记延期"
		}
		pending = append(pending, pendingView("overdue", "任务逾期", t.Name, detail,
			t.ProjectID, t.ProjectName, "task", t.ID, t.PlanDue, ""))
	}

	gates, err := a.store.ListGateRejections(ctx, 100)
	if err != nil {
		a.fail(w, "读取门禁驳回失败", err)
		return
	}
	reviews, err := a.store.ListReviewEscalations(ctx, 100)
	if err != nil {
		a.fail(w, "读取复核升级失败", err)
		return
	}
	failures, err := a.store.ListExecutionFailures(ctx, 100)
	if err != nil {
		a.fail(w, "读取执行失败失败", err)
		return
	}
	decisions, err := a.store.ListPendingDecisions(ctx, 100)
	if err != nil {
		a.fail(w, "读取待确认提议失败", err)
		return
	}
	archives, err := a.store.ListArchivePending(ctx, 100)
	if err != nil {
		a.fail(w, "读取待归档任务失败", err)
		return
	}
	needsInput, err := a.store.ListNeedsInputTasks(ctx, 100)
	if err != nil {
		a.fail(w, "读取待补充任务失败", err)
		return
	}

	appendRows := func(kind, label string, rows []store.ExceptionRow) {
		for _, row := range rows {
			if !keep(row.ProjectID) {
				continue
			}
			pending = append(pending, pendingView(kind, label, row.Title, row.Detail,
				row.ProjectID, row.ProjectName, row.TargetType, row.TargetID, row.OccurredAt, row.Level))
		}
	}
	appendRows("gate", "门禁驳回", gates)
	appendRows("review", "复核升级", reviews)
	appendRows("execution", "执行失败", failures)
	appendRows("decision", "待确认提议", decisions)
	appendRows("archive", "待归档", archives)
	appendRows("needs_input", "待补充输入", needsInput)

	sort.SliceStable(pending, func(i, j int) bool {
		ti, _ := pending[i]["occurred_at"].(time.Time)
		tj, _ := pending[j]["occurred_at"].(time.Time)
		return ti.After(tj)
	})
	if len(pending) > 60 {
		pending = pending[:60]
	}

	runs, err := a.store.ListRecentExecutions(ctx, projectIDs, 20)
	if err != nil {
		a.fail(w, "读取执行记录失败", err)
		return
	}
	executions := make([]map[string]any, 0, len(runs))
	running := 0
	for _, run := range runs {
		elapsed := int(time.Since(run.StartedAt).Seconds())
		if run.FinishedAt != nil {
			elapsed = int(run.FinishedAt.Sub(run.StartedAt).Seconds())
		}
		if run.Status == "运行中" {
			running++
		}
		executions = append(executions, map[string]any{
			"run_id": run.RunID, "task_id": run.TaskID, "task_name": run.TaskName,
			"project_id": run.ProjectID, "project_name": run.ProjectName,
			"status": run.Status, "model": run.ModelName, "skill": run.SkillName,
			"actor":    run.Actor,
			"progress": run.Progress, "log_tail": run.LogTail, "error": run.Error,
			"started_at": run.StartedAt, "finished_at": run.FinishedAt, "elapsed": elapsed,
			"attempt": run.Attempt,
		})
	}

	counts := map[string]int{"pending": len(pending), "running": running, "total": len(pending)}
	if r.URL.Query().Get("count") == "1" {
		writeOK(w, map[string]any{"counts": counts})
		return
	}
	writeOK(w, map[string]any{"pending": pending, "executions": executions, "counts": counts})
}

// PATCH /api/todos/{id}/done 保留旧的系统待办标记接口，避免旧客户端报错。
func (a *API) markTodoDone(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	done, err := a.store.MarkTodoDone(r.Context(), r.PathValue("id"), user.ID)
	if err != nil {
		a.fail(w, "标记待办失败", err)
		return
	}
	if !done {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "待办不存在或已处理", nil)
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

// scopeProjectIDs 返回当前用户可见的项目；管理员返回 nil 表示不过滤。
func (a *API) scopeProjectIDs(r *http.Request, user *store.Person) ([]string, error) {
	if isBoss(user) {
		return nil, nil
	}
	projects, err := a.store.ListProjects(r.Context(), store.ProjectFilter{ViewerID: user.ID})
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(projects))
	for i := range projects {
		ids = append(ids, projects[i].ID)
	}
	return ids, nil
}

func pendingView(kind, label, title, detail, projectID, projectName, targetType, targetID string, at time.Time, level string) map[string]any {
	return map[string]any{
		"kind": kind, "label": label, "title": title, "detail": detail,
		"project_id": projectID, "project_name": projectName,
		"target_type": targetType, "target_id": targetID,
		"occurred_at": at, "level": level,
	}
}
