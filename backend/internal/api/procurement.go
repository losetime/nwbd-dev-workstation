package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"nwbd-dev-workstation/internal/plandoc"
	"nwbd-dev-workstation/internal/procurement"
	"nwbd-dev-workstation/internal/store"
)

// procurementApprovalNotReadyReason 检查采购审批提议现在能不能批准。
// 返回空字符串表示可以批准；否则返回给用户看的原因，提议保持待处理。
func (a *API) procurementApprovalNotReadyReason(ctx context.Context, projectID string, d *store.Decision) (string, error) {
	var payload struct {
		TaskID string `json:"task_id"`
	}
	if len(d.Payload) > 0 {
		_ = json.Unmarshal(d.Payload, &payload)
	}
	taskID := strings.TrimSpace(payload.TaskID)
	if taskID == "" {
		return "采购审批提议缺少采购清单任务", nil
	}
	task, err := a.store.GetBoardTask(ctx, taskID)
	if err != nil {
		return "", err
	}
	if task == nil || task.ProjectID != projectID {
		return "采购清单任务不存在", nil
	}
	if strings.TrimSpace(task.ApprovalInstanceID) != "" {
		return "采购审批已经发起过了", nil
	}
	if task.Status != "已完成" && task.ArchiveStatus != "待审批" {
		return "采购清单任务还没有归档完成，暂时不能发起审批", nil
	}
	arts, err := a.store.ListArtifacts(ctx, taskID)
	if err != nil {
		return "", err
	}
	hasArtifact := false
	for i := range arts {
		if arts[i].Attempt == task.AttemptCount {
			hasArtifact = true
			break
		}
	}
	if !hasArtifact {
		return "采购清单任务还没有产出，请先上传采购清单", nil
	}
	return "", nil
}

// getProcurementPreview 返回采购生产阶段的采购清单与审批准备情况。
//
// GET /api/projects/{id}/procurement/preview
func (a *API) getProcurementPreview(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "myproj")
	if !ok {
		return
	}
	projectID := r.PathValue("id")
	canView, err := a.canManageProject(r, user, projectID)
	if err != nil {
		a.fail(w, "校验项目权限失败", err)
		return
	}
	if !canView {
		member, err := a.store.IsProjectMember(r.Context(), projectID, user.ID)
		if err != nil {
			a.fail(w, "校验项目成员失败", err)
			return
		}
		if !member {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "无权查看该项目采购信息", nil)
			return
		}
	}

	task, err := a.store.TaskByType(r.Context(), projectID, store.TaskTypeProcurementListCode)
	if err != nil {
		a.fail(w, "读取采购清单任务失败", err)
		return
	}
	out := map[string]any{
		"task_id": "", "task_name": "", "task_status": "",
		"has_artifact": false, "artifact_name": "",
		"items": 0, "amount": "0", "link": "",
		"ready": false, "reason": "项目还没有生成采购清单任务",
	}
	if task != nil {
		out["task_id"] = task.ID
		out["task_name"] = task.Name
		out["task_status"] = task.Status
		out["link"] = strings.TrimRight(a.cfg.PublicBaseURL, "/") + "/tasks/" + task.ID
		arts, err := a.store.ListArtifacts(r.Context(), task.ID)
		if err != nil {
			a.fail(w, "读取采购清单产出失败", err)
			return
		}
		for i := range arts {
			if arts[i].Attempt == task.AttemptCount {
				out["has_artifact"] = true
				out["artifact_name"] = arts[i].Name
				break
			}
		}
		out["ready"] = (task.Status == "已完成" || task.ArchiveStatus == "待审批") && out["has_artifact"] == true &&
			strings.TrimSpace(task.ApprovalInstanceID) == "" && strings.TrimSpace(task.ApprovalStatus) == ""
		if !out["ready"].(bool) {
			switch {
			case task.Status != "已完成" && task.ArchiveStatus != "待审批":
				out["reason"] = "采购清单任务还没有归档完成"
			case out["has_artifact"] != true:
				out["reason"] = "采购清单任务还没有产出"
			case strings.TrimSpace(task.ApprovalInstanceID) != "":
				out["reason"] = "采购审批已发起"
			}
		} else {
			out["reason"] = ""
		}
	}

	if plan, err := a.store.GetProjectPlan(r.Context(), projectID); err == nil && plan != nil && len(plan.Parsed) > 0 {
		var doc plandoc.Document
		if json.Unmarshal(plan.Parsed, &doc) == nil {
			items, amount := procurement.Summary(&doc)
			out["items"] = items
			out["amount"] = amount
		}
	}
	writeOK(w, out)
}
