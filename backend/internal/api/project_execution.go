package api

import (
	"net/http"
	"strings"
)

// GET /api/projects/{id}/execution-config 项目执行配置：任务类型 → agent / 人工。
func (a *API) getProjectExecutionConfig(w http.ResponseWriter, r *http.Request) {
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
			writeError(w, http.StatusForbidden, "FORBIDDEN", "只能查看自己参与的项目", nil)
			return
		}
	}
	modes, err := a.store.ListProjectTaskModes(r.Context(), projectID)
	if err != nil {
		a.fail(w, "读取执行配置失败", err)
		return
	}
	types, err := a.store.ListTaskTypes(r.Context(), false)
	if err != nil {
		a.fail(w, "读取任务类型失败", err)
		return
	}
	items := make([]map[string]any, 0, len(types))
	for _, t := range types {
		mode := modes[t.Code]
		if mode != "human" {
			mode = "agent"
		}
		skills := make([]string, 0, len(t.Skills))
		for _, sk := range t.Skills {
			skills = append(skills, sk.Name)
		}
		items = append(items, map[string]any{
			"code": t.Code, "name": t.Name, "group_name": t.GroupName,
			"mode": mode, "skills": skills,
		})
	}
	writeOK(w, map[string]any{"items": items})
}

// PUT /api/projects/{id}/execution-config 保存项目执行配置（仅项目经理 / 部门经理）。
func (a *API) saveProjectExecutionConfig(w http.ResponseWriter, r *http.Request) {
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
		manager, err := a.store.IsProjectManager(r.Context(), projectID, user.ID)
		if err != nil || !manager {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "只有项目经理可以修改执行配置", nil)
			return
		}
	}
	var payload struct {
		Items []struct {
			Code string `json:"code"`
			Mode string `json:"mode"`
		} `json:"items"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BODY", "请求格式错误", nil)
		return
	}
	modes := map[string]string{}
	for _, item := range payload.Items {
		code := strings.TrimSpace(item.Code)
		if code == "" {
			continue
		}
		if item.Mode != "human" {
			item.Mode = "agent"
		}
		modes[code] = item.Mode
	}
	if err := a.store.SetProjectTaskModes(r.Context(), projectID, user.ID, modes); err != nil {
		a.fail(w, "保存执行配置失败", err)
		return
	}
	a.writeAudit(r, "project.execution_config", "project", projectID, map[string]any{"count": len(modes), "actor": user.Name})
	a.emitEvent(r, "project.execution_config_updated", "project", projectID, projectID, map[string]any{
		"count": len(modes), "by": user.Name,
	})
	writeOK(w, map[string]any{"ok": true})
}
