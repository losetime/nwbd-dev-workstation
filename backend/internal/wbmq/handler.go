package wbmq

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// InboundStore 是入站消息落库接口（生产实现为 *store.Store）。
type InboundStore interface {
	HandleProcurementPriceCompareEvent(ctx context.Context, in store.ProcurementPriceCompareEvent) (bool, error)
	HandleQualityReviewRejectedEvent(ctx context.Context, in store.QualityReviewRejectedEvent) (bool, error)
}

// InboundHandler 处理研发队列收到的跨工作台事件。
type InboundHandler struct {
	Store InboundStore
	Log   *slog.Logger
}

// NewInboundHandler 构造入站处理器。
func NewInboundHandler(st InboundStore, log *slog.Logger) *InboundHandler {
	return &InboundHandler{Store: st, Log: log}
}

// Handle 按 eventType 分发；永久无效消息返回 PermanentError，其余错误按瞬时错误重试。
func (h *InboundHandler) Handle(ctx context.Context, env Envelope) error {
	if err := ValidateEnvelope(env); err != nil {
		return Permanent("消息校验失败：" + err.Error())
	}
	switch env.EventType {
	case EventProcurementPriceCompareCompleted:
		projectCode := strings.TrimSpace(env.Data.ProjectCode)
		fileURL := strings.TrimSpace(env.Data.FileURL)
		if fileURL == "" {
			return Permanent("消息校验失败：procurement.price_compare.completed 缺少 data.fileUrl")
		}
		title := strings.TrimSpace(env.Title)
		if title == "" {
			title = "比价完成，请确认"
		}
		duplicate, err := h.Store.HandleProcurementPriceCompareEvent(ctx, store.ProcurementPriceCompareEvent{
			EventKey:    strings.TrimSpace(env.EventKey),
			MessageID:   strings.TrimSpace(env.MessageID),
			ProjectCode: projectCode,
			Title:       title,
			Content:     strings.TrimSpace(env.Content),
			FileURL:     fileURL,
		})
		if err != nil {
			return mapInboundStoreError(err)
		}
		if h.Log != nil {
			h.Log.Info("处理采购比价完成消息",
				"event_key", env.EventKey, "project", projectCode, "duplicate", duplicate)
		}
		return nil

	case EventQualityReviewRejected:
		projectCode := strings.TrimSpace(env.Data.ProjectCode)
		title := strings.TrimSpace(env.Title)
		if title == "" {
			title = "质量审查不通过，请确认"
		}
		duplicate, err := h.Store.HandleQualityReviewRejectedEvent(ctx, store.QualityReviewRejectedEvent{
			EventKey:    strings.TrimSpace(env.EventKey),
			MessageID:   strings.TrimSpace(env.MessageID),
			ProjectCode: projectCode,
			Title:       title,
			Content:     strings.TrimSpace(env.Content),
		})
		if err != nil {
			return mapInboundStoreError(err)
		}
		if h.Log != nil {
			h.Log.Info("处理质量审查不通过消息",
				"event_key", env.EventKey, "project", projectCode, "duplicate", duplicate)
		}
		return nil

	default:
		return Permanent("未知的 eventType：" + env.EventType)
	}
}

func mapInboundStoreError(err error) error {
	switch {
	case errors.Is(err, store.ErrInboundProjectNotFound),
		errors.Is(err, store.ErrInboundTT34NotFound),
		errors.Is(err, store.ErrInboundTT34Ambiguous),
		errors.Is(err, store.ErrInboundOwnerMissing),
		errors.Is(err, store.ErrInboundManagerMissing):
		return Permanent(err.Error())
	default:
		return err
	}
}
