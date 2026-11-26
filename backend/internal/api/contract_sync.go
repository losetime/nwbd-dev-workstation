package api

import (
	"net/http"

	"nwbd-dev-workstation/internal/contractsync"
)

// POST /api/admin/contracts/{instanceID}/sync 按合同审批实例补建/关联项目。
// 用于合同事件漏消费或本地补单；重复调用幂等。
func (a *API) syncContractProject(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	if a.approval == nil || !a.approval.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "APPROVAL_DISABLED", "未配置审批应用凭据", nil)
		return
	}
	instanceID := r.PathValue("instanceID")
	if instanceID == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "缺少合同实例号", nil)
		return
	}
	if err := contractsync.Apply(r.Context(), a.store, a.approval, a.log, instanceID); err != nil {
		a.fail(w, "同步合同项目失败", err)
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
	a.emitEvent(r, "project.contract_synced", "project", project.ID, project.ID, map[string]any{
		"instance_id": instanceID, "code": project.Code,
	})
	writeOK(w, projectView(project))
}
