package api

import (
	"net/http"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// approvalNodeLocked 04 进入 03 评审及以后时，产出确认和重启都锁定。
func approvalNodeLocked(node string) bool {
	node = strings.TrimSpace(node)
	return strings.HasPrefix(node, "03") || strings.HasPrefix(node, "04") || strings.HasPrefix(node, "05")
}

// POST /api/my/tasks/{id}/artifacts/{artifactId}/confirm
func (a *API) confirmTaskArtifact(w http.ResponseWriter, r *http.Request) {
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
	if task.OwnerID != user.ID {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有任务负责人可以确认产出", nil)
		return
	}
	if task.ReviewStatus != "通过" {
		writeError(w, http.StatusConflict, "REVIEW_NOT_PASSED", "复核通过后才能确认产出", nil)
		return
	}
	if approvalNodeLocked(task.ApprovalNodeName) {
		writeError(w, http.StatusConflict, "APPROVAL_LOCKED", "04 已进入评审，产出暂不能确认", nil)
		return
	}
	art, err := a.store.GetArtifact(r.Context(), r.PathValue("artifactId"))
	if err != nil || art == nil || art.TaskID != task.ID {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "产出不存在", nil)
		return
	}
	if art.Attempt != task.AttemptCount {
		writeError(w, http.StatusConflict, "NOT_CURRENT_ATTEMPT", "只能确认当前执行轮次的产出", nil)
		return
	}
	if art.FilePath != "" {
		writeError(w, http.StatusConflict, "ALREADY_CONFIRMED", "该产出已经归档", nil)
		return
	}
	archiveName := art.Name
	ok, err = a.store.ConfirmArtifact(r.Context(), art.ID, archiveName, user.ID)
	if err != nil {
		a.fail(w, "确认产出失败", err)
		return
	}
	if !ok {
		writeError(w, http.StatusConflict, "NOT_CONFIRMABLE", "该产出当前不能确认", nil)
		return
	}
	_ = a.store.RecordManualLabor(r.Context(), task.ID, store.LaborActionOther, user.ID, user.Name, "确认产出")
	_ = a.store.AddTaskEvent(r.Context(), task.ID, "artifact", "确认产出："+art.Name+"，等待归档", user.ID, user.Name, "info", task.AttemptCount)
	a.emitEvent(r, "task.artifact_confirmed", "task", task.ID, task.ProjectID, map[string]any{
		"artifact_id": art.ID, "name": art.Name,
	})
	fresh, _ := a.store.GetArtifact(r.Context(), art.ID)
	if fresh == nil {
		fresh = art
	}
	writeOK(w, artifactsView([]store.TaskArtifact{*fresh})[0])
}

// POST /api/my/tasks/{id}/artifacts/confirm-all
func (a *API) confirmAllTaskArtifacts(w http.ResponseWriter, r *http.Request) {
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
	if task.OwnerID != user.ID {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有任务负责人可以确认产出", nil)
		return
	}
	if task.ReviewStatus != "通过" {
		writeError(w, http.StatusConflict, "REVIEW_NOT_PASSED", "复核通过后才能确认产出", nil)
		return
	}
	if approvalNodeLocked(task.ApprovalNodeName) {
		writeError(w, http.StatusConflict, "APPROVAL_LOCKED", "04 已进入评审，产出暂不能确认", nil)
		return
	}
	arts, err := a.store.ListArtifacts(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "读取产出失败", err)
		return
	}
	count := 0
	for i := range arts {
		art := arts[i]
		if art.Attempt != task.AttemptCount || art.FilePath != "" {
			continue
		}
		if art.ConfirmStatus != "待确认" && art.ConfirmStatus != "失败" {
			continue
		}
		archiveName := art.Name
		if ok, err := a.store.ConfirmArtifact(r.Context(), art.ID, archiveName, user.ID); err == nil && ok {
			count++
			_ = a.store.AddTaskEvent(r.Context(), task.ID, "artifact", "确认产出："+art.Name+"，等待归档", user.ID, user.Name, "info", task.AttemptCount)
		}
	}
	if count == 0 {
		writeError(w, http.StatusConflict, "NOTHING_TO_CONFIRM", "没有待确认的产出", nil)
		return
	}
	_ = a.store.RecordManualLabor(r.Context(), task.ID, store.LaborActionOther, user.ID, user.Name, "批量确认产出")
	a.emitEvent(r, "task.artifacts_confirmed", "task", task.ID, task.ProjectID, map[string]any{"count": count})
	writeOK(w, map[string]any{"confirmed": count})
}

// POST /api/my/tasks/{id}/restart 通用任务重启。
func (a *API) restartTask(w http.ResponseWriter, r *http.Request) {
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
	if task.OwnerID != user.ID {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有任务负责人可以重启任务", nil)
		return
	}
	if strings.TrimSpace(task.ApprovalInstanceID) != "" && task.ApprovalNodeName != "" &&
		!strings.HasPrefix(task.ApprovalNodeName, "02") {
		writeError(w, http.StatusConflict, "APPROVAL_LOCKED", "04 当前不在项目经理节点，不能重启任务", nil)
		return
	}
	attempt, err := a.store.StartTaskRestart(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "重启任务失败", err)
		return
	}
	_ = a.store.RecordManualLabor(r.Context(), task.ID, store.LaborActionOther, user.ID, user.Name, "手动重启任务")
	_ = a.store.AddTaskEvent(r.Context(), task.ID, "reopen", "任务重启，开始第 "+itoa(attempt)+" 次执行", user.ID, user.Name, "info", attempt)
	a.emitEvent(r, "task.restarted", "task", task.ID, task.ProjectID, map[string]any{
		"attempt": attempt, "by": user.Name,
	})
	writeOK(w, map[string]any{"attempt": attempt})
}

// POST /api/my/tasks/{id}/restart/dismiss 暂不重启。
func (a *API) dismissTaskRestart(w http.ResponseWriter, r *http.Request) {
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
	if task.OwnerID != user.ID {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有任务负责人可以处理", nil)
		return
	}
	if err := a.store.ClearTaskRestart(r.Context(), task.ID); err != nil {
		a.fail(w, "清除重启待办失败", err)
		return
	}
	_ = a.store.AddTaskEvent(r.Context(), task.ID, "reopen", "负责人选择暂不重启", user.ID, user.Name, "info", task.AttemptCount)
	writeOK(w, map[string]any{"ok": true})
}
