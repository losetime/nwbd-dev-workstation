package api

import (
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"nwbd-dev-workstation/internal/preview"
)

// 预览走 kkFileView：服务端会主动拉取文件，因此文件地址必须是免登录的短期直链。
// 这里生成「签名直链 + kkFileView 预览页」两个地址；未配置 NWBD_WS_PREVIEW_BASE 时不可用。

func (a *API) previewEnabled() bool {
	return strings.TrimSpace(a.cfg.PreviewBase) != ""
}

// buildPreviewURL 返回 kkFileView 预览地址和它要拉取的签名直链。
func (a *API) buildPreviewURL(kind, id, name string) (string, string, error) {
	name = strings.TrimSpace(name)
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if ext == "" {
		return "", "", fmt.Errorf("文件没有扩展名，无法在线预览")
	}
	ticket := a.preview.Sign(kind, id, name)
	fileBase := a.cfg.PreviewFileBase
	if fileBase == "" {
		fileBase = a.cfg.PublicBaseURL
	}
	raw := strings.TrimRight(fileBase, "/") + "/api/public/files/" + ticket + "." + ext
	// kkFileView 要求 url 参数是 Base64，并再做一次 URL 编码。
	q := url.QueryEscape(base64.StdEncoding.EncodeToString([]byte(raw)))
	previewURL := strings.TrimRight(a.cfg.PreviewBase, "/") + "/onlinePreview?url=" + q
	return previewURL, raw, nil
}

func (a *API) writePreviewURL(w http.ResponseWriter, kind, id, name string) {
	if !a.previewEnabled() {
		writeError(w, http.StatusServiceUnavailable, "PREVIEW_DISABLED", "未配置在线预览服务", nil)
		return
	}
	previewURL, fileURL, err := a.buildPreviewURL(kind, id, name)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "PREVIEW_UNSUPPORTED", err.Error(), nil)
		return
	}
	writeOK(w, map[string]any{
		"preview_url": previewURL,
		"file_url":    fileURL,
		"expires_in":  int(a.preview.TTL().Seconds()),
	})
}

// projectionPreviewURL GET /api/my/tasks/{id}/artifacts/{artifactId}/preview-url
func (a *API) taskArtifactPreviewURL(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil || task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return
	}
	allowed, err := a.taskAccess(r, user, task)
	if err != nil {
		a.fail(w, "校验任务权限失败", err)
		return
	}
	if !allowed {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "没有该任务的访问权限", nil)
		return
	}
	art, err := a.store.GetArtifact(r.Context(), r.PathValue("artifactId"))
	if err != nil || art == nil || art.TaskID != task.ID {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "产出不存在", nil)
		return
	}
	a.writePreviewURL(w, preview.KindArtifact, art.ID, art.Name)
}

// taskTemplatePreviewURL GET /api/my/tasks/{id}/template/preview-url
func (a *API) taskTemplatePreviewURL(w http.ResponseWriter, r *http.Request) {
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
		writeError(w, http.StatusForbidden, "FORBIDDEN", "没有该任务的访问权限", nil)
		return
	}
	tt, err := a.store.GetTaskType(r.Context(), task.TaskTypeCode)
	if err != nil || tt == nil || strings.TrimSpace(tt.TemplatePath) == "" {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "该任务没有配置模板", nil)
		return
	}
	a.writePreviewURL(w, preview.KindTemplate, task.ID, path.Base(tt.TemplatePath))
}

// projectPlanPreviewURL GET /api/projects/{id}/plan/preview-url
func (a *API) projectPlanPreviewURL(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "myproj")
	if !ok {
		return
	}
	project, err := a.store.GetProject(r.Context(), r.PathValue("id"))
	if err != nil || project == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
		return
	}
	if !isBoss(user) {
		member, err := a.store.IsProjectMember(r.Context(), project.ID, user.ID)
		if err != nil {
			a.fail(w, "校验项目成员失败", err)
			return
		}
		if !member {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "只能查看自己参与的项目", nil)
			return
		}
	}
	file, err := a.store.GetProjectPlanFile(r.Context(), project.ID)
	if err != nil || file == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "策划书还没上传", nil)
		return
	}
	a.writePreviewURL(w, preview.KindPlan, project.ID, file.FileName)
}

