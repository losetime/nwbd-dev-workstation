package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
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
	if payload.Status == "已批准" && decision.Action == "stage.tasks_generate" {
		missing, err := a.missingStageRoles(r.Context(), projectID, decision)
		if err != nil {
			a.fail(w, "校验阶段任务岗位失败", err)
			return
		}
		if len(missing) > 0 {
			writeError(w, http.StatusUnprocessableEntity, "ROLE_UNASSIGNED",
				"以下岗位还没有项目成员："+strings.Join(missing, "、")+"；请先在「项目人员」里添加后再批准", nil)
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

// missingStageRoles 检查 stage.tasks_generate 提议里要生成的任务类型，返回没人负责的岗位。
// 在批准前拦截，提议保持「提议」状态，补人后可以再次批准。
func (a *API) missingStageRoles(ctx context.Context, projectID string, d *store.Decision) ([]string, error) {
	var payload struct {
		Codes []string `json:"codes"`
	}
	if len(d.Payload) > 0 {
		_ = json.Unmarshal(d.Payload, &payload)
	}
	missing := map[string]bool{}
	for _, code := range payload.Codes {
		tt, err := a.store.GetTaskType(ctx, code)
		if err != nil {
			return nil, err
		}
		if tt == nil {
			continue
		}
		if _, ruleOwner := a.store.ResolveTaskRule(ctx, projectID, d.TargetID, code); ruleOwner != "" {
			member, err := a.store.IsProjectMember(ctx, projectID, ruleOwner)
			if err != nil {
				return nil, err
			}
			if member {
				continue
			}
		}
		if tt.DefaultProjectRole == "" {
			continue
		}
		member, err := a.store.FirstMemberByRole(ctx, projectID, tt.DefaultProjectRole)
		if err != nil {
			return nil, err
		}
		if member == nil {
			missing[tt.DefaultProjectRole] = true
		}
	}
	out := make([]string, 0, len(missing))
	for role := range missing {
		out = append(out, role)
	}
	sort.Strings(out)
	return out, nil
}
