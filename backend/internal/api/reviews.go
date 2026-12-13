package api

import (
	"fmt"
	"net/http"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// reviewView 输出最近一次复核结论。
func reviewView(r *store.ReviewRecord) any {
	if r == nil {
		return nil
	}
	return map[string]any{
		"id": r.ID, "verdict": r.Verdict, "comments": r.Comments,
		"evidence": rawJSON(r.Evidence), "reviewer_name": r.ReviewerName,
		"round": r.Round, "created_at": r.CreatedAt,
	}
}

// POST /api/my/tasks/{id}/review 项目经理确认复核结果（通过 / 返工）。
func (a *API) reviewMyTask(w http.ResponseWriter, r *http.Request) {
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
	allowed := isBoss(user) || task.OwnerID == user.ID
	if !allowed {
		if manager, err := a.store.IsProjectManager(r.Context(), task.ProjectID, user.ID); err == nil {
			allowed = manager
		}
	}
	if !allowed {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有项目经理或部门经理可以确认复核", nil)
		return
	}
	if task.ReviewStatus != "待确认" {
		writeError(w, http.StatusConflict, "REVIEW_NOT_PENDING", "当前任务不在待确认状态", nil)
		return
	}

	var payload struct {
		Decision string `json:"decision"`
		Comments string `json:"comments"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "请求体不合法", nil)
		return
	}
	comments := strings.TrimSpace(payload.Comments)

	switch payload.Decision {
	case "通过":
		summary := strings.TrimSpace(task.ExecutorSummary)
		if summary == "" {
			summary = "复核通过，任务完成"
		} else {
			summary += "（复核通过）"
		}
		// 技能任务的产出要先进文件管理，交给 runner 归档后再完成任务。
		if len(task.Skills) > 0 {
			if err := a.store.ApplyReviewPass(r.Context(), task.ID); err != nil {
				a.fail(w, "更新复核状态失败", err)
				return
			}
			if err := a.store.SetTaskArchive(r.Context(), task.ID, "待归档", "人工确认通过，等待归档"); err != nil {
				a.fail(w, "排队归档失败", err)
				return
			}
			_ = a.store.AddTaskEvent(r.Context(), task.ID, "review", "人工确认通过，产出归档后完成任务", user.ID, user.Name, "info", task.AttemptCount)
			_ = a.store.RecordManualLabor(r.Context(), task.ID, store.LaborActionReview, user.ID, user.Name, "人工复核通过")
			a.emitEvent(r, "task.review_confirmed", "task", task.ID, task.ProjectID, map[string]any{
				"decision": "通过", "comments": comments, "archive": true,
			})
			writeOK(w, map[string]any{"ok": true, "archiving": true})
			return
		}
		if err := a.store.CompleteTask(r.Context(), task.ID, "已完成", summary, user.Name); err != nil {
			a.fail(w, "提交结果失败", err)
			return
		}
		if err := a.store.ApplyReviewPass(r.Context(), task.ID); err != nil {
			a.log.Warn("更新复核状态失败", "task", task.ID, "error", err)
		}
		if err := a.store.IndexKnowledge(r.Context(), store.KnowledgeInput{
			ProjectID: task.ProjectID, SourceType: "task_result", SourceID: task.ID,
			Title:    "任务结果：" + task.Name,
			Content:  fmt.Sprintf("任务：%s\n阶段：%s\n结果：%s\n复核意见：%s", task.Name, task.Stage, summary, comments),
			Metadata: map[string]any{"task_id": task.ID, "stage": task.Stage, "review": true},
		}); err != nil {
			a.log.Warn("索引复核结果失败", "task", task.ID, "error", err)
		}
		_ = a.store.AddTaskEvent(r.Context(), task.ID, "review", "复核通过，任务完成", user.ID, user.Name, "success", task.AttemptCount)
		_ = a.store.RecordManualLabor(r.Context(), task.ID, store.LaborActionReview, user.ID, user.Name, "人工复核通过")
		a.emitEvent(r, "task.review_confirmed", "task", task.ID, task.ProjectID, map[string]any{
			"decision": "通过", "comments": comments,
		})
		a.emitEvent(r, "task.completed", "task", task.ID, task.ProjectID, map[string]any{
			"name": task.Name, "stage": task.Stage, "owner_id": task.OwnerID,
			"task_type_code": task.TaskTypeCode, "summary": summary, "review": true,
		})
	case "返工":
		// 留空时沿用复核者已给出的意见；只有项目经理主动填写时才覆盖。
		if comments == "" {
			comments = strings.TrimSpace(task.ExecutorFeedback)
		}
		if comments == "" {
			comments = "按上一轮复核意见返工"
		}
		round := task.ReviewRounds + 1
		if err := a.store.ApplyReviewRework(r.Context(), task.ID, comments, round); err != nil {
			a.fail(w, "退回返工失败", err)
			return
		}
		_ = a.store.AddTaskEvent(r.Context(), task.ID, "review",
			fmt.Sprintf("项目经理要求返工（第 %d 轮）", round), user.ID, user.Name, "warn", task.AttemptCount)
		_ = a.store.RecordManualLabor(r.Context(), task.ID, store.LaborActionReview, user.ID, user.Name, "人工复核退回返工")
		a.emitEvent(r, "task.rework_requested", "task", task.ID, task.ProjectID, map[string]any{
			"name": task.Name, "round": round, "comments": comments, "by": "project_manager",
		})
	default:
		writeError(w, http.StatusUnprocessableEntity, "INVALID_DECISION", "只能通过或返工", nil)
		return
	}
	writeOK(w, map[string]any{"ok": true})
}
