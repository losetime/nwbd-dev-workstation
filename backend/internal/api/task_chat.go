package api

import (
	"net/http"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// GET /api/my/tasks/{id}/conversation 任务对话：消息、是否可对话、是否在执行。
func (a *API) getTaskConversation(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, ok := a.skillInputTask(w, r, user)
	if !ok {
		return
	}
	if task.ExecutionMode != "human" {
		writeError(w, http.StatusConflict, "NOT_HUMAN_MODE", "只有人机协同的任务可以对话", nil)
		return
	}
	messages, err := a.store.ListChatMessages(r.Context(), task.ID, 100)
	if err != nil {
		a.fail(w, "读取对话失败", err)
		return
	}
	busy, _ := a.store.ChatBusy(r.Context(), task.ID)
	items := make([]map[string]any, 0, len(messages))
	for _, m := range messages {
		items = append(items, map[string]any{
			"id": m.ID, "role": m.Role, "source": m.Source, "content": m.Content,
			"job_status": m.JobStatus, "job_error": m.JobError, "route": m.Route,
			"created_by": m.CreatedByName, "created_at": m.CreatedAt,
		})
	}
	writeOK(w, map[string]any{
		"can_chat": true, "busy": busy, "messages": items,
	})
}

// POST /api/my/tasks/{id}/conversation/messages 发送一条对话消息。
func (a *API) sendTaskMessage(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, ok := a.skillInputTask(w, r, user)
	if !ok {
		return
	}
	if rejectIfVoided(w, task.Status) {
		return
	}
	if task.ExecutionMode != "human" {
		writeError(w, http.StatusConflict, "NOT_HUMAN_MODE", "只有人机协同的任务可以对话", nil)
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BODY", "请求格式错误", nil)
		return
	}
	content := strings.TrimSpace(body.Content)
	if content == "" {
		writeError(w, http.StatusUnprocessableEntity, "EMPTY_MESSAGE", "请输入内容", nil)
		return
	}
	if len([]rune(content)) > 4000 {
		writeError(w, http.StatusUnprocessableEntity, "MESSAGE_TOO_LONG", "单条消息不要超过 4000 字", nil)
		return
	}
	messageID, jobID, err := a.store.CreateChatMessage(r.Context(), task.ID, content, user.ID)
	if err != nil {
		if err == store.ErrChatBusy {
			writeError(w, http.StatusConflict, "CHAT_BUSY", "该任务正在对话中，请稍后再发", nil)
			return
		}
		a.fail(w, "发送消息失败", err)
		return
	}
	_ = a.store.AddTaskEvent(r.Context(), task.ID, "chat", "人工发起对话", user.ID, user.Name, "info", task.AttemptCount)
	a.emitEvent(r, "task.chat_message", "task", task.ID, task.ProjectID, map[string]any{
		"message_id": messageID, "job_id": jobID, "by": user.Name,
	})
	writeOK(w, map[string]any{"message_id": messageID, "job_id": jobID})
}

// POST /api/my/tasks/{id}/conversation/save 把对话工作区的产出保存为任务产出。
func (a *API) saveTaskConversationArtifact(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, ok := a.skillInputTask(w, r, user)
	if !ok {
		return
	}
	if rejectIfVoided(w, task.Status) {
		return
	}
	if task.ExecutionMode != "human" {
		writeError(w, http.StatusConflict, "NOT_HUMAN_MODE", "只有人机协同的任务可以对话", nil)
		return
	}
	jobID, err := a.store.CreateSaveChatJob(r.Context(), task.ID)
	if err != nil {
		if err == store.ErrChatBusy {
			writeError(w, http.StatusConflict, "CHAT_BUSY", "该任务正在对话中，请稍后再试", nil)
			return
		}
		a.fail(w, "保存产出失败", err)
		return
	}
	writeOK(w, map[string]any{"job_id": jobID})
}
