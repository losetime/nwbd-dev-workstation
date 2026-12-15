package api

import (
	"net/http"
	"sort"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

type executionConfigItem struct {
	Code               string   `json:"code"`
	Name               string   `json:"name"`
	StageKey           string   `json:"stage_key"`
	StageName          string   `json:"stage_name"`
	Mode               string   `json:"mode"`
	OwnerID            string   `json:"owner_id"`
	DefaultProjectRole string   `json:"default_project_role"`
	AutoOwnerID        string   `json:"auto_owner_id"`
	AutoOwnerName      string   `json:"auto_owner_name"`
	RoleMissing        bool     `json:"role_missing"`
	DependsOn          []string `json:"depends_on"`
	DependsOnNames     []string `json:"depends_on_names"`
	SortOrder          int      `json:"sort_order"`
	Skip               bool     `json:"skip"`
	Skills             []string `json:"skills"`
}

// GET /api/projects/{id}/execution-config 项目执行配置：按里程碑列出项目任务类型的执行方式与负责人。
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

	types, err := a.store.ListTaskTypes(r.Context(), false)
	if err != nil {
		a.fail(w, "读取任务类型失败", err)
		return
	}
	rules, err := a.store.ListProjectTaskRules(r.Context(), projectID)
	if err != nil {
		a.fail(w, "读取项目配置失败", err)
		return
	}
	ruleMap := map[string]store.ProjectTaskRule{}
	for _, rule := range rules {
		ruleMap[rule.StageKey+"|"+rule.TaskTypeCode] = rule
	}

	// 当前项目类型的流程：阶段顺序 + 任务模板所在里程碑。
	type stageInfo struct {
		Key       string
		Name      string
		SortOrder int
	}
	var stages []stageInfo
	templateStage := map[string]string{}
	templateSort := map[string]int{}
	stageSort := map[string]int{}
	if book, err := a.store.PlaybookForProjectType(r.Context(), project.Type); err == nil && book != nil {
		if list, err := a.store.ListPlaybookStages(r.Context(), book.ID); err == nil {
			for _, stage := range list {
				stages = append(stages, stageInfo{Key: stage.Key, Name: stage.Name, SortOrder: stage.SortOrder})
				stageSort[stage.Key] = stage.SortOrder
			}
		}
		if templates, err := a.store.ListAllTaskTemplates(r.Context(), book.ID); err == nil {
			for _, tpl := range templates {
				if _, exists := templateStage[tpl.TaskTypeCode]; !exists {
					templateStage[tpl.TaskTypeCode] = tpl.StageKey
					templateSort[tpl.TaskTypeCode] = tpl.SortOrder
				}
			}
		}
	}
	stageName := map[string]string{}
	for _, stage := range stages {
		stageName[stage.Key] = stage.Name
	}

	members, err := a.store.ListMembers(r.Context(), projectID)
	if err != nil {
		a.fail(w, "读取项目成员失败", err)
		return
	}
	roleFirst := firstMemberByRole(members)
	typeName := make(map[string]string, len(types))
	for _, t := range types {
		typeName[t.Code] = t.Name
	}

	items := make([]executionConfigItem, 0, len(types))
	for _, t := range types {
		if t.GroupName != "项目任务" {
			continue
		}
		stageKey := templateStage[t.Code]
		name := stageName[stageKey]
		if name == "" {
			name = "其他"
		}
		rule := ruleMap[stageKey+"|"+t.Code]
		mode := rule.Mode
		if mode == "" {
			// 编码/自测试由本地 nwai CLI 执行，默认展示为人机协同。
			if store.IsCodingTaskType(t.Code) {
				mode = "human"
			} else {
				mode = "agent"
			}
		} else if mode != "human" {
			mode = "agent"
		}
		skip := rule.Skip
		if rule.TaskTypeCode == "" {
			// 没有显式规则时按项目类型的默认值展示，保存后固化为项目规则。
			skip = !store.DefaultTaskEnabled(project.Type, t.Code)
		}
		skills := make([]string, 0, len(t.Skills))
		for _, sk := range t.Skills {
			skills = append(skills, sk.Name)
		}
		dependsNames := make([]string, 0, len(t.DependsOn))
		for _, code := range t.DependsOn {
			label := code
			if depName := typeName[code]; depName != "" {
				label = depName
			}
			dependsNames = append(dependsNames, label)
		}
		item := executionConfigItem{
			Code: t.Code, Name: t.Name, StageKey: stageKey, StageName: name,
			Mode: mode, OwnerID: rule.OwnerID, Skip: skip, Skills: skills,
			DefaultProjectRole: t.DefaultProjectRole,
			DependsOn:          t.DependsOn, DependsOnNames: dependsNames,
			SortOrder: templateSort[t.Code],
		}
		if auto := roleFirst[t.DefaultProjectRole]; auto != nil {
			item.AutoOwnerID = auto.UserID
			item.AutoOwnerName = auto.Name
		} else if t.DefaultProjectRole != "" {
			item.RoleMissing = true
		}
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool {
		ri, rj := stageSort[items[i].StageKey], stageSort[items[j].StageKey]
		if items[i].StageKey == "" {
			ri = 999
		}
		if items[j].StageKey == "" {
			rj = 999
		}
		if ri != rj {
			return ri < rj
		}
		si, sj := items[i].SortOrder, items[j].SortOrder
		if si == 0 {
			si = 9999
		}
		if sj == 0 {
			sj = 9999
		}
		if si != sj {
			return si < sj
		}
		return items[i].Code < items[j].Code
	})

	memberItems := make([]map[string]any, 0, len(members))
	for _, m := range members {
		if m.Status != "参与中" {
			continue
		}
		memberItems = append(memberItems, map[string]any{
			"id": m.UserID, "name": m.Name, "project_role": m.ProjectRole, "job_type": m.JobType,
			"is_primary": m.IsPrimary,
		})
	}

	started, err := a.store.IsProjectStarted(r.Context(), projectID)
	if err != nil {
		a.fail(w, "读取项目启动状态失败", err)
		return
	}
	writeOK(w, map[string]any{
		"items": items, "members": memberItems,
		"started": started, "skip_locked": started,
	})
}

