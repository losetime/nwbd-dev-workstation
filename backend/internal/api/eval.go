package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"nwbd-dev-workstation/internal/store"
)

// GET /api/admin/eval/cases 回归用例列表（带最近一次结果）。
func (a *API) listEvalCases(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	cases, err := a.store.ListEvalCases(r.Context())
	if err != nil {
		a.fail(w, "读取评测用例失败", err)
		return
	}
	items := make([]map[string]any, 0, len(cases))
	for _, c := range cases {
		items = append(items, evalCaseView(c))
	}
	writeOK(w, map[string]any{"items": items})
}

// POST /api/admin/eval/cases 新建回归用例。
func (a *API) createEvalCase(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	in, ok := parseEvalCaseBody(w, r)
	if !ok {
		return
	}
	item, err := a.store.CreateEvalCase(r.Context(), in)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			writeError(w, http.StatusConflict, "NAME_EXISTS", "用例名称已存在", nil)
			return
		}
		a.fail(w, "保存评测用例失败", err)
		return
	}
	writeOK(w, evalCaseView(*item))
}

// PUT /api/admin/eval/cases/{id} 全量更新用例。
func (a *API) replaceEvalCase(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	in, ok := parseEvalCaseBody(w, r)
	if !ok {
		return
	}
	if err := a.store.UpdateEvalCase(r.Context(), r.PathValue("id"), in); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "用例不存在", nil)
			return
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			writeError(w, http.StatusConflict, "NAME_EXISTS", "用例名称已存在", nil)
			return
		}
		a.fail(w, "更新评测用例失败", err)
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

func parseEvalCaseBody(w http.ResponseWriter, r *http.Request) (store.EvalCaseInput, bool) {
	var body struct {
		Name         string          `json:"name"`
		Kind         string          `json:"kind"`
		Description  string          `json:"description"`
		Input        json.RawMessage `json:"input"`
		Expectations json.RawMessage `json:"expectations"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BODY", "请求格式错误", nil)
		return store.EvalCaseInput{}, false
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len([]rune(name)) > 120 {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_NAME", "用例名称必填且不超过 120 字", nil)
		return store.EvalCaseInput{}, false
	}
	if body.Kind != "weekly_report" && body.Kind != "review" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_KIND", "用例类型只能是 weekly_report 或 review", nil)
		return store.EvalCaseInput{}, false
	}
	input, valid := jsonObject(body.Input)
	if !valid {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_INPUT", "输入必须是 JSON 对象", nil)
		return store.EvalCaseInput{}, false
	}
	expectations, valid := jsonObject(body.Expectations)
	if !valid {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_EXPECTATIONS", "预期必须是 JSON 对象", nil)
		return store.EvalCaseInput{}, false
	}
	return store.EvalCaseInput{
		Name: name, Kind: body.Kind, Description: strings.TrimSpace(body.Description),
		Input: input, Expectations: expectations,
	}, true
}

// PATCH /api/admin/eval/cases/{id} 启用/停用用例。
func (a *API) updateEvalCase(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil || body.Enabled == nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BODY", "需要 enabled 字段", nil)
		return
	}
	if err := a.store.SetEvalCaseEnabled(r.Context(), r.PathValue("id"), *body.Enabled); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "用例不存在", nil)
			return
		}
		a.fail(w, "更新评测用例失败", err)
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

// DELETE /api/admin/eval/cases/{id} 删除用例。
func (a *API) deleteEvalCase(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	if err := a.store.DeleteEvalCase(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "用例不存在", nil)
			return
		}
		a.fail(w, "删除评测用例失败", err)
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

// POST /api/admin/eval/cases/{id}/run 把用例排入 runner 队列。
func (a *API) runEvalCase(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	id, err := a.store.QueueEvalRun(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "用例不存在", nil)
			return
		}
		writeError(w, http.StatusConflict, "EVAL_NOT_QUEUED", err.Error(), nil)
		return
	}
	writeOK(w, map[string]any{"id": id, "status": "待执行"})
}

// GET /api/admin/eval/runs 最近的用例执行记录。
func (a *API) listEvalRuns(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	caseID := strings.TrimSpace(r.URL.Query().Get("case_id"))
	limit := intParam(r, "limit", 20, 1, 100)
	runs, err := a.store.ListEvalRuns(r.Context(), caseID, limit)
	if err != nil {
		a.fail(w, "读取评测记录失败", err)
		return
	}
	items := make([]map[string]any, 0, len(runs))
	for _, run := range runs {
		items = append(items, evalRunView(run))
	}
	writeOK(w, map[string]any{"items": items})
}

// jsonObject 接受空值（按 {}）并校验是 JSON 对象。
func jsonObject(raw json.RawMessage) ([]byte, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return []byte("{}"), true
	}
	if !json.Valid([]byte(trimmed)) || !strings.HasPrefix(trimmed, "{") {
		return nil, false
	}
	return []byte(trimmed), true
}

func evalCaseView(c store.EvalCase) map[string]any {
	return map[string]any{
		"id": c.ID, "name": c.Name, "kind": c.Kind, "description": c.Description,
		"input": rawJSON(c.Input), "expectations": rawJSON(c.Expectations),
		"enabled": c.Enabled, "last_status": c.LastStatus, "last_score": c.LastScore,
		"last_run_at": c.LastRunAt, "created_at": c.CreatedAt, "updated_at": c.UpdatedAt,
	}
}

func evalRunView(run store.EvalRun) map[string]any {
	return map[string]any{
		"id": run.ID, "case_id": run.CaseID, "case_name": run.CaseName, "kind": run.Kind,
		"status": run.Status, "score": run.Score, "checks": rawJSON(run.Checks),
		"output": run.Output, "detail": run.Detail,
		"prompt_tokens": run.PromptTokens, "completion_tokens": run.CompletionTokens,
		"cost_usd": run.CostUSD, "created_at": run.CreatedAt,
		"started_at": run.StartedAt, "finished_at": run.FinishedAt,
	}
}
