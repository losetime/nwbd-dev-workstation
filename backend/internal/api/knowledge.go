package api

import (
	"net/http"
	"strings"
)

// GET /api/admin/knowledge?project_id=&q= 项目知识库资料与检索测试。
func (a *API) listProjectKnowledge(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
	if projectID == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "缺少 project_id", nil)
		return
	}
	docs, err := a.store.ListKnowledgeDocs(r.Context(), projectID, 80)
	if err != nil {
		a.fail(w, "读取知识库失败", err)
		return
	}
	docItems := make([]map[string]any, 0, len(docs))
	for _, d := range docs {
		docItems = append(docItems, map[string]any{
			"id": d.ID, "project_id": d.ProjectID, "source_type": d.SourceType,
			"source_id": d.SourceID, "title": d.Title, "chunks": d.Chunks,
			"metadata": rawJSON(d.Metadata), "created_at": d.CreatedAt, "updated_at": d.UpdatedAt,
		})
	}
	hits := make([]map[string]any, 0)
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		items, err := a.store.SearchKnowledge(r.Context(), projectID, q, 10)
		if err != nil {
			a.fail(w, "检索知识库失败", err)
			return
		}
		for i, hit := range items {
			hits = append(hits, map[string]any{
				"ref": "K" + itoa(i+1), "doc_id": hit.DocID, "title": hit.Title,
				"source_type": hit.SourceType, "source_id": hit.SourceID,
				"content": hit.Content, "score": hit.Score, "updated_at": hit.UpdatedAt,
			})
		}
	}
	writeOK(w, map[string]any{"docs": docItems, "hits": hits})
}

// GET /api/admin/eval/summary 质量与成本看板。
func (a *API) getEvalSummary(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	sum, err := a.store.GetEvalSummary(r.Context())
	if err != nil {
		a.fail(w, "读取评测数据失败", err)
		return
	}
	evalTotal, evalPassed, err := a.store.GetEvalCaseStats(r.Context())
	if err != nil {
		a.fail(w, "读取评测用例统计失败", err)
		return
	}
	writeOK(w, map[string]any{
		"review_total": sum.ReviewTotal, "review_passed": sum.ReviewPassed, "review_rework": sum.ReviewRework,
		"review_pass_rate":   percent(sum.ReviewPassed, sum.ReviewTotal),
		"review_rework_rate": percent(sum.ReviewRework, sum.ReviewTotal),
		"run_total":          sum.RunTotal, "run_success": sum.RunSuccess, "run_failed": sum.RunFailed,
		"run_success_rate": percent(sum.RunSuccess, sum.RunTotal),
		"tokens":           sum.Tokens, "cost_usd": sum.CostUSD,
		"gate_total": sum.GateTotal, "gate_passed": sum.GatePassed,
		"gate_pass_rate": percent(sum.GatePassed, sum.GateTotal),
		"decision_total": sum.DecisionTotal, "decision_auto": sum.DecisionAuto,
		"auto_decision_rate": percent(sum.DecisionAuto, sum.DecisionTotal),
		"task_done":          sum.TaskDone, "task_on_time": sum.TaskOnTime,
		"task_on_time_rate": percent(sum.TaskOnTime, sum.TaskDone),
		"eval_total":        evalTotal, "eval_passed": evalPassed,
		"eval_pass_rate": percent(evalPassed, evalTotal),
	})
}

func percent(part, total int) int {
	if total <= 0 {
		return 0
	}
	return int(float64(part)/float64(total)*100 + 0.5)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := make([]byte, 0, 6)
	for n > 0 {
		digits = append(digits, byte('0'+n%10))
		n /= 10
	}
	for i, j := 0, len(digits)-1; i < j; i, j = i+1, j-1 {
		digits[i], digits[j] = digits[j], digits[i]
	}
	return string(digits)
}
