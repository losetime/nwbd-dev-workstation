package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// PATCH /api/projects/{id}/decisions/{decisionId} 项目经理 / 部门经理确认阶段推进提议。
func (a *API) decideProjectDecision(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "myproj")
	if !ok {
		return
	}
	projectID := r.PathValue("id")
	project, err := a.store.GetProject(r.Context(), projectID)
	if err != nil || project == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
		return
	}
	if !isBoss(user) {
		member, err := a.store.IsProjectMember(r.Context(), projectID, user.ID)
		if err != nil || !member {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "只能确认自己参与的项目", nil)
			return
		}
	}

	decision, err := a.store.GetDecision(r.Context(), r.PathValue("decisionId"))
	if err != nil || decision == nil || decision.ProjectID != projectID {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "提议不存在", nil)
		return
	}
	if decision.Status != "提议" {
		writeError(w, http.StatusConflict, "DECISION_HANDLED", "该提议已处理", nil)
		return
	}

	isManager, _ := a.store.IsProjectManager(r.Context(), projectID, user.ID)
	switch decision.RiskLevel {
	case "L3":
		if !isBoss(user) {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "该提议需要部门经理确认", nil)
			return
		}
	case "L2":
		if !isBoss(user) && !isManager {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "该提议需要项目经理确认", nil)
			return
		}
	default:
		if !isBoss(user) && !isManager {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "该提议需要项目经理确认", nil)
			return
		}
	}

	var payload struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &payload); err != nil || (payload.Status != "已批准" && payload.Status != "已拒绝") {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_STATUS", "只能批准或拒绝", nil)
		return
	}
	// 阶段任务不再整批校验岗位：生成的环节由 worker 逐条跳过缺人的任务并汇总成
	// 「任务缺少负责人」待办，补人后自动重试，避免一个岗位缺人卡住整批任务。
	if payload.Status == "已批准" &&
		(decision.Action == "task.early_start" || decision.Action == "task.cross_stage_issue") {
		reason, err := a.crossStageIssueNotReadyReason(r.Context(), projectID, decision)
		if err != nil {
			a.fail(w, "校验跨阶段下发条件失败", err)
			return
		}
		if reason != "" {
			writeError(w, http.StatusUnprocessableEntity, "CROSS_STAGE_ISSUE_NOT_READY", reason, nil)
			return
		}
	}
	if payload.Status == "已批准" && decision.Action == "procurement.approval_start" {
		reason, err := a.procurementApprovalNotReadyReason(r.Context(), projectID, decision)
		if err != nil {
			a.fail(w, "校验采购审批条件失败", err)
			return
		}
		if reason != "" {
			writeError(w, http.StatusUnprocessableEntity, "PROCUREMENT_NOT_READY", reason, nil)
			return
		}
	}
	if payload.Status == "已批准" && decision.Action == "project.start" {
		// 部门经理确认启动即视为确认项目配置：固化当前生效规则，启动后锁定任务跳过。
		if err := a.store.LockProjectExecutionConfig(r.Context(), projectID, user.ID); err != nil {
			a.fail(w, "确认项目配置失败", err)
			return
		}
	}
	changed, err := a.store.SetDecisionStatus(r.Context(), decision.ID, payload.Status, user.ID)
	if err != nil {
		a.fail(w, "更新提议失败", err)
		return
	}
	if !changed {
		writeError(w, http.StatusConflict, "DECISION_HANDLED", "该提议已处理", nil)
		return
	}
	if payload.Status == "已批准" {
		a.emitEvent(r, "decision.approved", "decision", decision.ID, projectID, map[string]any{
			"decision_id": decision.ID, "action": decision.Action, "target_id": decision.TargetID,
			"risk_level": decision.RiskLevel,
		})
	}
	writeOK(w, map[string]any{"ok": true})
}

