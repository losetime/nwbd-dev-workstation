package wbmq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
)

// BrokerConfig 是 RabbitMQ 连接与队列配置。
type BrokerConfig struct {
	URL         string
	VHost       string
	User        string
	Password    string
	Queues      []string
	DialTimeout time.Duration
}

// Broker 管理 RabbitMQ 连接、队列声明与带确认/必达标志的发布。
type Broker struct {
	cfg BrokerConfig

	mu      sync.Mutex
	conn    *amqp.Connection
	ch      *amqp.Channel
	returns chan amqp.Return
}

// NewBroker 创建 Broker；连接在首次使用或 DeclareQueues 时建立。
func NewBroker(cfg BrokerConfig) *Broker {
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = 10 * time.Second
	}
	return &Broker{cfg: cfg}
}

func (b *Broker) amqpURI() (string, error) {
	raw := strings.TrimSpace(b.cfg.URL)
	if raw == "" {
		return "", errors.New("RabbitMQ 地址为空（NWBD_WS_MQ_URL）")
	}
	uri, err := amqp.ParseURI(raw)
	if err != nil {
		return "", fmt.Errorf("解析 RabbitMQ 地址失败：%w", err)
	}
	if v := strings.TrimSpace(b.cfg.User); v != "" {
		uri.Username = v
	}
	if v := strings.TrimSpace(b.cfg.Password); v != "" {
		uri.Password = v
	}
	if v := strings.TrimSpace(b.cfg.VHost); v != "" {
		uri.Vhost = v
	}
	return uri.String(), nil
}

func (b *Broker) dial(ctx context.Context) (*amqp.Connection, error) {
	uri, err := b.amqpURI()
	if err != nil {
		return nil, err
	}
	timeout := b.cfg.DialTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	conn, err := amqp.DialConfig(uri, amqp.Config{
		Heartbeat: 30 * time.Second,
		Locale:    "en_US",
		Dial: func(network, addr string) (net.Conn, error) {
			return (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, addr)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("连接 RabbitMQ 失败：%w", err)
	}
	return conn, nil
}

func (b *Broker) declareQueues(ch *amqp.Channel) error {
	seen := map[string]bool{}
	for _, raw := range b.cfg.Queues {
		queue := strings.TrimSpace(raw)
		if queue == "" || seen[queue] {
			continue
		}
		seen[queue] = true
		if _, err := ch.QueueDeclare(queue, true, false, false, false, nil); err != nil {
			return fmt.Errorf("声明队列 %s 失败：%w", queue, err)
		}
	}
	return nil
}

func (b *Broker) resetLocked() {
	if b.ch != nil && !b.ch.IsClosed() {
		_ = b.ch.Close()
	}
	if b.conn != nil && !b.conn.IsClosed() {
		_ = b.conn.Close()
	}
	b.ch = nil
	b.conn = nil
	b.returns = nil
}

func (b *Broker) ensureLocked(ctx context.Context) error {
	if b.conn != nil && !b.conn.IsClosed() && b.ch != nil && !b.ch.IsClosed() {
		return nil
	}
	b.resetLocked()
	conn, err := b.dial(ctx)
	if err != nil {
		return err
	}
	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return err
	}
	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return fmt.Errorf("开启发布确认失败：%w", err)
	}
	if err := b.declareQueues(ch); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return err
	}
	b.conn = conn
	b.ch = ch
	b.returns = ch.NotifyReturn(make(chan amqp.Return, 16))
	return nil
}

// DeclareQueues 连接 RabbitMQ 并幂等声明所有已知队列（durable=true）。
func (b *Broker) DeclareQueues(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ensureLocked(ctx)
}

// Close 关闭发布连接。
func (b *Broker) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.resetLocked()
	return nil
}

func (b *Broker) publishRaw(ctx context.Context, routingKey string, pub amqp.Publishing) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if err := b.ensureLocked(ctx); err != nil {
			lastErr = err
			if ctx.Err() != nil {
				break
			}
			continue
		}
		dc, err := b.ch.PublishWithDeferredConfirmWithContext(ctx, "", routingKey, true, false, pub)
		if err != nil {
			lastErr = err
			b.resetLocked()
			continue
		}
		confirmed, err := dc.WaitContext(ctx)
		if err != nil {
			b.resetLocked()
			return fmt.Errorf("等待发布确认失败：%w", err)
		}
		if !confirmed {
			b.resetLocked()
			return errors.New("RabbitMQ 发布被 nack")
		}
		select {
		case ret := <-b.returns:
			return fmt.Errorf("消息无法路由到队列 %s（replyCode=%d replyText=%s）",
				routingKey, ret.ReplyCode, ret.ReplyText)
		default:
		}
		return nil
	}
	if lastErr == nil {
		lastErr = errors.New("未知发布错误")
	}
	return fmt.Errorf("发布消息失败：%w", lastErr)
}

// Publish 实现 Publisher：发布到默认交换机，routing key 为目标队列名。
func (b *Broker) Publish(ctx context.Context, routingKey string, env Envelope, body []byte) error {
	if body == nil {
		var err error
		body, err = env.Marshal()
		if err != nil {
			return err
		}
	}
	var ts time.Time
	if env.CreatedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, env.CreatedAt); err == nil {
			ts = parsed
		}
	}
	if ts.IsZero() {
		ts = time.Now()
	}
	return b.publishRaw(ctx, routingKey, amqp.Publishing{
		ContentType:     "application/json",
		ContentEncoding: "UTF-8",
		DeliveryMode:    amqp.Persistent,
		Type:            "workbench.message",
		MessageId:       env.MessageID,
		Timestamp:       ts,
		Body:            body,
	})
}

// PublishDeadLetter 把失败消息包装体持久化投递到死信队列。
func (b *Broker) PublishDeadLetter(ctx context.Context, queue string, letter DeadLetter) error {
	body, err := json.Marshal(letter)
	if err != nil {
		return err
	}
	messageID := letter.MessageID
	if strings.TrimSpace(messageID) == "" {
		messageID = uuid.NewString()
	}
	return b.publishRaw(ctx, queue, amqp.Publishing{
		ContentType:     "application/json",
		ContentEncoding: "UTF-8",
		DeliveryMode:    amqp.Persistent,
		Type:            "workbench.deadletter",
		MessageId:       messageID,
		Timestamp:       time.Now(),
		Body:            body,
	})
}

// ConsumeChannel 为消费者建立独立连接并开启手动确认消费。
func (b *Broker) ConsumeChannel(ctx context.Context, queue string, prefetch int) (*amqp.Connection, *amqp.Channel, <-chan amqp.Delivery, error) {
	if prefetch <= 0 {
		prefetch = 3
	}
	conn, err := b.dial(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return nil, nil, nil, err
	}
	if err := b.declareQueues(ch); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return nil, nil, nil, err
	}
	if err := ch.Qos(prefetch, 0, false); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return nil, nil, nil, fmt.Errorf("设置 prefetch 失败：%w", err)
	}
	deliveries, err := ch.Consume(queue, "", false, false, false, false, nil)
	if err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return nil, nil, nil, fmt.Errorf("开始消费队列 %s 失败：%w", queue, err)
	}
	return conn, ch, deliveries, nil
}
