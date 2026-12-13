package api

import (
	"fmt"
	"net/http"
	"nwbd-dev-workstation/internal/store"
	"strings"
)

// POST /api/my/tasks/{id}/rework 退回返工。
//
// 适用场景：智能体已产出、复核通过但负责人/项目经理认为内容不对。
// 提交返工意见（可附参考文件）后：当前待确认产出作废，任务 attempt+1 并重新执行，
// 下一轮 runner 会把本轮意见和文件作为技能输入交给智能体。
func (a *API) reworkTask(w http.ResponseWriter, r *http.Request) {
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
	if task.Status == "已完成" || task.ArchiveStatus == "已归档" {
		writeError(w, http.StatusConflict, "TASK_FINISHED", "任务已完成，不能再退回返工", nil)
		return
	}
	if task.ReviewStatus != "通过" {
		writeError(w, http.StatusConflict, "REWORK_NOT_ALLOWED", "复核通过后才能退回返工", nil)
		return
	}
	if task.OwnerID != user.ID {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有任务负责人可以退回返工", nil)
		return
	}
	if uploading, err := a.store.TaskArtifactsUploading(r.Context(), task.ID, task.AttemptCount); err == nil && uploading {
		writeError(w, http.StatusConflict, "ARTIFACT_UPLOADING", "产出正在上传，上传完成后再退回返工", nil)
		return
	}

	note, files, ok := a.readSkillInputForm(w, r)
	if !ok {
		return
	}
	// 留空时沿用上一轮复核者意见；项目经理/负责人主动填写则覆盖。
	if strings.TrimSpace(note) == "" {
		note = strings.TrimSpace(task.ExecutorFeedback)
	}
	if strings.TrimSpace(note) == "" {
		note = "按上一轮复核意见返工"
	}

	if err := a.store.RejectPendingArtifacts(r.Context(), task.ID, task.AttemptCount); err != nil {
		a.fail(w, "作废待确认产出失败", err)
		return
	}
	if err := a.store.CreateReworkInput(r.Context(), task.ID, note, files, user.ID); err != nil {
		a.fail(w, "保存返工意见失败", err)
		return
	}
	attempt, err := a.store.StartTaskRestart(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "重启任务失败", err)
		return
	}
	_ = a.store.AddTaskEvent(r.Context(), task.ID, "rework",
		fmt.Sprintf("退回返工：%s（附 %d 个参考文件）", note, len(files)),
		user.ID, user.Name, "warn", attempt)
	_ = a.store.RecordManualLabor(r.Context(), task.ID, store.LaborActionOther, user.ID, user.Name, "退回返工")
	a.emitEvent(r, "task.rework_requested", "task", task.ID, task.ProjectID, map[string]any{
		"comment": note, "files": len(files), "attempt": attempt, "by": user.Name,
	})
	writeOK(w, map[string]any{"ok": true, "attempt": attempt})
}
