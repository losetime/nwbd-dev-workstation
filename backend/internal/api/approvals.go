package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/planapproval"
	"nwbd-dev-workstation/internal/store"
)

// GET /api/approvals/contracts 03 销售合同签订单列表（项目代号下拉），只读本地审批缓存。
func (a *API) listContractApprovals(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "myproj"); !ok {
		return
	}
	since := time.Now().AddDate(0, 0, -119)
	rows, err := a.store.ListContractApprovals(r.Context(), store.ApprovalContractFilter{
		ProcessCode: a.cfg.ContractProcessCode,
		Since:       &since,
	})
	if err != nil {
		a.fail(w, "读取合同签订单失败", err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"instance_id":   row.InstanceID,
			"title":         row.Title,
			"project_code":  row.ProjectCode,
			"contract_name": row.FormValue("合同名称"),
			"customer":      row.FormValue("甲方单位"),
			"status":        row.Status,
			"business_id":   row.BusinessID,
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
	return a.approvalCache.StartProjectPlan(ctx, planapproval.StartInput{
		ProcessCode: a.cfg.ApprovalProcessCode, AgentID: a.cfg.ApprovalAgentID,
		User: user, Project: project, Owner: owner,
		Source: in.Source, ContractInstanceID: in.ContractInstanceID,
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

// syncTaskApproval 只读本地审批快照，不再从业务读取路径访问钉钉。
func (a *API) syncTaskApproval(ctx context.Context, task *store.BoardTask) (map[string]any, error) {
	if task.ApprovalInstanceID == "" {
		return nil, nil
	}
	row, err := a.store.GetApprovalCache(ctx, task.ApprovalInstanceID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	inst := &dingtalk.ProcessInstance{Status: row.Status, Result: row.Result}
	status := approvalStatus(inst)
	tasks := make([]map[string]any, 0, len(row.Tasks))
	for _, t := range row.Tasks {
		tasks = append(tasks, map[string]any{
			"task_id": t.TaskID, "user_id": t.UserID, "status": t.Status,
			"result": t.Result, "activity_id": t.ActivityID,
		})
	}
	ops := make([]map[string]any, 0, len(row.Operations))
	for _, op := range row.Operations {
		date := time.Time{}
		if op.Date != nil {
			date = *op.Date
		}
		ops = append(ops, map[string]any{
			"user_id": op.UserID, "date": date, "type": op.Type,
			"result": op.Result, "remark": op.Remark, "show_name": op.ShowName,
		})
	}
	createTime := time.Time{}
	if row.DingCreatedAt != nil {
		createTime = *row.DingCreatedAt
	}
	return map[string]any{
		"instance_id":    row.InstanceID,
		"title":          row.Title,
		"status":         status,
		"finalized":      false,
		"finalize_error": row.ApplyError,
		"task_status":    task.Status,
		"archive_status": task.ArchiveStatus,
		"raw_status":     row.Status,
		"result":         row.Result,
		"business_id":    row.BusinessID,
		"create_time":    createTime,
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
	if task.ApprovalInstanceID == "" {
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