// firstMemberByRole 按岗位找加入最早的参与中成员；同一时间按姓名排序。
func firstMemberByRole(members []store.Member) map[string]*store.Member {
	out := map[string]*store.Member{}
	for i := range members {
		m := &members[i]
		if m.Status != "参与中" || m.ProjectRole == "" {
			continue
		}
		current := out[m.ProjectRole]
		if current == nil || memberEarlier(m, current) {
			out[m.ProjectRole] = m
		}
	}
	return out
}

func memberEarlier(a, b *store.Member) bool {
	if a.JoinedAt == nil {
		return false
	}
	if b.JoinedAt == nil {
		return true
	}
	if a.JoinedAt.Equal(*b.JoinedAt) {
		return a.Name < b.Name
	}
	return a.JoinedAt.Before(*b.JoinedAt)
}

// PUT /api/projects/{id}/execution-config 保存执行配置（仅项目经理 / 部门经理）。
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
			writeError(w, http.StatusForbidden, "FORBIDDEN", "只有项目经理可以修改项目配置", nil)
			return
		}
	}

	var payload struct {
		Items []struct {
			Code     string `json:"code"`
			StageKey string `json:"stage_key"`
			Mode     string `json:"mode"`
			OwnerID  string `json:"owner_id"`
			Skip     bool   `json:"skip"`
		} `json:"items"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BODY", "请求格式错误", nil)
		return
	}

	types, err := a.store.ListTaskTypes(r.Context(), false)
	if err != nil {
		a.fail(w, "读取任务类型失败", err)
		return
	}
	projectTypes := map[string]bool{}
	for _, t := range types {
		if t.GroupName == "项目任务" {
			projectTypes[t.Code] = true
		}
	}

	members, err := a.store.ListMembers(r.Context(), projectID)
	if err != nil {
		a.fail(w, "读取项目成员失败", err)
		return
	}
	memberSet := map[string]bool{}
	for _, m := range members {
		if m.Status == "参与中" {
			memberSet[m.UserID] = true
		}
	}

	locked, err := a.store.IsProjectStarted(r.Context(), projectID)
	if err != nil {
		a.fail(w, "读取项目启动状态失败", err)
		return
	}
	present := map[string]bool{}
	if locked {
		// 项目启动后只锁定「跳过」，执行方式与负责人仍可调整。
		for _, item := range payload.Items {
			code := strings.TrimSpace(item.Code)
			if code == "" || !projectTypes[code] {
				continue
			}
			stageKey := strings.TrimSpace(item.StageKey)
			if item.Skip != a.store.TaskRuleSkipped(r.Context(), projectID, stageKey, code) {
				writeError(w, http.StatusConflict, "SKIP_LOCKED", "项目已启动，任务跳过配置已锁定，不能修改跳过", nil)
				return
			}
			present[stageKey+"|"+code] = true
		}
	}

	rules := make([]store.ProjectTaskRule, 0, len(payload.Items))
	for _, item := range payload.Items {
		code := strings.TrimSpace(item.Code)
		if code == "" || !projectTypes[code] {
			continue
		}
		ownerID := strings.TrimSpace(item.OwnerID)
		if ownerID != "" && !memberSet[ownerID] {
			writeError(w, http.StatusUnprocessableEntity, "INVALID_OWNER", "负责人必须是本项目参与中的成员", nil)
			return
		}
		mode := item.Mode
		if mode != "human" {
			mode = "agent"
		}
		rules = append(rules, store.ProjectTaskRule{
			ProjectID: projectID, StageKey: strings.TrimSpace(item.StageKey),
			TaskTypeCode: code, Mode: mode, OwnerID: ownerID, Skip: item.Skip,
		})
	}
	if locked {
		// 未出现在本次提交里的已有规则原样保留，避免删除规则导致跳过口径变化。
		existing, err := a.store.ListProjectTaskRules(r.Context(), projectID)
		if err != nil {
			a.fail(w, "读取项目配置失败", err)
			return
		}
		for _, rule := range existing {
			if !present[rule.StageKey+"|"+rule.TaskTypeCode] {
				rules = append(rules, rule)
			}
		}
	}
	if err := a.store.SetProjectTaskRules(r.Context(), projectID, user.ID, rules); err != nil {
		a.fail(w, "保存项目配置失败", err)
		return
	}
	a.writeAudit(r, "project.execution_config", "project", projectID,
		map[string]any{"count": len(rules), "actor": user.Name})
	a.emitEvent(r, "project.execution_config_updated", "project", projectID, projectID, map[string]any{
		"count": len(rules), "by": user.Name,
	})
	writeOK(w, map[string]any{"ok": true})
}
