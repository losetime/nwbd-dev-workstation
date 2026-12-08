package api

import (
	"fmt"
	"net/http"
	"strings"

	"nwbd-dev-workstation/internal/domain"
	"nwbd-dev-workstation/internal/store"
)

// GET /api/projects/{id}/personnel-candidates 项目人员候选人：全部在职人员 + 当前项目岗位。
func (a *API) listPersonnelCandidates(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "myproj")
	if !ok {
		return
	}
	if !isBoss(user) {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有部门经理可以管理项目人员", nil)
		return
	}
	projectID := r.PathValue("id")
	project, err := a.store.GetProject(r.Context(), projectID)
	if err != nil || project == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
		return
	}
	items, err := a.store.ListPersonnelCandidates(r.Context(), projectID)
	if err != nil {
		a.fail(w, "读取项目人员候选人失败", err)
		return
	}
	writeOK(w, map[string]any{"items": items, "total": len(items)})
}

// PUT /api/projects/{id}/personnel 批量保存项目人员（仅部门经理）。
func (a *API) saveProjectPersonnel(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "myproj")
	if !ok {
		return
	}
	if !isBoss(user) {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有部门经理可以调整项目人员", nil)
		return
	}
	projectID := r.PathValue("id")
	project, err := a.store.GetProject(r.Context(), projectID)
	if err != nil || project == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
		return
	}

	var payload struct {
		Members []struct {
			UserID      string `json:"user_id"`
			ProjectRole string `json:"project_role"`
		} `json:"members"`
		PrimaryManagerID string `json:"primary_manager_id"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "请求体不合法", nil)
		return
	}

	entries := make([]store.PersonnelEntry, 0, len(payload.Members))
	seen := map[string]bool{}
	managers := make([]string, 0, 2)
	for _, item := range payload.Members {
		userID := strings.TrimSpace(item.UserID)
		role := strings.TrimSpace(item.ProjectRole)
		if userID == "" {
			writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "成员不能为空", nil)
			return
		}
		if seen[userID] {
			writeError(w, http.StatusUnprocessableEntity, "DUPLICATE_MEMBER", "同一个人不能同时属于两个岗位", nil)
			return
		}
		if !domain.IsValid(domain.ProjectRoles, role) {
			writeError(w, http.StatusUnprocessableEntity, "INVALID_ROLE", "项目岗位不合法", nil)
			return
		}
		seen[userID] = true
		entries = append(entries, store.PersonnelEntry{UserID: userID, Role: role})
		if role == "项目经理" {
			managers = append(managers, userID)
		}
	}
	if len(managers) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_MANAGER", "至少选择一位项目经理", nil)
		return
	}
	primaryID := strings.TrimSpace(payload.PrimaryManagerID)
	if primaryID == "" {
		primaryID = managers[0]
	}
	primaryOK := false
	for _, id := range managers {
		if id == primaryID {
			primaryOK = true
			break
		}
	}
	if !primaryOK {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_MANAGER", "主项目经理必须在项目经理名单里", nil)
		return
	}

	conflicts, err := a.store.SaveProjectPersonnel(r.Context(), projectID, entries, primaryID)
	if err != nil {
		a.fail(w, "保存项目人员失败", err)
		return
	}
	if len(conflicts) > 0 {
		parts := make([]string, 0, len(conflicts))
		for _, c := range conflicts {
			preview := c.Tasks
			if len(preview) > 2 {
				preview = preview[:2]
			}
			text := fmt.Sprintf("%s（%d 项：%s", c.Name, len(c.Tasks), strings.Join(preview, "、"))
			if len(c.Tasks) > 2 {
				text += " 等"
			}
			text += "）"
			parts = append(parts, text)
		}
		writeError(w, http.StatusConflict, "HAS_OPEN_TASKS",
			"以下成员还有未完成任务，不能退出项目："+strings.Join(parts, "；"), nil)
		return
	}

	a.writeAudit(r, "project.personnel", "project", projectID,
		map[string]any{"members": len(entries), "primary_manager": primaryID, "actor": user.Name})
	a.emitEvent(r, "project.personnel_updated", "project", projectID, projectID, map[string]any{
		"members": len(entries), "primary_manager": primaryID, "by": user.Name,
	})
	writeOK(w, map[string]any{"ok": true})
}