// servePreviewFile GET /api/public/files/{ticket}.{ext}
//
// 免登录，仅凭 HMAC 票据访问；kkFileView 服务端拉取文件时使用。
func (a *API) servePreviewFile(w http.ResponseWriter, r *http.Request) {
	segment := r.PathValue("ticket")
	i := strings.LastIndex(segment, ".")
	if i <= 0 || i == len(segment)-1 {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "预览地址不完整", nil)
		return
	}
	ticket, ext := segment[:i], strings.ToLower(segment[i+1:])
	claims, err := a.preview.Verify(ticket)
	if err != nil {
		writeError(w, http.StatusForbidden, "PREVIEW_TICKET_INVALID", err.Error(), nil)
		return
	}
	if nameExt := strings.ToLower(strings.TrimPrefix(path.Ext(claims.Name), ".")); nameExt != "" && nameExt != ext {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "文件类型不匹配", nil)
		return
	}

	switch claims.Kind {
	case preview.KindArtifact:
		art, err := a.store.GetArtifact(r.Context(), claims.ID)
		if err != nil || art == nil {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "产出不存在", nil)
			return
		}
		if art.FilePath == "" {
			content, err := a.store.GetArtifactContent(r.Context(), art.ID)
			if err != nil || content == nil {
				writeError(w, http.StatusNotFound, "NOT_FOUND", "该产出没有文件", nil)
				return
			}
			writeInline(w, art.Name, art.ContentType, content)
			return
		}
		a.streamDAV(w, r, art.FilePath, art.Name, art.ContentType)

	case preview.KindPlan:
		file, err := a.store.GetProjectPlanFile(r.Context(), claims.ID)
		if err != nil || file == nil {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "策划书还没上传", nil)
			return
		}
		if len(file.Content) > 0 {
			writeInline(w, file.FileName, file.ContentType, file.Content)
			return
		}
		a.streamDAV(w, r, file.FilePath, file.FileName, file.ContentType)

	case preview.KindTemplate:
		task, err := a.store.GetBoardTask(r.Context(), claims.ID)
		if err != nil || task == nil {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
			return
		}
		tt, err := a.store.GetTaskType(r.Context(), task.TaskTypeCode)
		if err != nil || tt == nil || strings.TrimSpace(tt.TemplatePath) == "" {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "该任务没有配置模板", nil)
			return
		}
		a.streamDAV(w, r, tt.TemplatePath, path.Base(tt.TemplatePath), "")

	default:
		writeError(w, http.StatusNotFound, "NOT_FOUND", "未知的文件来源", nil)
	}
}

func (a *API) streamDAV(w http.ResponseWriter, r *http.Request, filePath, name, contentType string) {
	if a.dav == nil || !a.dav.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "NEXTCLOUD_DISABLED", "未配置 Nextcloud 服务账号", nil)
		return
	}
	segs := strings.Split(strings.Trim(filePath, "/"), "/")
	body, ct, size, err := a.dav.Get(r.Context(), segs...)
	if err != nil {
		http.Error(w, "读取文件失败", http.StatusBadGateway)
		a.log.Warn("预览读取文件失败", "path", filePath, "error", err)
		return
	}
	defer body.Close()
	if strings.TrimSpace(ct) != "" {
		contentType = ct
	}
	writeInlineHeader(w, name, contentType, size)
	if _, err := io.Copy(w, body); err != nil {
		a.log.Warn("预览输出中断", "path", filePath, "error", err)
	}
}

func writeInline(w http.ResponseWriter, name, contentType string, content []byte) {
	writeInlineHeader(w, name, contentType, int64(len(content)))
	if _, err := w.Write(content); err != nil {
		return
	}
}

func writeInlineHeader(w http.ResponseWriter, name, contentType string, size int64) {
	if strings.TrimSpace(contentType) == "" {
		contentType = mime.TypeByExtension(strings.ToLower(path.Ext(name)))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("inline; filename*=UTF-8''%s", url.PathEscape(name)))
	if size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.Header().Set("Cache-Control", "private, max-age=0, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}
