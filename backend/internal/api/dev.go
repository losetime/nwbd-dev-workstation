package api

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"

	"nwbd-dev-workstation/internal/contractsync"
)

// devGuard 只放行本地环境 + 正确令牌；其它情况一律 404，避免暴露。
func (a *API) devGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// local/test 是允许使用开发工具的测试环境；production 一律关闭。
		if (a.cfg.Environment != "local" && a.cfg.Environment != "test") || strings.TrimSpace(a.cfg.DevToken) == "" {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
			return
		}
		provided := strings.TrimSpace(r.Header.Get("X-Dev-Token"))
		if subtle.ConstantTimeCompare([]byte(provided), []byte(a.cfg.DevToken)) != 1 {
			writeError(w, http.StatusUnauthorized, "FORBIDDEN", "开发令牌无效", nil)
			return
		}
		next(w, r)
	}
}

// POST /internal/dev/rebuild 按审批实例补建项目目录（本地 mock 用）。
func (a *API) devRebuild(w http.ResponseWriter, r *http.Request) {
	if a.approval == nil || !a.approval.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "APPROVAL_DISABLED", "未配置审批应用凭据", nil)
		return
	}
	var in struct {
		InstanceID string `json:"instance_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	instanceID := strings.TrimSpace(in.InstanceID)
	if instanceID == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "缺少 instance_id", nil)
		return
	}

	if err := contractsync.Rebuild(r.Context(), a.store, a.approval, a.log, instanceID); err != nil {
		a.fail(w, "补建项目目录失败", err)
		return
	}
	project, err := a.store.ProjectByContractInstance(r.Context(), instanceID)
	if err != nil {
		a.fail(w, "读取项目失败", err)
		return
	}
	if project == nil {
		writeError(w, http.StatusConflict, "PROJECT_NOT_CREATED", "审批未生成项目", nil)
		return
	}
	fd, err := a.store.FileDir(r.Context(), project.ID)
	if err != nil {
		a.fail(w, "读取文件目录失败", err)
		return
	}
	writeOK(w, map[string]any{
		"project_id": project.ID,
		"file_dir":   a.fileDirView(fd),
	})
}

// POST /internal/dev/clear-projects 清空项目数据，并删除对应 Nextcloud 目录。
func (a *API) devClearProjects(w http.ResponseWriter, r *http.Request) {
	dirs, count, err := a.store.ClearProjects(r.Context())
	if err != nil {
		a.fail(w, "清空项目失败", err)
		return
	}

	deleted := 0
	if a.dav != nil && a.dav.Enabled() {
		for _, name := range dirs {
			if err := a.dav.Delete(r.Context(), name); err == nil {
				deleted++
			} else {
				a.log.Warn("删除 Nextcloud 项目目录失败", "dir", name, "error", err)
			}
		}
	}
	writeOK(w, map[string]any{
		"projects":     count,
		"dirs":         len(dirs),
		"dirs_deleted": deleted,
	})
}