// crossStageIssueNotReadyReason 检查跨阶段下发提议现在还能不能批准。
// 返回空字符串表示可以批准；否则返回给用户看的原因，提议保持待处理。
func (a *API) crossStageIssueNotReadyReason(ctx context.Context, projectID string, d *store.Decision) (string, error) {
	var payload struct {
		TaskTypeCode string `json:"task_type_code"`
	}
	if err := json.Unmarshal(d.Payload, &payload); err != nil || strings.TrimSpace(payload.TaskTypeCode) == "" {
		return "跨阶段下发提议缺少任务类型", nil
	}
	code := strings.TrimSpace(payload.TaskTypeCode)
	tt, err := a.store.GetTaskType(ctx, code)
	if err != nil {
		return "", err
	}
	if tt == nil {
		return "任务类型不存在", nil
	}
	if !tt.Enabled {
		return "任务类型已停用", nil
	}
	exists, err := a.store.TaskTypeExistsInProject(ctx, projectID, code)
	if err != nil {
		return "", err
	}
	if exists {
		// 任务可能已经由阶段启动或手工下发创建；批准这条提议只做关闭，不再重复建任务。
		return "", nil
	}
	project, err := a.store.GetProject(ctx, projectID)
	if err != nil {
		return "", err
	}
	if project == nil {
		return "项目不存在", nil
	}
	book, err := a.store.PlaybookForProjectType(ctx, project.Type)
	if err != nil {
		return "", err
	}
	if book == nil {
		return "项目类型没有已发布的流程定义", nil
	}
	tpl, err := a.store.TaskTemplateByType(ctx, book.ID, code)
	if err != nil {
		return "", err
	}
	if tpl == nil {
		return "任务类型不在当前项目流程里", nil
	}
	if a.store.TaskRuleSkipped(ctx, projectID, tpl.StageKey, code) {
		return "该任务所在阶段已被项目配置跳过", nil
	}
	milestones, err := a.store.ListMilestones(ctx, projectID)
	if err != nil {
		return "", err
	}
	for _, milestone := range milestones {
		if milestone.Stage == tpl.StageKey && milestone.Status == "不适用" {
			return "该任务所在阶段已标记为不适用", nil
		}
	}

	types, err := a.store.ListTaskTypes(ctx, true)
	if err != nil {
		return "", err
	}
	typeByCode := make(map[string]*store.TaskType, len(types))
	for i := range types {
		typeByCode[types[i].Code] = &types[i]
	}
	for _, dep := range tt.DependsOn {
		if typeByCode[dep] != nil {
			depTpl, err := a.store.TaskTemplateByType(ctx, book.ID, dep)
			if err != nil {
				return "", err
			}
			if depTpl != nil && a.store.TaskRuleSkipped(ctx, projectID, depTpl.StageKey, dep) {
				continue
			}
		}
		ok, err := a.store.HasCompletedTaskType(ctx, projectID, dep)
		if err != nil {
			return "", err
		}
		if !ok {
			return "前置任务还没有全部完成：" + dep, nil
		}
	}

	if _, ruleOwner := a.store.ResolveTaskRule(ctx, projectID, tpl.StageKey, code); ruleOwner != "" {
		member, err := a.store.IsProjectMember(ctx, projectID, ruleOwner)
		if err != nil {
			return "", err
		}
		if member {
			return "", nil
		}
	}
	if tt.DefaultProjectRole != "" {
		member, err := a.store.FirstMemberByRole(ctx, projectID, tt.DefaultProjectRole)
		if err != nil {
			return "", err
		}
		if member == nil {
			return "岗位「" + tt.DefaultProjectRole + "」还没有项目成员，请先在「项目人员」里添加", nil
		}
		return "", nil
	}
	members, err := a.store.ListMembers(ctx, projectID)
	if err != nil {
		return "", err
	}
	for _, member := range members {
		if member.ProjectRole == "项目经理" && member.Status == "参与中" {
			return "", nil
		}
	}
	return "项目没有在任项目经理", nil
}
