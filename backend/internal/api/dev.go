package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"nwbd-dev-workstation/internal/store"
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
	var in struct {
		InstanceID string `json:"instance_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	instanceID := strings.TrimSpace(in.InstanceID)
	if instanceID == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "缺少 instance_id", nil)
		return
	}
	row, err := a.store.GetApprovalCache(r.Context(), instanceID)
	if err != nil {
		a.fail(w, "读取合同审批缓存失败", err)
		return
	}
	if row == nil {
		writeError(w, http.StatusConflict, "APPROVAL_CACHE_MISSING", "审批缓存中暂无该合同审批快照，请等待补账", nil)
		return
	}
	if strings.EqualFold(row.Status, store.ApprovalStatusTerminated) ||
		(strings.EqualFold(row.Status, store.ApprovalStatusCompleted) && strings.EqualFold(row.Result, "refuse")) {
		writeError(w, http.StatusConflict, "APPROVAL_REJECTED", "审批已撤销或被拒绝，不能建目录", nil)
		return
	}
	if err := a.approvalCache.Apply(r.Context(), row, false); err != nil {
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
	contractFile, contractErr := a.uploadMockContractDocx(r.Context(), project.ID)
	if contractErr != nil {
		a.log.Warn("上传 mock 合同文件失败", "project", project.ID, "file", a.cfg.MockContractDocx, "error", contractErr)
	}
	out := map[string]any{
		"project_id": project.ID,
		"file_dir":   a.fileDirView(fd),
	}
	if contractFile != "" {
		out["contract_file"] = contractFile
	}
	if contractErr != nil {
		out["contract_file_error"] = contractErr.Error()
	}
	writeOK(w, out)
}

// uploadMockContractDocx 把本地配置的 mock 合同文件放进项目的「售前与合同签订」目录。
// 仅本地测试用；NWBD_WS_MOCK_CONTRACT_DOCX 留空时直接跳过。
func (a *API) uploadMockContractDocx(ctx context.Context, projectID string) (string, error) {
	source := strings.TrimSpace(a.cfg.MockContractDocx)
	if source == "" || a.dav == nil || !a.dav.Enabled() {
		return "", nil
	}
	file, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("mock 合同路径是目录：%s", source)
	}
	fd, err := a.store.FileDir(ctx, projectID)
	if err != nil {
		return "", err
	}
	if fd == nil || strings.TrimSpace(fd.DirName) == "" {
		return "", fmt.Errorf("项目目录还没有创建")
	}
	name := strings.TrimSpace(a.cfg.MockContractName)
	if name == "" {
		name = filepath.Base(source)
	}
	if err := a.dav.Put(ctx, file, info.Size(), fd.DirName, "售前与合同签订", name); err != nil {
		return "", err
	}
	return name, nil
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

// POST /internal/dev/clear-project 清空单个项目（硬删数据 + Nextcloud 目录）。
// 与 clear-projects（全清）对应；供 mock-approval 的「清空此项目」按项目编号调用。
func (a *API) devClearProject(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		ProjectCode string `json:"project_code"`
		InstanceID  string `json:"instance_id"`
	}
	if err := decodeJSON(r, &payload); err != nil ||
		(strings.TrimSpace(payload.ProjectCode) == "" && strings.TrimSpace(payload.InstanceID) == "") {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "project_code 或 instance_id 至少一个", nil)
		return
	}
	code := strings.TrimSpace(payload.ProjectCode)
	instanceID := strings.TrimSpace(payload.InstanceID)
	project, err := a.store.ProjectByCode(r.Context(), code)
	if err != nil {
		a.fail(w, "查询项目失败", err)
		return
	}
	if project == nil && instanceID != "" {
		// 实例表单没有项目编号时按审批实例号回查（种子/审批流创建的项目都登记了合同实例号）。
		project, err = a.store.ProjectByContractInstance(r.Context(), instanceID)
		if err != nil {
			a.fail(w, "查询项目失败", err)
			return
		}
	}
	if project == nil {
		writeError(w, http.StatusNotFound, "PROJECT_NOT_FOUND", "项目不存在或已删除："+code, nil)
		return
	}
	// 先取目录名：级联删除会清掉 project_file_dir 行。
	dir := ""
	if fd, err := a.store.FileDir(r.Context(), project.ID); err == nil && fd != nil {
		dir = fd.DirName
	}
	if err := a.store.DeleteProjectHard(r.Context(), project.ID); err != nil {
		a.fail(w, "删除项目失败", err)
		return
	}
	dirDeleted := false
	if dir != "" && a.dav != nil && a.dav.Enabled() {
		if err := a.dav.Delete(r.Context(), dir); err == nil {
			dirDeleted = true
		} else {
			a.log.Warn("删除项目 Nextcloud 目录失败", "dir", dir, "error", err)
		}
	}
	a.log.Info("已清空单个项目", "project", project.Code, "dir", dir, "dir_deleted", dirDeleted)
	writeOK(w, map[string]any{
		"project_id":   project.ID,
		"project_code": project.Code,
		"dir":          dir,
		"dir_deleted":  dirDeleted,
	})
}
