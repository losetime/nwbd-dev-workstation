package api

import (
	"net/http"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// switchUserEnabled 是否开启页头的「切换用户」。
func (a *API) switchUserEnabled() bool { return a.cfg.ActAsEnabled }

// GET /api/switch-user/people 可切换的真实员工（只含钉钉通讯录同步的账号）。
func (a *API) switchUserPeople(w http.ResponseWriter, r *http.Request) {
	if !a.switchUserEnabled() {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	if _, ok := a.requireUser(w, r); !ok {
		return
	}
	people, err := a.store.ListPeople(r.Context(), store.PersonFilter{})
	if err != nil {
		a.fail(w, "读取人员失败", err)
		return
	}
	items := make([]map[string]any, 0, len(people))
	for i := range people {
		p := &people[i]
		if strings.TrimSpace(p.DingTalkUserID) == "" {
			continue
		}
		items = append(items, map[string]any{
			"id": p.ID, "name": p.Name, "job_type": p.JobType, "dept": p.Dept, "title": p.Title,
		})
	}
	writeOK(w, map[string]any{"items": items, "total": len(items)})
}

// POST /api/switch-user 把当前会话切换成指定员工（测试用）。
func (a *API) switchUser(w http.ResponseWriter, r *http.Request) {
	if !a.switchUserEnabled() {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	if _, ok := a.requireUser(w, r); !ok {
		return
	}
	var payload struct {
		UserID string `json:"user_id"`
	}
	if err := decodeJSON(r, &payload); err != nil || payload.UserID == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "缺少 user_id", nil)
		return
	}

	user, token, err := a.auth.IssueForUser(r.Context(), payload.UserID)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "SWITCH_USER_FAILED", err.Error(), nil)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     tokenCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(a.auth.TokenTTL().Seconds()),
		HttpOnly: true,
		Secure:   a.cookieSecure(),
		SameSite: http.SameSiteLaxMode,
	})
	writeOK(w, map[string]any{"ok": true, "user": a.userView(user), "token": token})
}
