package api

import (
	"net/http"
	"net/url"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// GET /api/projects/{id}/file-dir 读取项目在 Nextcloud 上的目录状态。
func (a *API) getProjectFileDir(w http.ResponseWriter, r *http.Request) {
	project, err := a.store.GetProject(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, "读取项目失败", err)
		return
	}
	if project == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
		return
	}
	fd, err := a.store.FileDir(r.Context(), project.ID)
	if err != nil {
		a.fail(w, "读取文件目录失败", err)
		return
	}
	writeOK(w, a.fileDirView(fd))
}

// POST /api/admin/contracts/{instanceID}/rebuild-dir 补建/修复项目目录。
//
// 审批进行中按「发起」处理，已完成按「通过」处理；重复调用幂等。
func (a *API) rebuildContractDir(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	if !a.cfg.HasNextcloudCredentials() {
		writeError(w, http.StatusServiceUnavailable, "NEXTCLOUD_DISABLED", "未配置 Nextcloud 服务账号", nil)
		return
	}

	instanceID := strings.TrimSpace(r.PathValue("instanceID"))
	if instanceID == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "缺少合同实例号", nil)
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
		a.fail(w, "读取合同项目失败", err)
		return
	}
	if project == nil {
		writeError(w, http.StatusConflict, "PROJECT_NOT_CREATED",
			"合同实例未生成项目：审批未完成、未指派项目经理或已被撤销", nil)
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

// fileDirView 把目录状态转成前端字段；没有记录时 status=none。
func (a *API) fileDirView(fd *store.FileDir) map[string]any {
	if fd == nil {
		return map[string]any{"dir_name": "", "status": "none", "last_error": "", "link": ""}
	}
	link := ""
	if a.cfg.NextcloudBase != "" && fd.DirName != "" {
		dir := "/" + strings.Trim(a.cfg.NextcloudRoot, "/") + "/" + fd.DirName
		link = strings.TrimRight(a.cfg.NextcloudBase, "/") +
			"/index.php/apps/files/?dir=" + url.QueryEscape(dir)
	}
	return map[string]any{
		"dir_name":   fd.DirName,
		"status":     fd.Status,
		"last_error": fd.LastError,
		"link":       link,
		"updated_at": fd.UpdatedAt,
	}
}
