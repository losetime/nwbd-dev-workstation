package api

import (
	"net/http"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// GET /api/admin/executors 页面配置：执行者与技能模板。
func (a *API) listExecutors(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	agents, err := a.store.ListExecutors(r.Context())
	if err != nil {
		a.fail(w, "读取执行者失败", err)
		return
	}
	skills, err := a.store.ListAgentSkills(r.Context())
	if err != nil {
		a.fail(w, "读取技能模板失败", err)
		return
	}
	types, err := a.store.ListTaskTypes(r.Context(), false)
	if err != nil {
		a.fail(w, "读取任务类型失败", err)
		return
	}
	taskTypeItems := make([]map[string]any, 0, len(types))
	for _, t := range types {
		taskTypeItems = append(taskTypeItems, map[string]any{
			"code": t.Code, "name": t.Name, "executor_actor_id": t.ExecutorActorID,
		})
	}
	executorItems := make([]map[string]any, 0, len(agents))
	for _, agent := range agents {
		codes, _ := a.store.ListExecutorTaskTypes(r.Context(), agent.ID)
		executorItems = append(executorItems, map[string]any{
			"id": agent.ID, "name": agent.Name, "status": agent.Status,
			"model_name": agent.ModelName, "concurrency": agent.Concurrency,
			"capabilities": agent.Capabilities, "task_types": codes,
		})
	}
	skillItems := make([]map[string]any, 0, len(skills))
	for _, sk := range skills {
		skillItems = append(skillItems, map[string]any{
			"id": sk.ID, "code": sk.Code, "name": sk.Name, "kind": sk.Kind,
			"task_type_code": sk.TaskTypeCode, "output_kind": sk.OutputKind,
			"prompt": sk.Prompt, "version": sk.Version, "enabled": sk.Enabled,
		})
	}
	writeOK(w, map[string]any{
		"executors": executorItems, "skills": skillItems, "task_types": taskTypeItems,
	})
}

// POST /api/admin/executors 新建执行者。
func (a *API) createExecutor(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	in, codes, ok := parseExecutorBody(w, r)
	if !ok {
		return
	}
	agent, err := a.store.CreateExecutor(r.Context(), in)
	if err != nil {
		a.fail(w, "新建执行者失败", err)
		return
	}
	if err := a.store.AssignExecutorTaskTypes(r.Context(), agent.ID, codes); err != nil {
		a.fail(w, "分配任务类型失败", err)
		return
	}
	a.emitEvent(r, "agent.executor_created", "actor", agent.ID, "", map[string]any{
		"name": agent.Name, "model": agent.ModelName,
	})
	writeOK(w, map[string]any{"id": agent.ID})
}

// PATCH /api/admin/executors/{id} 修改执行者配置。
func (a *API) updateExecutor(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	in, codes, ok := parseExecutorBody(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if err := a.store.UpdateExecutor(r.Context(), id, in); err != nil {
		a.fail(w, "更新执行者失败", err)
		return
	}
	if err := a.store.AssignExecutorTaskTypes(r.Context(), id, codes); err != nil {
		a.fail(w, "分配任务类型失败", err)
		return
	}
	a.emitEvent(r, "agent.executor_updated", "actor", id, "", map[string]any{
		"name": in.Name, "model": in.ModelName,
	})
	writeOK(w, map[string]any{"ok": true})
}

func parseExecutorBody(w http.ResponseWriter, r *http.Request) (store.ExecutorInput, []string, bool) {
	var body struct {
		Name        string   `json:"name"`
		ModelName   string   `json:"model_name"`
		Concurrency int      `json:"concurrency"`
		TaskTypes   []string `json:"task_types"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BODY", "请求格式错误", nil)
		return store.ExecutorInput{}, nil, false
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_NAME", "执行者名称必填", nil)
		return store.ExecutorInput{}, nil, false
	}
	modelName := strings.TrimSpace(body.ModelName)
	if modelName == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_MODEL", "模型名必填", nil)
		return store.ExecutorInput{}, nil, false
	}
	concurrency := body.Concurrency
	if concurrency < 1 {
		concurrency = 1
	}
	if concurrency > 4 {
		concurrency = 4
	}
	codes := make([]string, 0, len(body.TaskTypes))
	for _, code := range body.TaskTypes {
		if c := strings.TrimSpace(code); c != "" {
			codes = append(codes, c)
		}
	}
	return store.ExecutorInput{
		Name: name, ModelName: modelName, Concurrency: concurrency,
		Capabilities: codes,
	}, codes, true
}

// GET /api/admin/skills-config 技能模板列表。
func (a *API) listAgentSkills(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	skills, err := a.store.ListAgentSkills(r.Context())
	if err != nil {
		a.fail(w, "读取技能模板失败", err)
		return
	}
	out := make([]map[string]any, 0, len(skills))
	for _, sk := range skills {
		out = append(out, map[string]any{
			"id": sk.ID, "code": sk.Code, "name": sk.Name, "kind": sk.Kind,
			"task_type_code": sk.TaskTypeCode, "output_kind": sk.OutputKind,
			"prompt": sk.Prompt, "version": sk.Version, "enabled": sk.Enabled,
		})
	}
	writeOK(w, map[string]any{"items": out})
}

// PATCH /api/admin/skills-config/{id} 保存技能模板。
func (a *API) updateAgentSkill(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	var body struct {
		Name         string `json:"name"`
		TaskTypeCode string `json:"task_type_code"`
		OutputKind   string `json:"output_kind"`
		Prompt       string `json:"prompt"`
		Enabled      *bool  `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BODY", "请求格式错误", nil)
		return
	}
	if body.OutputKind != "markdown" && body.OutputKind != "docx_plan" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_OUTPUT", "输出类型只能是 markdown 或 docx_plan", nil)
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	in := store.AgentSkill{
		Name: strings.TrimSpace(body.Name), TaskTypeCode: strings.TrimSpace(body.TaskTypeCode),
		OutputKind: body.OutputKind, Prompt: body.Prompt, Enabled: enabled,
	}
	if in.Name == "" || strings.TrimSpace(in.Prompt) == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "名称和提示词必填", nil)
		return
	}
	if err := a.store.UpdateAgentSkill(r.Context(), r.PathValue("id"), in); err != nil {
		a.fail(w, "保存技能模板失败", err)
		return
	}
	writeOK(w, map[string]any{"ok": true})
}
