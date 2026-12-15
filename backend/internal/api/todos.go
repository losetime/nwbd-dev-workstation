package api

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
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
	boss := isBoss(user)
	managerProjects := map[string]bool{}
	if !boss {
		pms, err := a.store.ListProjects(ctx, store.ProjectFilter{ManagerID: user.ID})
		if err != nil {
			a.fail(w, "读取我负责的项目失败", err)
			return
		}
		for i := range pms {
			managerProjects[pms[i].ID] = true
		}
	}

	// 任务级事项归任务负责人；门禁归项目经理；L3 提议归部门经理。
	canHandle := func(kind, projectID, ownerID, level string) bool {
		if boss {
			return true
		}
		switch kind {
		case "decision":
			if level == "L3" {
				return false
			}
			return managerProjects[projectID]
		case "gate":
			return managerProjects[projectID]
		default:
			return ownerID != "" && ownerID == user.ID
		}
	}

	pending := make([]map[string]any, 0, 32)

	overdue, err := a.store.ListOverdueTasks(ctx, "", 100)
	if err != nil {
		a.fail(w, "读取逾期任务失败", err)
		return
	}
	for _, t := range overdue {
		if !canHandle("overdue", t.ProjectID, t.OwnerID, "") {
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
	needsInput, err := a.store.ListNeedsInputTasks(ctx, 100)
	if err != nil {
		a.fail(w, "读取待补充任务失败", err)
		return
	}

	appendRows := func(kind, label string, rows []store.ExceptionRow) {
		for _, row := range rows {
			if !canHandle(kind, row.ProjectID, row.OwnerID, row.Level) {
				continue
			}
			view := pendingView(kind, label, row.Title, row.Detail,
				row.ProjectID, row.ProjectName, row.TargetType, row.TargetID, row.OccurredAt, row.Level)
			if row.Action != "" {
				view["action"] = row.Action
			}
			pending = append(pending, view)
		}
	}
	appendRows("gate", "门禁驳回", gates)
	appendRows("review", "复核升级", reviews)
	appendRows("execution", "执行失败", failures)
	appendRows("decision", "待确认提议", decisions)
	appendRows("needs_input", "待补充输入", needsInput)

	restartOwner := user.ID
	if boss {
		restartOwner = ""
	}
	restarts, err := a.store.ListRestartRequests(ctx, restartOwner, 100)
	if err != nil {
		a.fail(w, "读取任务重启待办失败", err)
		return
	}
	for _, row := range restarts {
		pending = append(pending, pendingView("restart", "任务重启", row.TaskName,
			"04 评审退回，是否重启任务？", row.ProjectID, row.ProjectName,
			"task", row.TaskID, row.RequestedAt, ""))
	}

	artifactOwner := user.ID
	if boss {
		artifactOwner = ""
	}
	artifactRows, err := a.store.ListArtifactConfirmTasks(ctx, artifactOwner, 100)
	if err != nil {
		a.fail(w, "读取产出待确认失败", err)
		return
	}
	for _, row := range artifactRows {
		pending = append(pending, pendingView("artifact_confirm", "产出待确认", row.TaskName,
			fmt.Sprintf("%d 个产出等待确认", row.Count), row.ProjectID, row.ProjectName,
			"task", row.TaskID, row.OccurredAt, ""))
	}

	uploadedTodos, err := a.store.ListSystemTodosByKind(ctx, user.ID, "artifact_uploaded")
	if err != nil {
		a.fail(w, "读取产出已上传待办失败", err)
		return
	}
	for _, row := range uploadedTodos {
		targetType, targetID := "project", row.ProjectID
		if row.TaskID != "" {
			targetType, targetID = "task", row.TaskID
		}
		view := pendingView("artifact_uploaded", "产出已上传", row.Title, "",
			row.ProjectID, row.ProjectName, targetType, targetID, row.CreatedAt, "")
		view["todo_id"] = row.ID
		view["updated_at"] = row.UpdatedAt
		pending = append(pending, view)
	}

	missingOwnerTodos, err := a.store.ListSystemTodosByKind(ctx, user.ID, "task_missing_owner")
	if err != nil {
		a.fail(w, "读取任务缺少负责人失败", err)
		return
	}
	for _, row := range missingOwnerTodos {
		view := pendingView("task_missing_owner", "任务缺少负责人", row.Title,
			"任务已具备下发条件，但岗位还没有人，请到项目人员里补充", row.ProjectID, row.ProjectName,
			"project", row.ProjectID, row.CreatedAt, "")
		view["todo_id"] = row.ID
		view["updated_at"] = row.UpdatedAt
		pending = append(pending, view)
	}

	inboundNotices, err := a.store.ListPendingInboundNotices(ctx, user.ID)
	if err != nil {
		a.fail(w, "读取外部入站事项失败", err)
		return
	}
	for _, n := range inboundNotices {
		kind := n.Kind
		label := "入站通知"
		targetType, targetID, detail := "project", n.ProjectID, n.Content
		switch n.Kind {
		case "price_compare":
			label = "采购比价"
			targetType, targetID = "task", n.TaskID
			if detail == "" {
				detail = "询价单比价结果已出，请查看比价文件"
			}
		case "quality_review_reject":
			label = "审查不通过"
			targetType, targetID = "project", n.ProjectID
			if detail == "" {
				detail = "质量审查未通过，请查看通知详情"
			}
		}
		view := pendingView(kind, label, n.Title, detail,
			n.ProjectID, n.ProjectName, targetType, targetID, n.CreatedAt, "")
		view["notice_id"] = n.ID
		view["file_url"] = n.FileURL
		view["preview_url"] = a.externalPreviewURL(n.FileURL)
		pending = append(pending, view)
	}

	sort.SliceStable(pending, func(i, j int) bool {
		ti, _ := pending[i]["occurred_at"].(time.Time)
		tj, _ := pending[j]["occurred_at"].(time.Time)
		return ti.After(tj)
	})
	if len(pending) > 60 {
		pending = pending[:60]
	}

	runningRows, err := a.store.ListRunningExecutions(ctx, projectIDs, 100)
	if err != nil {
		a.fail(w, "读取运行中任务失败", err)
		return
	}
	running := make([]map[string]any, 0, len(runningRows))
	for _, row := range runningRows {
		running = append(running, map[string]any{
			"run_id": row.RunID, "task_id": row.TaskID, "task_name": row.TaskName,
			"project_id": row.ProjectID, "project_name": row.ProjectName,
			"status": row.Status, "actor": row.Actor, "model": row.ModelName,
			"skill": row.SkillName, "progress": row.Progress, "log_tail": row.LogTail,
			"error": row.Error, "attempt": row.Attempt,
			"started_at": row.StartedAt, "heartbeat_at": row.HeartbeatAt,
		})
	}

	// 最近结束的执行：执行监控里补上日志尾部，方便事后排查。
	recentRows, err := a.store.ListRecentExecutions(ctx, projectIDs, 40)
	if err != nil {
		a.fail(w, "读取最近执行失败", err)
		return
	}
	recent := make([]map[string]any, 0, 20)
	for _, row := range recentRows {
		if row.Status == "运行中" {
			continue
		}
		if len(recent) >= 20 {
			break
		}
		recent = append(recent, map[string]any{
			"run_id": row.RunID, "task_id": row.TaskID, "task_name": row.TaskName,
			"project_id": row.ProjectID, "project_name": row.ProjectName,
			"status": row.Status, "actor": row.Actor, "model": row.ModelName,
			"skill": row.SkillName, "progress": row.Progress, "log_tail": row.LogTail,
			"error": row.Error, "attempt": row.Attempt,
			"started_at": row.StartedAt, "finished_at": row.FinishedAt,
		})
	}
	ledger, err := a.store.ListLedgerForProjects(ctx, projectIDs, []string{"run", "review", "task"}, 10)
	if err != nil {
		a.fail(w, "读取执行记录失败", err)
		return
	}
	executions := make([]map[string]any, 0, len(ledger))
	for _, row := range ledger {
		badge := "执行"
		if row.Kind == "review" {
			badge = "复核"
		} else if row.Kind == "task" {
			badge = "任务动作"
		}
		executions = append(executions, map[string]any{
			"key": row.Kind + "-" + row.ID, "badge": badge, "title": row.Title,
			"project": row.ProjectName, "detail": row.Detail, "actor": row.Actor, "at": row.At,
		})
	}
	counts := map[string]int{"pending": len(pending), "running": len(runningRows), "total": len(pending)}
	if r.URL.Query().Get("count") == "1" {
		writeOK(w, map[string]any{"counts": counts})
		return
	}
	writeOK(w, map[string]any{"pending": pending, "executions": executions, "running": running,
		"recent": recent, "counts": counts})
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

// externalPreviewURL 把外部文件直链转成 kkFileView 在线预览地址。
// 浏览器原生不渲染 xlsx 等文件，直链点开只会下载；由 kkFileView 拉取远端文件并转换预览。
// 未配置预览服务、或不是 http/https 链接时返回空，前端回退为直链（保持原下载行为）。
func (a *API) externalPreviewURL(raw string) string {
	base := strings.TrimSpace(a.cfg.PreviewBase)
	raw = strings.TrimSpace(raw)
	if base == "" || raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	// 与 buildPreviewURL 一致：kkFileView 要求 url 参数先 Base64、再做一次 URL 编码。
	return strings.TrimRight(base, "/") + "/onlinePreview?url=" +
		url.QueryEscape(base64.StdEncoding.EncodeToString([]byte(raw)))
}

func pendingView(kind, label, title, detail, projectID, projectName, targetType, targetID string, at time.Time, level string) map[string]any {
	return map[string]any{
		"kind": kind, "label": label, "title": title, "detail": detail,
		"project_id": projectID, "project_name": projectName,
		"target_type": targetType, "target_id": targetID,
		"occurred_at": at, "level": level,
	}
}
