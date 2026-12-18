package api

import (
	"net/http"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/store"
	"nwbd-dev-workstation/internal/wbmq"
)

// staffIDOfUser 取触发用户的跨工作台 staffId（优先钉钉 userId，缺失时退化为本地用户 ID）。
func staffIDOfUser(user *store.AuthUser) string {
	if user == nil {
		return ""
	}
	if id := strings.TrimSpace(user.DingTalkUserID); id != "" {
		return id
	}
	return strings.TrimSpace(user.ID)
}

func (a *API) archiveSource() string {
	if s := strings.TrimSpace(a.cfg.ArchiveSource); s != "" {
		return s
	}
	return wbmq.DefaultArchiveSource
}

// priceCompareResultOutbox 构造比价结果回传消息（研发 → 生产）的发件箱记录。
func (a *API) priceCompareResultOutbox(
	notice *store.InboundNotice, project *store.Project,
	decision, note string, user *store.AuthUser, now time.Time,
) (*store.OutboxInsert, error) {
	env := wbmq.BuildPriceCompareResult(wbmq.PriceCompareResultInput{
		EventKey:      notice.ExternalEventID,
		ProjectCode:   project.Code,
		ProjectName:   project.Name,
		Decision:      decision,
		Note:          note,
		Source:        a.archiveSource(),
		SenderStaffID: staffIDOfUser(user),
		Now:           now,
	})
	raw, err := env.Marshal()
	if err != nil {
		return nil, err
	}
	return &store.OutboxInsert{
		EventKey:    env.EventKey,
		EventType:   env.EventType,
		TargetQueue: wbmq.QueueOrDefault(a.cfg.MQQueueProduction, wbmq.DefaultQueueProduction),
		Payload:     raw,
	}, nil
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

	var outbox *store.OutboxInsert
	var taskEvent *store.TaskEventInput
	if notice.Kind == "price_compare" {
		project, err := a.store.GetProject(r.Context(), notice.ProjectID)
		if err != nil {
			a.fail(w, "读取项目失败", err)
			return
		}
		if project == nil {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
			return
		}
		outbox, err = a.priceCompareResultOutbox(notice, project, wbmq.DecisionAgree, "", user, time.Now())
		if err != nil {
			a.fail(w, "生成比价结果消息失败", err)
			return
		}
		if notice.TaskID != "" {
			taskEvent = &store.TaskEventInput{
				TaskID: notice.TaskID, Type: "inbound_notice",
				Message: "采购比价通知已确认通过，已回传生产部：已同意",
				ActorID: user.ID, ActorName: user.Name, Level: "info",
			}
		}
	}
	decided, err := a.store.DecideInboundNoticeWithOutbox(
		r.Context(), id, user.ID, "已确认", "", outbox, taskEvent)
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

	project, err := a.store.GetProject(r.Context(), notice.ProjectID)
	if err != nil {
		a.fail(w, "读取项目失败", err)
		return
	}
	if project == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
		return
	}
	outbox, err := a.priceCompareResultOutbox(notice, project, wbmq.DecisionOpinion, reason, user, time.Now())
	if err != nil {
		a.fail(w, "生成比价结果消息失败", err)
		return
	}
	var taskEvent *store.TaskEventInput
	if notice.TaskID != "" {
		taskEvent = &store.TaskEventInput{
			TaskID: notice.TaskID, Type: "inbound_notice",
			Message: "采购比价通知已拒绝，原因：" + reason + "，已回传生产部：已反馈意见",
			ActorID: user.ID, ActorName: user.Name, Level: "warning",
		}
	}
	decided, err := a.store.DecideInboundNoticeWithOutbox(
		r.Context(), id, user.ID, "已拒绝", reason, outbox, taskEvent)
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
	writeOK(w, map[string]any{"ok": true, "status": decided.Status, "decided_at": decided.DecidedAt})
}
