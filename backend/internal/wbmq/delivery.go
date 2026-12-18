package wbmq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// PermanentError 表示消息本身永久无效（格式/业务校验失败），不应重试，直接进死信队列。
type PermanentError struct {
	Reason string
}

func (e *PermanentError) Error() string { return e.Reason }

// Permanent 构造永久错误。
func Permanent(reason string) error {
	return &PermanentError{Reason: reason}
}

// DeliveryResult 是一次投递处理的最终动作。
type DeliveryResult struct {
	Ack          bool
	Requeue      bool
	Attempts     int
	DeadLettered bool
	Reason       string
}

// DeliveryOptions 描述一次消息处理的处理器、死信发布方式与重试策略。
type DeliveryOptions struct {
	Handler     func(ctx context.Context, env Envelope) error
	PublishDLQ  func(ctx context.Context, letter DeadLetter) error
	MaxAttempts int
	RetryDelay  func(attempt int) time.Duration
	Sleep       func(ctx context.Context, d time.Duration) error
	Now         func() time.Time
}

func defaultConsumerRetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := 2 * time.Second
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay >= time.Minute {
			return time.Minute
		}
	}
	return delay
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (o DeliveryOptions) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

func (o DeliveryOptions) publishDeadLetter(ctx context.Context, letter DeadLetter) error {
	if o.PublishDLQ == nil {
		return errors.New("未配置死信发布器")
	}
	return o.PublishDLQ(ctx, letter)
}

// ProcessDelivery 处理一条原始消息体：成功 ack；永久错误/重试耗尽的瞬时错误进入 DLQ 后 ack；
// 瞬时错误按退避重试且不热循环；关闭信号或死信发布失败时返回 requeue，避免消息丢失。
func ProcessDelivery(ctx context.Context, raw []byte, opts DeliveryOptions) DeliveryResult {
	maxAttempts := opts.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	retryDelay := opts.RetryDelay
	if retryDelay == nil {
		retryDelay = defaultConsumerRetryDelay
	}
	sleep := opts.Sleep
	if sleep == nil {
		sleep = sleepWithContext
	}

	env, err := ParseEnvelope(raw)
	if err != nil {
		letter := DeadLetter{
			FailedAt: FormatISO(opts.now()),
			Reason:   "消息不是合法 JSON：" + err.Error(),
			Category: "malformed",
			Attempts: 1,
			RawBody:  string(raw),
		}
		if pubErr := opts.publishDeadLetter(ctx, letter); pubErr != nil {
			return DeliveryResult{
				Requeue: true, Attempts: 1,
				Reason: "死信发布失败：" + pubErr.Error(),
			}
		}
		return DeliveryResult{Ack: true, Attempts: 1, DeadLettered: true, Reason: letter.Reason}
	}

	dlq := func(category, reason string, attempts int) DeliveryResult {
		letter := DeadLetter{
			FailedAt:  FormatISO(opts.now()),
			Reason:    reason,
			Category:  category,
			Attempts:  attempts,
			EventType: env.EventType,
			EventKey:  env.EventKey,
			MessageID: env.MessageID,
			Original:  json.RawMessage(raw),
		}
		if pubErr := opts.publishDeadLetter(ctx, letter); pubErr != nil {
			return DeliveryResult{
				Requeue: true, Attempts: attempts,
				Reason: "死信发布失败：" + pubErr.Error(),
			}
		}
		return DeliveryResult{Ack: true, Attempts: attempts, DeadLettered: true, Reason: reason}
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := opts.Handler(ctx, env); err == nil {
			return DeliveryResult{Ack: true, Attempts: attempt}
		} else {
			var permanent *PermanentError
			if errors.As(err, &permanent) {
				return dlq("permanent", err.Error(), attempt)
			}
			if ctx.Err() != nil {
				return DeliveryResult{Requeue: true, Attempts: attempt, Reason: "服务停止：" + err.Error()}
			}
			if attempt >= maxAttempts {
				return dlq("transient", fmt.Sprintf("重试 %d 次仍失败：%v", attempt, err), attempt)
			}
		}
		delay := retryDelay(attempt)
		if sleepErr := sleep(ctx, delay); sleepErr != nil {
			return DeliveryResult{Requeue: true, Attempts: attempt, Reason: "服务停止，等待重试时中断"}
		}
	}
	return DeliveryResult{Requeue: true, Reason: "未预期状态"}
}
