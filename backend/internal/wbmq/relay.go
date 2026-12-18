package wbmq

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"nwbd-dev-workstation/internal/store"
)

// OutboxRepo 是中继依赖的发件箱存储接口（便于单测替换）。
type OutboxRepo interface {
	ClaimOutboxBatch(ctx context.Context, limit int, lease time.Duration) ([]store.OutboxMessage, error)
	MarkOutboxSent(ctx context.Context, id string) error
	MarkOutboxFailed(ctx context.Context, id, errText string, maxAttempts int, retryDelay time.Duration) error
}

// Publisher 是发送一条标准消息的接口（生产实现为 Broker）。
type Publisher interface {
	Publish(ctx context.Context, routingKey string, env Envelope, body []byte) error
}

// Relay 负责认领发件箱消息、发布到 RabbitMQ 并更新状态。
type Relay struct {
	Repo           OutboxRepo
	Publisher      Publisher
	Log            *slog.Logger
	BatchSize      int
	Lease          time.Duration
	MaxAttempts    int
	RetryBase      time.Duration
	RetryMax       time.Duration
	PublishTimeout time.Duration
}

func (r *Relay) maxAttempts() int {
	if r.MaxAttempts <= 0 {
		return 10
	}
	return r.MaxAttempts
}

func (r *Relay) retryDelay(attempt int) time.Duration {
	base := r.RetryBase
	if base <= 0 {
		base = 5 * time.Second
	}
	maxDelay := r.RetryMax
	if maxDelay <= 0 {
		maxDelay = 5 * time.Minute
	}
	if attempt < 1 {
		attempt = 1
	}
	delay := base
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay >= maxDelay {
			return maxDelay
		}
	}
	if delay > maxDelay {
		return maxDelay
	}
	return delay
}

// ProcessOnce 认领一批到期消息并逐条发布，返回成功发布条数。
func (r *Relay) ProcessOnce(ctx context.Context) (int, error) {
	batch := r.BatchSize
	if batch <= 0 {
		batch = 20
	}
	lease := r.Lease
	if lease <= 0 {
		lease = 2 * time.Minute
	}
	rows, err := r.Repo.ClaimOutboxBatch(ctx, batch, lease)
	if err != nil {
		return 0, err
	}
	publishTimeout := r.PublishTimeout
	if publishTimeout <= 0 {
		publishTimeout = 30 * time.Second
	}
	published := 0
	var firstMarkErr error
	for _, row := range rows {
		var env Envelope
		if err := json.Unmarshal(row.Payload, &env); err != nil {
			reason := "发件箱 payload 解析失败：" + err.Error()
			if markErr := r.Repo.MarkOutboxFailed(ctx, row.ID, reason, 1, 0); markErr != nil && firstMarkErr == nil {
				firstMarkErr = markErr
			}
			if r.Log != nil {
				r.Log.Error("发件箱消息无法解析，标记失败",
					"outbox", row.ID, "event_key", row.EventKey, "error", err)
			}
			continue
		}
		pubCtx, cancelPub := context.WithTimeout(ctx, publishTimeout)
		pubErr := r.Publisher.Publish(pubCtx, row.TargetQueue, env, row.Payload)
		cancelPub()
		if pubErr != nil {
			delay := r.retryDelay(row.Attempts + 1)
			if markErr := r.Repo.MarkOutboxFailed(ctx, row.ID, pubErr.Error(), r.maxAttempts(), delay); markErr != nil && firstMarkErr == nil {
				firstMarkErr = markErr
			}
			if r.Log != nil {
				r.Log.Warn("发件箱消息发布失败，稍后重试",
					"outbox", row.ID, "queue", row.TargetQueue,
					"event_key", row.EventKey, "attempt", row.Attempts+1, "error", pubErr)
			}
			continue
		}
		if err := r.Repo.MarkOutboxSent(ctx, row.ID); err != nil {
			if firstMarkErr == nil {
				firstMarkErr = err
			}
			if r.Log != nil {
				r.Log.Error("标记发件箱消息已发送失败（可能重复投递，由消费方幂等兜底）",
					"outbox", row.ID, "event_key", row.EventKey, "error", err)
			}
			continue
		}
		published++
		if r.Log != nil {
			r.Log.Info("发件箱消息已发布",
				"outbox", row.ID, "queue", row.TargetQueue, "event_type", row.EventType, "event_key", row.EventKey)
		}
	}
	return published, firstMarkErr
}
