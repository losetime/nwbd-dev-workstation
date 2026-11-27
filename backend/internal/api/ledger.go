package api

import (
	"net/http"
	"strconv"
)

// GET /api/admin/ledger 台账：按项目汇总的历史时间线。
func (a *API) listLedger(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requirePerm(w, r, "sysadmin"); !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	rows, err := a.store.ListLedger(r.Context(), r.URL.Query().Get("project_id"), limit)
	if err != nil {
		a.fail(w, "读取台账失败", err)
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		items = append(items, map[string]any{
			"id": row.ID, "project_id": row.ProjectID, "project_name": row.ProjectName,
			"kind": row.Kind, "title": row.Title, "detail": row.Detail,
			"actor": row.Actor, "at": row.At, "level": row.Level, "status": row.Status,
		})
	}
	writeOK(w, map[string]any{"items": items})
}
