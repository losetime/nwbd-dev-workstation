package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"nwbd-dev-workstation/internal/assistprep"
)

// GET /api/projects/{id}/contract/file 下载项目配置依据的合同初稿。
func (a *API) downloadProjectContract(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "myproj")
	if !ok {
		return
	}
	project, err := a.store.GetProject(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, "读取项目失败", err)
		return
	}
	if project == nil {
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
	preparer := assistprep.New(a.store, a.dav, a.log)
	file, err := preparer.LoadContract(r.Context(), project)
	if err != nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "未找到可下载的合同文件："+err.Error(), nil)
		return
	}
	contentType := strings.TrimSpace(file.ContentType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	name := strings.TrimSpace(file.Name)
	if name == "" {
		name = "合同初稿"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(name)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(file.Content)
}
