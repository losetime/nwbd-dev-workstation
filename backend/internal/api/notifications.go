package api

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// GET /api/notifications 当前用户的站内通知与未读数。
func (a *API) listNotifications(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	limit := intParam(r, "limit", 30, 1, 100)
	items, err := a.store.ListNotifications(r.Context(), user.ID, limit)
	if err != nil {
		a.fail(w, "读取通知失败", err)
		return
	}
	unread, err := a.store.UnreadNotificationCount(r.Context(), user.ID)
	if err != nil {
		a.fail(w, "读取未读通知失败", err)
		return
	}
	out := make([]map[string]any, 0, len(items))
	for _, n := range items {
		out = append(out, map[string]any{
			"id": n.ID, "kind": n.Kind, "title": n.Title, "body": n.Body,
			"link": n.Link, "read_at": n.ReadAt, "created_at": n.CreatedAt,
		})
	}
	writeOK(w, map[string]any{"items": out, "unread": unread})
}

// PATCH /api/notifications/{id}/read 标记一条已读。
func (a *API) markNotificationRead(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	if err := a.store.MarkNotificationRead(r.Context(), user.ID, r.PathValue("id")); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "通知不存在", nil)
			return
		}
		a.fail(w, "更新通知失败", err)
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

// POST /api/notifications/read-all 全部标记已读。
func (a *API) markAllNotificationsRead(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	count, err := a.store.MarkAllNotificationsRead(r.Context(), user.ID)
	if err != nil {
		a.fail(w, "更新通知失败", err)
		return
	}
	writeOK(w, map[string]any{"ok": true, "updated": count})
}
