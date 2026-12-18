package wbmq

import (
	"context"
	"log/slog"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Consumer 从研发队列消费事件，手动 ack，断线自动重连。
type Consumer struct {
	Broker         *Broker
	Queue          string
	DLQQueue       string
	Handler        func(ctx context.Context, env Envelope) error
	GenericHandler func(ctx context.Context, msg GenericMessage) error
	Prefetch       int
	MaxAttempts    int
	RetryBase      time.Duration
	RetryMax       time.Duration
	ReconnectDelay time.Duration
	Log            *slog.Logger
}

func (c *Consumer) retryDelay(attempt int) time.Duration {
	base := c.RetryBase
	if base <= 0 {
		base = 2 * time.Second
	}
	maxDelay := c.RetryMax
	if maxDelay <= 0 {
		maxDelay = time.Minute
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

func waitContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		d = 3 * time.Second
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// Run 持续消费直到上下文取消；连接断开后按延迟自动重连。
func (c *Consumer) Run(ctx context.Context) {
	prefetch := c.Prefetch
	if prefetch <= 0 {
		prefetch = 3
	}
	reconnectDelay := c.ReconnectDelay
	if reconnectDelay <= 0 {
		reconnectDelay = 3 * time.Second
	}
	for ctx.Err() == nil {
		conn, ch, deliveries, err := c.Broker.ConsumeChannel(ctx, c.Queue, prefetch)
		if err != nil {
			if c.Log != nil {
				c.Log.Warn("连接 RabbitMQ 消费者失败，稍后重试", "queue", c.Queue, "error", err)
			}
			if !waitContext(ctx, reconnectDelay) {
				return
			}
			continue
		}
		if c.Log != nil {
			c.Log.Info("RabbitMQ 消费者已连接", "queue", c.Queue, "prefetch", prefetch)
		}
		c.consume(ctx, deliveries)
		_ = ch.Close()
		_ = conn.Close()
		if ctx.Err() != nil {
			return
		}
		if c.Log != nil {
			c.Log.Warn("RabbitMQ 消费连接已断开，准备重连", "queue", c.Queue)
		}
		if !waitContext(ctx, reconnectDelay) {
			return
		}
	}
}

func (c *Consumer) consume(ctx context.Context, deliveries <-chan amqp.Delivery) {
	for {
		select {
		case <-ctx.Done():
			return
		case d, ok := <-deliveries:
			if !ok {
				return
			}
			res := ProcessDelivery(ctx, d.Body, DeliveryOptions{
				Handler:        c.Handler,
				GenericHandler: c.GenericHandler,
				MaxAttempts:    c.MaxAttempts,
				RetryDelay:     c.retryDelay,
				PublishDLQ: func(pubCtx context.Context, letter DeadLetter) error {
					return c.Broker.PublishDeadLetter(pubCtx, c.DLQQueue, letter)
				},
				Now: time.Now,
			})
			if res.Ack {
				if err := d.Ack(false); err != nil {
					if c.Log != nil {
						c.Log.Warn("消息 ack 失败，将重连后由队列重投", "queue", c.Queue, "error", err)
					}
					return
				}
				if res.DeadLettered && c.Log != nil {
					c.Log.Warn("入站消息已转入死信队列", "queue", c.Queue, "dlq", c.DLQQueue,
						"reason", res.Reason, "attempts", res.Attempts)
				}
				continue
			}
			if err := d.Nack(false, res.Requeue); err != nil && c.Log != nil {
				c.Log.Warn("消息 nack 失败，将重连后由队列重投", "queue", c.Queue, "error", err)
			}
		}
	}
}
