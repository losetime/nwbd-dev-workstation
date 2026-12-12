package api

import (
	"net/http"
	"sort"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// POST /api/task-types/{code}/dependency-preview
// 干跑：校验新的前置依赖并计算影响清单（哪些任务将被停止并废弃、哪些直接废弃、哪些不受影响）。
// 不落任何变更，只返回清单和指纹，供前端做第二次确认。
func (a *API) previewTaskTypeDependency(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	code := r.PathValue("code")
	existing, err := a.store.GetTaskType(r.Context(), code)
	if err != nil || existing == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务类型不存在", nil)
		return
	}
	var payload struct {
		DependsOn []string `json:"depends_on"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "请求体不合法", nil)
		return
	}
	if msg := a.validateTaskDependencies(r.Context(), code, payload.DependsOn); msg != "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_DEPENDENCY", msg, nil)
		return
	}
	impact, err := a.store.PreviewDependencyChange(r.Context(), code, payload.DependsOn)
	if err != nil {
		a.fail(w, "计算依赖变更影响失败", err)
		return
	}
	writeOK(w, impact)
}

// sameStringSet 忽略顺序与空白地比较两个字符串集合。
func sameStringSet(a, b []string) bool {
	norm := func(in []string) []string {
		out := make([]string, 0, len(in))
		for _, v := range in {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, v)
			}
		}
		sort.Strings(out)
		return out
	}
	x, y := norm(a), norm(b)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// applyDependencyChange 前置依赖确实变化时的处理。
// 返回 stop=true 表示响应已写出（冲突或失败），调用方应直接返回；
// 返回 stop=false 且 err=nil 表示没有依赖变化，可继续保存。
func (a *API) applyDependencyChange(
	w http.ResponseWriter, r *http.Request, code string,
	existing *store.TaskType, in store.TaskTypeInput, payload taskTypePayload,
) (stop bool, err error) {
	if sameStringSet(existing.DependsOn, in.DependsOn) {
		return false, nil
	}
	if !payload.Confirm {
		writeError(w, http.StatusConflict, "DEPENDENCY_CHANGE_CONFIRM_REQUIRED",
			"前置依赖修改会影响项目中已经下发的任务，确认修改吗？", nil)
		return true, nil
	}
	impact, err := a.store.PreviewDependencyChange(r.Context(), code, in.DependsOn)
	if err != nil {
		a.fail(w, "计算依赖变更影响失败", err)
		return true, nil
	}
	if payload.PreviewFingerprint == "" || payload.PreviewFingerprint != impact.Fingerprint {
		writeError(w, http.StatusConflict, "DEPENDENCY_IMPACT_CHANGED",
			"任务状态已变化，请刷新影响清单后重新确认", nil)
		return true, nil
	}

	ids := make([]string, 0, len(impact.StopAndVoid)+len(impact.Void))
	for _, t := range impact.StopAndVoid {
		ids = append(ids, t.TaskID)
	}
	for _, t := range impact.Void {
		ids = append(ids, t.TaskID)
	}
	if len(ids) == 0 {
		return false, nil
	}

	// 依赖名称用于废弃原因文案
	typeNames := map[string]string{}
	if types, listErr := a.store.ListTaskTypes(r.Context(), true); listErr == nil {
		for _, t := range types {
			typeNames[t.Code] = t.Name
		}
	}
	reason := store.VoidTasksReason(typeNames, in.DependsOn)

	// 先中止并废弃、再保存依赖：若保存依赖这一步失败，重试时空清单也能把依赖存上，可自愈
	rows, err := a.store.VoidTasks(r.Context(), ids, reason)
	if err != nil {
		a.fail(w, "中止并废弃受影响任务失败", err)
		return true, nil
	}
	for _, row := range rows {
		if row.Stopped {
			_ = a.store.AddTaskEvent(r.Context(), row.ID, "run",
				"执行已中止："+reason, "", "系统", "warn", row.Attempt)
		}
		_ = a.store.AddTaskEvent(r.Context(), row.ID, "status",
			"任务已废弃："+reason, "", "系统", "warn", row.Attempt)
		if row.OwnerID != "" {
			_, _ = a.store.CreateNotification(r.Context(), row.OwnerID, "task_assigned",
				"任务已废弃："+row.Name, reason, "/tasks/"+row.ID, "task_voided:"+row.ID)
		}
	}
	a.log.Info("前置依赖变更已废弃受影响任务",
		"type", code, "stopped_and_voided", len(impact.StopAndVoid),
		"voided", len(impact.Void), "untouched", len(impact.Untouched))
	return false, nil
}
