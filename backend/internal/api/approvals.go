package api

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"nwbd-dev-workstation/internal/approvalsync"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/planapproval"
	"nwbd-dev-workstation/internal/store"
)

// GET /api/approvals/contracts 03 销售合同签订单列表（项目代号下拉）。
func (a *API) listContractApprovals(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "myproj"); !ok {
		return
	}
	if a.approval == nil || !a.approval.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "APPROVAL_DISABLED", "未配置审批应用凭据", nil)
		return
	}
	items, err := a.approval.ListContractApprovals(r.Context())
	if err != nil {
		a.fail(w, "读取合同签订单失败", err)
		return
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].ProjectCode < items[j].ProjectCode })
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, map[string]any{
			"instance_id":   it.InstanceID,
			"title":         it.Title,
			"project_code":  it.ProjectCode,
			"contract_name": it.ContractName,
			"customer":      it.Customer,
			"status":        it.Status,
			"business_id":   it.BusinessID,
		})
	}
	writeOK(w, map[string]any{"items": out})
}

// planApprovalInput 是前端提交的发起参数。
type planApprovalInput struct {
	ContractInstanceID string `json:"contract_instance_id"`
	Source             string `json:"source"`
}

// startProjectPlanApproval 发起 04 项目策划审批，返回实例 ID。
//
// 发起人 = 当前下发任务的人；项目经理 = 任务的负责人。
func (a *API) startProjectPlanApproval(
	ctx context.Context, user *store.Person, project *store.Project, owner *store.Person, in planApprovalInput,
) (string, error) {
	deptID := int64(0)
	if a.ding != nil && strings.TrimSpace(user.DingTalkUserID) != "" {
		if id, err := a.ding.UserDeptID(ctx, user.DingTalkUserID); err == nil {
			deptID = id
		}
	}
	if deptID == 0 {
		if raw := strings.TrimSpace(user.DeptID); raw != "" {
			if parsed, convErr := strconv.ParseInt(raw, 10, 64); convErr == nil {
				deptID = parsed
			}
		}
	}
	return planapproval.Start(ctx, a.approval, planapproval.StartInput{
		ProcessCode: a.cfg.ApprovalProcessCode, AgentID: a.cfg.ApprovalAgentID,
		User: user, Project: project, Owner: owner,
		Source: in.Source, ContractInstanceID: in.ContractInstanceID, DeptID: deptID,
	})
}

// approvalStatus 把钉钉实例状态映射成本地展示状态。
func approvalStatus(inst *dingtalk.ProcessInstance) string {
	switch strings.ToUpper(inst.Status) {
	case "RUNNING":
		return "审批中"
	case "COMPLETED":
		if strings.EqualFold(inst.Result, "refuse") {
			return "已拒绝"
		}
		return "已通过"
	case "TERMINATED":
		return "已撤销"
	default:
		return inst.Status
	}
}

// syncTaskApproval 拉一次实例详情并回写任务状态。
func (a *API) syncTaskApproval(ctx context.Context, task *store.BoardTask) (map[string]any, error) {
	if task.ApprovalInstanceID == "" {
		return nil, nil
	}
	inst, err := a.approval.GetInstance(ctx, task.ApprovalInstanceID)
	if err != nil {
		return nil, err
	}
	status := approvalStatus(inst)
	wasCompleted := task.Status == "已完成"
	finalizeError := ""
	if _, applyErr := approvalsync.ApplyTask(ctx, a.store, a.log, task, inst, true); applyErr != nil {
		finalizeError = applyErr.Error()
	}
	if fresh, freshErr := a.store.GetBoardTask(ctx, task.ID); freshErr == nil && fresh != nil {
		task = fresh
	}
	tasks := make([]map[string]any, 0, len(inst.Tasks))
	for _, t := range inst.Tasks {
		tasks = append(tasks, map[string]any{
			"task_id": t.TaskID, "user_id": t.UserID, "status": t.Status,
			"result": t.Result, "activity_id": t.Activity,
		})
	}
	ops := make([]map[string]any, 0, len(inst.Operations))
	for _, op := range inst.Operations {
		ops = append(ops, map[string]any{
			"user_id": op.UserID, "date": op.Date, "type": op.Type,
			"result": op.Result, "remark": op.Remark, "show_name": op.ShowName,
		})
	}
	return map[string]any{
		"instance_id":    inst.ID,
		"title":          inst.Title,
		"status":         status,
		"finalized":      !wasCompleted && task.Status == "已完成",
		"finalize_error": finalizeError,
		"task_status":    task.Status,
		"archive_status": task.ArchiveStatus,
		"raw_status":     inst.Status,
		"result":         inst.Result,
		"business_id":    inst.BusinessID,
		"create_time":    inst.CreateTime,
		"tasks":          tasks,
		"operations":     ops,
	}, nil
}

// GET /api/tasks/{id}/approval 查询任务关联审批的实时状态。
func (a *API) getTaskApproval(w http.ResponseWriter, r *http.Request) {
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
		writeError(w, http.StatusForbidden, "FORBIDDEN", "无权查看该任务", nil)
		return
	}
	if a.approval == nil || task.ApprovalInstanceID == "" {
		writeOK(w, map[string]any{"approval": nil})
		return
	}
	view, err := a.syncTaskApproval(r.Context(), task)
	if err != nil {
		a.fail(w, "读取审批状态失败", err)
		return
	}
	writeOK(w, map[string]any{"approval": view})
}
