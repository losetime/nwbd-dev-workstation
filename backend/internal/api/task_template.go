package api

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// GET /api/my/tasks/{id}/template 下载任务类型配置的模板文件。
//
// 文件在 Nextcloud 组文件夹下，用服务账号代理下载，不要求用户有 Nextcloud 权限。
func (a *API) downloadTaskTemplate(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, "读取任务失败", err)
		return
	}
	if task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return
	}
	canView, err := a.canViewTask(r, user, task)
	if err != nil {
		a.fail(w, "校验任务权限失败", err)
		return
	}
	if !canView {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "没有该任务的访问权限", nil)
		return
	}

	tt, err := a.store.GetTaskType(r.Context(), task.TaskTypeCode)
	if err != nil {
		a.fail(w, "读取任务类型失败", err)
		return
	}
	if tt == nil || strings.TrimSpace(tt.TemplatePath) == "" {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "该任务没有配置模板", nil)
		return
	}
	if a.dav == nil || !a.dav.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "NEXTCLOUD_DISABLED",
			"未配置 Nextcloud 服务账号，无法下载模板", nil)
		return
	}

	name := path.Base(tt.TemplatePath)
	segs := strings.Split(strings.Trim(tt.TemplatePath, "/"), "/")
	body, contentType, size, err := a.dav.Get(r.Context(), segs...)
	if err != nil {
		a.failArchive(w, "下载任务模板失败", err)
		return
	}
	defer body.Close()

	if strings.TrimSpace(contentType) == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(name)))
	if size > 0 {
		w.Header().Set("Content-Length", fmt.Sprint(size))
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := io.Copy(w, body); err != nil {
		a.log.Warn("模板下载输出中断", "task", task.ID, "error", err)
	}
}
