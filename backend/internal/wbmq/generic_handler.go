package wbmq

import (
	"context"
	"log/slog"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// GenericInboundStore 是通用工作台消息落库接口（生产实现为 *store.Store）。
type GenericInboundStore interface {
	HandleWorkbenchGenericMessage(ctx context.Context, msg store.WorkbenchGenericMessage) (int, error)
}

// GenericHandler 独立处理通用工作台间消息，不复用固定契约的 Envelope 校验与分发。
type GenericHandler struct {
	Store GenericInboundStore
	Log   *slog.Logger
}

// NewGenericHandler 构造通用工作台消息处理器。
func NewGenericHandler(st GenericInboundStore, log *slog.Logger) *GenericHandler {
	return &GenericHandler{Store: st, Log: log}
}

// Handle 校验通用消息、过滤研发收件人后落库并投递站内通知。
// 永久无效消息返回 PermanentError；数据库等瞬时错误原样返回交由投递层重试。
func (h *GenericHandler) Handle(ctx context.Context, msg GenericMessage) error {
	if err := ValidateGenericMessage(msg); err != nil {
		return Permanent("通用消息校验失败：" + err.Error())
	}
	if h.Store == nil {
		return Permanent("未配置通用消息存储")
	}

	senderWorkbench := strings.TrimSpace(msg.SenderWorkbench)
	if !strings.EqualFold(senderWorkbench, SenderQualityWorkbench) &&
		!strings.EqualFold(senderWorkbench, SenderQualityLegacy) && h.Log != nil {
		h.Log.Warn("收到非预期发送方工作台的通用工作台消息，继续处理",
			"message_id", strings.TrimSpace(msg.MessageID), "sender_workbench", senderWorkbench)
	}

	recipients := FilterRDRecipients(msg.Recipients)
	if len(recipients) == 0 {
		if h.Log != nil {
			h.Log.Info("通用工作台消息无研发部收件人，跳过",
				"message_id", strings.TrimSpace(msg.MessageID),
				"sender_workbench", senderWorkbench,
				"sender_name", strings.TrimSpace(msg.SenderName),
				"title", strings.TrimSpace(msg.Title),
				"skipped", len(msg.Recipients))
		}
		return nil
	}

	storeRecipients := make([]store.WorkbenchGenericRecipient, 0, len(recipients))
	for _, r := range recipients {
		storeRecipients = append(storeRecipients, store.WorkbenchGenericRecipient{
			StaffID:   r.StaffID,
			Name:      strings.TrimSpace(r.Name),
			DeptID:    strings.TrimSpace(r.DeptID),
			Workbench: r.Workbench,
		})
	}
	inserted, err := h.Store.HandleWorkbenchGenericMessage(ctx, store.WorkbenchGenericMessage{
		MessageID:       strings.TrimSpace(msg.MessageID),
		EventKey:        strings.TrimSpace(msg.EventKey),
		SenderWorkbench: senderWorkbench,
		SenderName:      strings.TrimSpace(msg.SenderName),
		SenderStaffID:   strings.TrimSpace(msg.SenderStaffID),
		Title:           strings.TrimSpace(msg.Title),
		Content:         msg.Content,
		Link:            strings.TrimSpace(msg.Link),
		SentAt:          ParseGenericSentAt(msg.CreatedAt),
		Recipients:      storeRecipients,
	})
	if err != nil {
		return err
	}
	if h.Log != nil {
		skipped := len(msg.Recipients) - inserted
		if skipped < 0 {
			skipped = 0
		}
		h.Log.Info("处理通用工作台消息",
			"message_id", strings.TrimSpace(msg.MessageID),
			"sender_workbench", senderWorkbench,
			"sender_name", strings.TrimSpace(msg.SenderName),
			"title", strings.TrimSpace(msg.Title),
			"inserted", inserted,
			"skipped", skipped)
	}
	return nil
}
