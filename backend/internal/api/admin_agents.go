package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// GET /api/admin/agents 智能体列表。
func (a *API) listAgents(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	agents, err := a.store.ListAgents(r.Context())
	if err != nil {
		a.fail(w, "读取智能体失败", err)
		return
	}
	items := make([]map[string]any, 0, len(agents))
	for _, agent := range agents {
		items = append(items, agentView(agent))
	}
	writeOK(w, map[string]any{"items": items})
}

// PATCH /api/admin/agents/{id} 修改智能体：名称、模型、并发，或启用/停用。
func (a *API) updateAgent(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	var payload struct {
		Name        *string `json:"name"`
		ModelName   *string `json:"model_name"`
		Concurrency *int    `json:"concurrency"`
		Status      *string `json:"status"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BODY", "请求格式错误", nil)
		return
	}
	id := r.PathValue("id")
	agent, err := a.store.AgentByID(r.Context(), id)
	if err != nil || agent == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "智能体不存在", nil)
		return
	}
	if payload.Status != nil {
		if *payload.Status != "启用" && *payload.Status != "停用" {
			writeError(w, http.StatusUnprocessableEntity, "INVALID_STATUS", "状态只能是 启用 / 停用", nil)
			return
		}
		if err := a.store.SetActorStatus(r.Context(), id, *payload.Status); err != nil {
			a.fail(w, "更新智能体状态失败", err)
			return
		}
	}
	if payload.Name != nil || payload.ModelName != nil || payload.Concurrency != nil {
		name := agent.Name
		if payload.Name != nil {
			name = strings.TrimSpace(*payload.Name)
			if name == "" {
				writeError(w, http.StatusUnprocessableEntity, "INVALID_NAME", "名称不能为空", nil)
				return
			}
		}
		modelName := agent.ModelName
		if payload.ModelName != nil {
			modelName = strings.TrimSpace(*payload.ModelName)
			if modelName == "" {
				writeError(w, http.StatusUnprocessableEntity, "INVALID_MODEL", "模型名不能为空", nil)
				return
			}
		}
		concurrency := agent.Concurrency
		if payload.Concurrency != nil {
			concurrency = *payload.Concurrency
		}
		if err := a.store.UpdateAgent(r.Context(), id, name, modelName, concurrency); err != nil {
			a.fail(w, "更新智能体失败", err)
			return
		}
	}
	a.emitEvent(r, "agent.config_updated", "actor", id, "", map[string]any{
		"name": agent.Name, "model": agent.ModelName,
	})
	writeOK(w, map[string]any{"ok": true})
}

// GET /api/admin/playbooks 流程定义（含阶段）。
func (a *API) listPlaybooks(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	books, err := a.store.ListPlaybooks(r.Context())
	if err != nil {
		a.fail(w, "读取流程定义失败", err)
		return
	}
	items := make([]map[string]any, 0, len(books))
	for _, book := range books {
		templates, _ := a.store.ListAllTaskTemplates(r.Context(), book.ID)
		items = append(items, playbookView(book, templates))
	}
	writeOK(w, map[string]any{"items": items})
}

// PATCH /api/admin/playbooks/{id}/stages/{stageKey}
// 更新阶段的「阻塞后续阶段 / 启动时机」配置；只动这两个字段，其余阶段配置不改。
func (a *API) updatePlaybookStage(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	bookID := r.PathValue("id")
	stageKey := r.PathValue("stageKey")

	var payload struct {
		Blocking   *bool   `json:"blocking"`
		StartAfter *string `json:"start_after"`
	}
	if err := decodeJSON(r, &payload); err != nil || payload.Blocking == nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "请求体不合法：缺少 blocking", nil)
		return
	}
	startAfter := ""
	if payload.StartAfter != nil {
		startAfter = strings.TrimSpace(*payload.StartAfter)
	}

	stages, err := a.store.ListPlaybookStages(r.Context(), bookID)
	if err != nil {
		a.fail(w, "读取阶段配置失败", err)
		return
	}
	keys := make(map[string]bool, len(stages))
	found := false
	for _, st := range stages {
		keys[st.Key] = true
		if st.Key == stageKey {
			found = true
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "阶段不存在", nil)
		return
	}
	// 启动时机只能是同流程里的其他阶段；阻塞阶段不使用启动时机（清空）
	if startAfter != "" && (!keys[startAfter] || startAfter == stageKey) {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_START_AFTER", "启动时机必须是同流程中的其他阶段", nil)
		return
	}
	if *payload.Blocking {
		startAfter = ""
	}

	updated, err := a.store.UpdatePlaybookStageConfig(r.Context(), bookID, stageKey, *payload.Blocking, startAfter)
	if err != nil {
		a.fail(w, "保存阶段配置失败", err)
		return
	}
	if !updated {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "阶段不存在", nil)
		return
	}
	a.writeAudit(r, "playbook_stage.update", "playbook_stage", stageKey, map[string]any{
		"playbook_id": bookID, "blocking": *payload.Blocking, "start_after": startAfter,
	})
	writeOK(w, map[string]any{"ok": true, "blocking": *payload.Blocking, "start_after": startAfter})
}

// GET /api/admin/events 最近领域事件。
func (a *API) listDomainEvents(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := a.store.ListEvents(r.Context(), limit)
	if err != nil {
		a.fail(w, "读取领域事件失败", err)
		return
	}
	summary, err := a.store.GetEventSummary(r.Context())
	if err != nil {
		a.fail(w, "读取事件统计失败", err)
		return
	}
	items := make([]map[string]any, 0, len(events))
	for _, event := range events {
		items = append(items, eventView(event))
	}
	writeOK(w, map[string]any{
		"items": items,
		"summary": map[string]any{
			"total": summary.Total, "pending": summary.Pending, "today": summary.Today,
		},
	})
}

// GET /api/admin/decisions 智能体提议。
func (a *API) listDecisions(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	items, err := a.store.ListDecisions(r.Context(), status, limit)
	if err != nil {
		a.fail(w, "读取提议失败", err)
		return
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, a.decisionView(r.Context(), item))
	}
	writeOK(w, map[string]any{"items": out})
}

// PATCH /api/admin/decisions/{id} 批准/拒绝提议（M0 只记录决定，不执行动作）。
func (a *API) decideProposal(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "sysadmin")
	if !ok {
		return
	}
	var payload struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &payload); err != nil || (payload.Status != "已批准" && payload.Status != "已拒绝") {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_STATUS", "只能批准或拒绝", nil)
		return
	}
	changed, err := a.store.SetDecisionStatus(r.Context(), r.PathValue("id"), payload.Status, user.ID)
	if err != nil {
		a.fail(w, "更新提议失败", err)
		return
	}
	if !changed {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "提议不存在或已处理", nil)
		return
	}
	if payload.Status == "已批准" {
		if d, err := a.store.GetDecision(r.Context(), r.PathValue("id")); err != nil {
			a.log.Warn("读取已批准提议失败", "decision", r.PathValue("id"), "error", err)
		} else if d != nil {
			a.emitEvent(r, "decision.approved", "decision", d.ID, d.ProjectID, map[string]any{
				"decision_id": d.ID, "action": d.Action, "target_id": d.TargetID,
			})
		}
	}
	writeOK(w, map[string]any{"ok": true})
}

// ---------- 视图 ----------

func agentView(a store.Actor) map[string]any {
	return map[string]any{
		"id": a.ID, "kind": a.Kind, "name": a.Name, "status": a.Status,
		"role": a.Role, "capabilities": a.Capabilities,
		"model_provider": a.ModelProvider, "model_name": a.ModelName,
		"concurrency": a.Concurrency, "created_at": a.CreatedAt,
	}
}

func playbookView(p store.Playbook, templates []store.PlaybookTaskTemplate) map[string]any {
	byStage := map[string][]map[string]any{}
	for _, tpl := range templates {
		byStage[tpl.StageKey] = append(byStage[tpl.StageKey], map[string]any{
			"code": tpl.TaskTypeCode, "name": tpl.Name, "estimate_hours": tpl.EstimateHours,
		})
	}
	stages := make([]map[string]any, 0, len(p.Stages))
	for _, stage := range p.Stages {
		tasks := byStage[stage.Key]
		if tasks == nil {
			tasks = []map[string]any{}
		}
		stages = append(stages, map[string]any{
			"key": stage.Key, "name": stage.Name, "sort_order": stage.SortOrder, "tasks": tasks,
			"blocking": stage.Blocking, "start_after": stage.StartAfter,
		})
	}
	return map[string]any{
		"id": p.ID, "project_type": p.ProjectType, "version": p.Version,
		"status": p.Status, "gate_policy": rawJSON(p.GatePolicy), "stages": stages,
	}
}

func eventView(e store.Event) map[string]any {
	return map[string]any{
		"id": e.ID, "type": e.Type, "aggregate_type": e.AggregateType,
		"aggregate_id": e.AggregateID, "project_id": e.ProjectID,
		"actor_type": e.ActorType, "actor_id": e.ActorID,
		"payload": rawJSON(e.Payload), "occurred_at": e.OccurredAt,
		"processed_at": e.ProcessedAt, "attempts": e.Attempts, "last_error": e.LastError,
	}
}

// decisionView 提议 / 决议的展示结构。
// 跨阶段下发提议里的负责人是创建时的快照，这里按当前执行配置与人员重新解析，
// 保证“提议上显示的负责人”就是批准后实际下发的人；原始快照仍留在 payload 里可审计。
func (a *API) decisionView(ctx context.Context, d store.Decision) map[string]any {
	reason := d.Reason
	currentOwner := ""
	if d.Status == "提议" && d.ProjectID != "" &&
		(d.Action == "task.cross_stage_issue" || d.Action == "task.early_start") {
		if live, name, err := a.store.CurrentProposalOwner(ctx, d.ProjectID, d.Payload); err == nil && live != "" {
			reason = live
			currentOwner = name
		}
	}
	view := map[string]any{
		"id": d.ID, "agent_id": d.AgentID, "agent_name": d.AgentName,
		"event_id": d.EventID, "project_id": d.ProjectID, "project_name": d.ProjectName,
		"action": d.Action, "target_type": d.TargetType, "target_id": d.TargetID,
		"title": d.Title, "reason": reason, "evidence": rawJSON(d.Evidence),
		"payload": rawJSON(d.Payload), "status": d.Status, "risk_level": d.RiskLevel,
		"proposed_at": d.ProposedAt, "decided_by": d.DecidedBy,
		"decided_at": d.DecidedAt, "executed_at": d.ExecutedAt, "error": d.Error,
	}
	if currentOwner != "" {
		view["current_owner_name"] = currentOwner
	}
	return view
}

func (a *API) decisionViews(ctx context.Context, items []store.Decision) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, a.decisionView(ctx, item))
	}
	return out
}

// rawJSON 把数据库里的 jsonb 原样带回前端；不合法时给空对象。
func rawJSON(raw []byte) json.RawMessage {
	if len(raw) == 0 || !json.Valid(raw) {
		return json.RawMessage("{}")
	}
	return json.RawMessage(raw)
}
