package api

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

type inboundBaseRequest struct {
	AppID     string `json:"appId"`
	AppSecret string `json:"appSecret"`
	EventID   string `json:"eventId"`
	ProjectCode string `json:"projectCode"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	OccurredAt string `json:"occurredAt"`
}

type procurementPriceCompareRequest struct {
	inboundBaseRequest
	FileURL string `json:"fileUrl"`
}

func (a *API) receiveProcurementPriceCompare(w http.ResponseWriter, r *http.Request) {
	if a.cfg.ProcurementNotifyAppID == "" || a.cfg.ProcurementNotifyAppSecret == "" {
		writeError(w, http.StatusServiceUnavailable, "NOT_CONFIGURED", "采购比价入站接口未配置凭据", nil)
		return
	}
	var req procurementPriceCompareRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "请求体不是合法 JSON", nil)
		return
	}
	if !secureMatch(req.AppID, a.cfg.ProcurementNotifyAppID) || !secureMatch(req.AppSecret, a.cfg.ProcurementNotifyAppSecret) {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "应用凭据无效", nil)
		return
	}
	req.EventID = strings.TrimSpace(req.EventID)
	req.ProjectCode = strings.TrimSpace(req.ProjectCode)
	req.FileURL = strings.TrimSpace(req.FileURL)
	req.Title = strings.TrimSpace(req.Title)
	req.Content = strings.TrimSpace(req.Content)
	if req.EventID == "" || req.ProjectCode == "" || req.FileURL == "" {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "eventId、projectCode、fileUrl 为必填", nil)
		return
	}

	project, err := a.store.GetProjectByCode(r.Context(), req.ProjectCode)
	if err != nil {
		a.fail(w, "查询项目失败", err)
		return
	}
	if project == nil {
		writeError(w, http.StatusBadRequest, "PROJECT_NOT_FOUND", "未找到对应项目："+req.ProjectCode, nil)
		return
	}
	task, err := a.store.FindActiveTT34Task(r.Context(), project.ID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "TASK_NOT_FOUND", err.Error(), nil)
		return
	}
	if task == nil {
		writeError(w, http.StatusBadRequest, "TASK_NOT_FOUND", "项目下未找到可用的 TT34 采购任务", nil)
		return
	}
	if strings.TrimSpace(task.OwnerID) == "" {
		writeError(w, http.StatusBadRequest, "OWNER_NOT_FOUND", "TT34 采购任务未设置负责人", nil)
		return
	}

	title := req.Title
	if title == "" {
		title = "比价完成，请确认"
	}
	notice, duplicate, err := a.store.CreateInboundNotice(r.Context(), store.InboundNoticeInput{
		Source:          "procurement",
		Kind:            "price_compare",
		ExternalEventID: req.EventID,
		ProjectID:       project.ID,
		TaskID:          task.ID,
		TargetUserID:    task.OwnerID,
		Title:           title,
		Content:         req.Content,
		FileURL:         req.FileURL,
	})
	if err != nil {
		a.fail(w, "创建比价通知失败", err)
		return
	}
	if !duplicate {
		_ = a.store.AddTaskEvent(r.Context(), task.ID, "inbound_notice",
			"收到采购比价通知，待负责人确认："+title, "", "采购部", "info", task.AttemptCount)
	}

	writeOK(w, map[string]any{
		"eventId":     req.EventID,
		"duplicate":   duplicate,
		"noticeId":    notice.ID,
		"projectId":   project.ID,
		"projectCode": project.Code,
		"taskId":      task.ID,
		"ownerUserId": task.OwnerID,
	})
}

func (a *API) receiveQualityReviewRejected(w http.ResponseWriter, r *http.Request) {
	if a.cfg.QualityInboundAppID == "" || a.cfg.QualityInboundAppSecret == "" {
		writeError(w, http.StatusServiceUnavailable, "NOT_CONFIGURED", "质量审查入站接口未配置凭据", nil)
		return
	}
	var req inboundBaseRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "请求体不是合法 JSON", nil)
		return
	}
	if !secureMatch(req.AppID, a.cfg.QualityInboundAppID) || !secureMatch(req.AppSecret, a.cfg.QualityInboundAppSecret) {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "应用凭据无效", nil)
		return
	}
	req.EventID = strings.TrimSpace(req.EventID)
	req.ProjectCode = strings.TrimSpace(req.ProjectCode)
	req.Title = strings.TrimSpace(req.Title)
	req.Content = strings.TrimSpace(req.Content)
	if req.EventID == "" || req.ProjectCode == "" {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "eventId、projectCode 为必填", nil)
		return
	}

	project, err := a.store.GetProjectByCode(r.Context(), req.ProjectCode)
	if err != nil {
		a.fail(w, "查询项目失败", err)
		return
	}
	if project == nil {
		writeError(w, http.StatusBadRequest, "PROJECT_NOT_FOUND", "未找到对应项目："+req.ProjectCode, nil)
		return
	}
	managerIDs, err := a.store.ProjectManagerIDs(r.Context(), project.ID)
	if err != nil {
		a.fail(w, "查询项目经理失败", err)
		return
	}
	if len(managerIDs) == 0 {
		writeError(w, http.StatusBadRequest, "MANAGER_NOT_FOUND", "项目未设置项目经理", nil)
		return
	}
	targetUserID := managerIDs[0]

	title := req.Title
	if title == "" {
		title = "质量审查不通过，请确认"
	}
	notice, duplicate, err := a.store.CreateInboundNotice(r.Context(), store.InboundNoticeInput{
		Source:          "quality",
		Kind:            "quality_review_reject",
		ExternalEventID: req.EventID,
		ProjectID:       project.ID,
		TargetUserID:    targetUserID,
		Title:           title,
		Content:         req.Content,
	})
	if err != nil {
		a.fail(w, "创建质量审查通知失败", err)
		return
	}
	_ = duplicate

	writeOK(w, map[string]any{
		"eventId":       req.EventID,
		"duplicate":     duplicate,
		"noticeId":      notice.ID,
		"projectId":     project.ID,
		"projectCode":   project.Code,
		"managerUserId": targetUserID,
	})
}

func (a *API) confirmInboundNotice(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	notice, err := a.store.GetInboundNotice(r.Context(), id)
	if err != nil {
		a.fail(w, "读取入站事项失败", err)
		return
	}
	if notice == nil || notice.TargetUserID != user.ID {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "待办不存在", nil)
		return
	}
	if notice.Status != "待处理" {
		writeOK(w, map[string]any{"ok": true, "status": notice.Status})
		return
	}
	decided, err := a.store.DecideInboundNotice(r.Context(), id, user.ID, "已确认", "")
	if err != nil {
		a.fail(w, "确认失败", err)
		return
	}
	if decided == nil {
		// 并发/重复点击
		current, _ := a.store.GetInboundNotice(r.Context(), id)
		status := "已确认"
		if current != nil {
			status = current.Status
		}
		writeOK(w, map[string]any{"ok": true, "status": status})
		return
	}
	if notice.Kind == "price_compare" && notice.TaskID != "" {
		_ = a.store.AddTaskEvent(r.Context(), notice.TaskID, "inbound_notice",
			"采购比价通知已确认通过", user.ID, user.Name, "info", 0)
	}
	writeOK(w, map[string]any{"ok": true, "status": decided.Status, "decided_at": decided.DecidedAt})
}

func (a *API) rejectInboundNotice(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "请求体不是合法 JSON", nil)
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "请填写拒绝原因", nil)
		return
	}

	id := r.PathValue("id")
	notice, err := a.store.GetInboundNotice(r.Context(), id)
	if err != nil {
		a.fail(w, "读取入站事项失败", err)
		return
	}
	if notice == nil || notice.TargetUserID != user.ID {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "待办不存在", nil)
		return
	}
	if notice.Kind != "price_compare" {
		writeError(w, http.StatusBadRequest, "NOT_ALLOWED", "该事项不支持拒绝", nil)
		return
	}
	if notice.Status != "待处理" {
		writeOK(w, map[string]any{"ok": true, "status": notice.Status})
		return
	}
	decided, err := a.store.DecideInboundNotice(r.Context(), id, user.ID, "已拒绝", reason)
	if err != nil {
		a.fail(w, "拒绝失败", err)
		return
	}
	if decided == nil {
		current, _ := a.store.GetInboundNotice(r.Context(), id)
		status := "已拒绝"
		if current != nil {
			status = current.Status
		}
		writeOK(w, map[string]any{"ok": true, "status": status})
		return
	}
	if notice.TaskID != "" {
		_ = a.store.AddTaskEvent(r.Context(), notice.TaskID, "inbound_notice",
			"采购比价通知已拒绝，原因："+reason, user.ID, user.Name, "warning", 0)
	}
	writeOK(w, map[string]any{"ok": true, "status": decided.Status, "decided_at": decided.DecidedAt})
}

func secureMatch(got, want string) bool {
	g, w := []byte(got), []byte(want)
	if len(g) != len(w) {
		return false
	}
	return subtle.ConstantTimeCompare(g, w) == 1
}
