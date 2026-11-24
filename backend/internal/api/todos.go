package api

import (
	"net/http"
	"sort"
	"time"

	"nwbd-dev-workstation/internal/store"
)

// GET /api/todos 我的待办：任务 / 困难 / 风险 / 审批中，只读聚合。
func (a *API) listTodos(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	ctx := r.Context()
	items := make([]map[string]any, 0, 32)
	counts := map[string]int{"task": 0, "issue": 0, "risk": 0, "approval": 0, "project_plan": 0, "total": 0}
	now := time.Now()

	// 1) 我的任务：我负责且未完成
	tasks, _, err := a.store.ListBoardTasks(ctx, store.BoardFilter{OwnerID: user.ID})
	if err != nil {
		a.fail(w, "读取待办任务失败", err)
		return
	}
	sort.SliceStable(tasks, func(i, j int) bool {
		di, dj := tasks[i].PlanDue, tasks[j].PlanDue
		if di != nil && di.Before(now) && (dj == nil || !dj.Before(now)) {
			return true
		}
		if dj != nil && dj.Before(now) && (di == nil || !di.Before(now)) {
			return false
		}
		if di != nil && dj != nil && !di.Equal(*dj) {
			return di.Before(*dj)
		}
		return tasks[i].Priority < tasks[j].Priority
	})
	for i := range tasks {
		t := &tasks[i]
		if t.Status != "未开始" && t.Status != "进行中" && t.Status != "已延期" {
			continue
		}
		overdue := t.PlanDue != nil && t.PlanDue.Before(now) && t.Status != "已完成"
		items = append(items, map[string]any{
			"type": "task", "id": t.ID, "title": t.Name,
			"project_id": t.ProjectID, "project_name": t.ProjectName,
			"status": t.Status, "priority": t.Priority, "due": t.PlanDue, "overdue": overdue,
			"subtask_total": t.SubtaskTotal, "subtask_done": t.SubtaskDone,
		})
		counts["task"]++
	}

	// 2) 待我处理的困难（复用「我要帮助」待我处理口径）
	issueFilter := store.IssueFilter{}
	if isBoss(user) {
		issueFilter.All = true
		issueFilter.ReporterJobType = "项目经理"
	} else {
		issueFilter.ManagerID = user.ID
		issueFilter.ExcludeReporterJobTypes = []string{"项目经理", "部门经理"}
	}
	issues, err := a.store.ListIssues(ctx, issueFilter)
	if err != nil {
		a.fail(w, "读取待办困难失败", err)
		return
	}
	for i := range issues {
		it := &issues[i]
		if it.Status != "待处理" {
			continue
		}
		items = append(items, map[string]any{
			"type": "issue", "id": it.ID, "title": it.Title,
			"project_id": it.ProjectID, "project_name": it.ProjectName,
			"status": it.Status, "severity": it.Severity, "reported_on": it.ReportedOn,
		})
		counts["issue"]++
	}

	// 3) 我负责的风险（未解决）
	risks, err := a.store.ListRiskRows(ctx, store.RiskFilter{Status: "未解决", OwnerID: user.ID})
	if err != nil {
		a.fail(w, "读取待办风险失败", err)
		return
	}
	for i := range risks {
		row := &risks[i]
		overdue := row.Status != "已解决" && row.TargetDate != nil && row.TargetDate.Before(now)
		items = append(items, map[string]any{
			"type": "risk", "id": row.ID, "title": row.Title,
			"project_id": row.ProjectID, "project_name": row.ProjectName,
			"status": row.Status, "level": row.Level, "target_date": row.TargetDate, "overdue": overdue,
		})
		counts["risk"]++
	}

	// 4) 我发起、审批中的任务与变更
	approvals, err := a.store.ListTodoApprovals(ctx, user.ID)
	if err != nil {
		a.fail(w, "读取审批中单据失败", err)
		return
	}
	for i := range approvals {
		ap := &approvals[i]
		items = append(items, map[string]any{
			"type": "approval", "id": ap.ID, "kind": ap.Kind, "title": ap.Title,
			"project_id": ap.ProjectID, "project_name": ap.ProjectName,
			"status": ap.Status, "applied_on": ap.AppliedOn,
		})
		counts["approval"]++
	}

	// 5) 系统待办：目前是「为项目创建项目策划任务」
	systemTodos, err := a.store.ListSystemTodos(ctx, user.ID)
	if err != nil {
		a.fail(w, "读取系统待办失败", err)
		return
	}
	for i := range systemTodos {
		todo := &systemTodos[i]
		items = append(items, map[string]any{
			"type": "project_plan", "id": todo.ID, "kind": todo.Kind, "title": todo.Title,
			"project_id": todo.ProjectID, "project_name": todo.ProjectName,
			"status": todo.Status, "created_at": todo.CreatedAt,
		})
		counts["project_plan"]++
	}

	counts["total"] = counts["task"] + counts["issue"] + counts["risk"] + counts["approval"] + counts["project_plan"]
	if r.URL.Query().Get("count") == "1" {
		writeOK(w, map[string]any{"counts": counts})
		return
	}
	writeOK(w, map[string]any{"items": items, "counts": counts})
}

// PATCH /api/todos/{id}/done 手动把系统待办标记为已处理。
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
