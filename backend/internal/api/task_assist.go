package api

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
)

// getTaskAssist 返回任务下最新一条辅助任务；不返回输入/结果二进制。
func (a *API) getTaskAssist(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil || task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return
	}
	canView, err := a.canViewTask(r, user, task)
	if err != nil {
		a.fail(w, "校验任务权限失败", err)
		return
	}
	if !canView {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "没有查看该任务的权限", nil)
		return
	}
	kind := strings.TrimSpace(r.PathValue("kind"))
	assist, err := a.store.GetTaskAssist(r.Context(), task.ID, kind)
	if err != nil {
		a.fail(w, "读取智能核对结果失败", err)
		return
	}
	if assist == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "暂无智能核对结果", nil)
		return
	}

	summary := json.RawMessage(assist.Summary)
	if len(summary) == 0 || !json.Valid(summary) {
		summary = json.RawMessage(`{}`)
	}
	writeOK(w, map[string]any{
		"id":               assist.ID,
		"kind":             assist.Kind,
		"status":           assist.Status,
		"result_file_name": assist.ResultFileName,
		"error":            assist.Error,
		"summary":          summary,
		"updated_at":       assist.UpdatedAt,
		"finished_at":      assist.FinishedAt,
	})
}

// downloadTaskAssistFile 下载辅助任务结果文件；没有结果返回 404。
func (a *API) downloadTaskAssistFile(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil || task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return
	}
	canView, err := a.canViewTask(r, user, task)
	if err != nil || !canView {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "没有查看该任务的权限", nil)
		return
	}
	kind := strings.TrimSpace(r.PathValue("kind"))
	assist, err := a.store.GetTaskAssist(r.Context(), task.ID, kind)
	if err != nil {
		a.fail(w, "读取智能核对结果失败", err)
		return
	}
	if assist == nil || len(assist.ResultContent) == 0 || strings.TrimSpace(assist.ResultFileName) == "" {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "暂无核对结果文件", nil)
		return
	}
	name := filepath.Base(assist.ResultFileName)
	contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(name)))
	w.Header().Set("Content-Length", fmt.Sprint(len(assist.ResultContent)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := w.Write(assist.ResultContent); err != nil {
		a.log.Warn("智能核对结果下载中断", "assist", assist.ID, "error", err)
	}
}
