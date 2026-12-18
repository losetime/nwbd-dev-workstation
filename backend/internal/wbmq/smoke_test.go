package wbmq

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// TestMQDevSmoke 是可选的 dev vhost 冒烟测试：只操作带唯一后缀的临时队列，不接触真实工作台队列。
// 运行前设置 NWBD_TEST_MQ_SMOKE=1、NWBD_TEST_MQ_URL/USER/PASSWORD，vhost 固定 dev 且不允许生产 vhost。
func TestMQDevSmoke(t *testing.T) {
	if os.Getenv("NWBD_TEST_MQ_SMOKE") != "1" {
		t.Skip("未设置 NWBD_TEST_MQ_SMOKE=1，跳过 RabbitMQ dev vhost 冒烟测试")
	}
	url := strings.TrimSpace(os.Getenv("NWBD_TEST_MQ_URL"))
	user := strings.TrimSpace(os.Getenv("NWBD_TEST_MQ_USER"))
	password := strings.TrimSpace(os.Getenv("NWBD_TEST_MQ_PASSWORD"))
	vhost := strings.TrimSpace(os.Getenv("NWBD_TEST_MQ_VHOST"))
	if url == "" || user == "" || password == "" || vhost == "" {
		t.Fatal("需要 NWBD_TEST_MQ_URL/USER/PASSWORD/VHOST")
	}
	if vhost == DefaultVHostProd || !strings.Contains(vhost, "dev") {
		t.Fatalf("冒烟测试只允许 dev vhost（nw-workbench-dev），当前=%q", vhost)
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	tempQueue := "nw-workbench-rd.events.smoke." + suffix
	tempDLQ := "nw-workbench-rd.events.smoke.dlq." + suffix

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	broker := NewBroker(BrokerConfig{
		URL: url, VHost: vhost, User: user, Password: password,
		Queues: []string{tempQueue, tempDLQ}, DialTimeout: 10 * time.Second,
	})
	defer func() { _ = broker.Close() }()

	// 清理临时队列
	uriStr, err := broker.amqpURI()
	if err != nil {
		t.Fatal(err)
	}
	adminConn, err := amqp.Dial(uriStr)
	if err != nil {
		t.Fatalf("连接 dev vhost 失败：%v", err)
	}
	defer func() {
		if ch, err := adminConn.Channel(); err == nil {
			_, _ = ch.QueueDelete(tempQueue, false, false, false)
			_, _ = ch.QueueDelete(tempDLQ, false, false, false)
			_ = ch.Close()
		}
		_ = adminConn.Close()
	}()

	if err := broker.DeclareQueues(ctx); err != nil {
		t.Fatalf("声明临时队列失败：%v", err)
	}
	if err := broker.DeclareQueues(ctx); err != nil {
		t.Fatalf("幂等重复声明失败：%v", err)
	}

	successEnv := BuildProjectArchived(ArchiveInput{
		ProjectID: "smoke", ProjectCode: "SMOKE-001", ProjectName: "冒烟测试项目",
		DirName: "SMOKE-001", Source: "rd-workbench",
		NextcloudBase: "https://files.workbench.nwbd.net", NextcloudRoot: "项目", Now: fixedNow,
	})
	successEnv.EventKey = "smoke:success:" + suffix
	badEnv := BuildProjectClosed(ProjectClosedInput{
		ProjectID: "smoke", ProjectCode: "SMOKE-001", ProjectName: "冒烟测试项目", Now: fixedNow,
	})
	badEnv.EventKey = "smoke:permanent:" + suffix

	// 1) 发布到临时队列并通过 consumer 手动 ack 正常消费
	for _, env := range []Envelope{successEnv, badEnv} {
		raw, err := env.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if err := broker.Publish(ctx, tempQueue, env, raw); err != nil {
			t.Fatalf("发布消息失败：%v", err)
		}
	}

	// 2) mandatory：不存在的队列必须被退回
	unroutable := BuildProjectClosed(ProjectClosedInput{
		ProjectID: "smoke", ProjectCode: "SMOKE-001", ProjectName: "冒烟测试项目", Now: fixedNow,
	})
	unroutableRaw, _ := unroutable.Marshal()
	if err := broker.Publish(ctx, tempQueue+".missing", unroutable, unroutableRaw); err == nil {
		t.Fatal("发布到不存在的队列应因 mandatory 退回而报错")
	}

	// 3) 消费者：成功消息 ack；永久错误消息转 DLQ 后 ack 原消息
	consumerCtx, stopConsumer := context.WithCancel(ctx)
	defer stopConsumer()
	handled := make(chan string, 4)
	consumer := &Consumer{
		Broker: broker, Queue: tempQueue, DLQQueue: tempDLQ,
		Handler: func(_ context.Context, env Envelope) error {
			handled <- env.EventKey
			if env.EventKey == badEnv.EventKey {
				return Permanent("smoke permanent failure")
			}
			return nil
		},
		Prefetch: 1, MaxAttempts: 2, RetryBase: 100 * time.Millisecond,
		ReconnectDelay: 500 * time.Millisecond,
	}
	go consumer.Run(consumerCtx)

	seen := map[string]bool{}
	deadline := time.After(15 * time.Second)
	for len(seen) < 2 {
		select {
		case key := <-handled:
			seen[key] = true
		case <-deadline:
			t.Fatalf("等待消费超时，已处理=%v", seen)
		}
	}

	// 4) DLQ 中应收到坏消息包装体，且可正常消费 ack
	conn, ch, deliveries, err := broker.ConsumeChannel(ctx, tempDLQ, 1)
	if err != nil {
		t.Fatalf("连接 DLQ 失败：%v", err)
	}
	defer func() { _ = ch.Close(); _ = conn.Close() }()
	select {
	case d := <-deliveries:
		if d.ContentType != "application/json" || d.ContentEncoding != "UTF-8" ||
			d.DeliveryMode != amqp.Persistent || d.Type != "workbench.deadletter" {
			t.Fatalf("DLQ 消息属性不正确：ct=%s ce=%s dm=%d type=%s",
				d.ContentType, d.ContentEncoding, d.DeliveryMode, d.Type)
		}
		letter, err := ParseDeadLetter(d.Body)
		if err != nil {
			t.Fatalf("解析 DLQ 消息失败：%v", err)
		}
		if letter.Category != "permanent" || letter.EventKey != badEnv.EventKey ||
			letter.MessageID != badEnv.MessageID || !strings.Contains(letter.Reason, "smoke permanent failure") ||
			len(letter.Original) == 0 {
			t.Fatalf("DLQ 内容不正确：%+v", letter)
		}
		if err := d.Ack(false); err != nil {
			t.Fatalf("DLQ ack 失败：%v", err)
		}
	case <-deadline:
		t.Fatal("等待 DLQ 消息超时")
	}
	stopConsumer()
	time.Sleep(300 * time.Millisecond)

	// 5) 直接消费验证消息属性并 ack 一条成功消息（从发件箱方向再发一条到临时队列）
	directEnv := BuildProjectClosed(ProjectClosedInput{
		ProjectID: "smoke-direct", ProjectCode: "SMOKE-001", ProjectName: "冒烟测试项目", Now: fixedNow,
	})
	directEnv.EventKey = "smoke:direct:" + suffix
	directRaw, _ := directEnv.Marshal()
	if err := broker.Publish(ctx, tempQueue, directEnv, directRaw); err != nil {
		t.Fatalf("发布直消费消息失败：%v", err)
	}
	conn2, ch2, deliveries2, err := broker.ConsumeChannel(ctx, tempQueue, 1)
	if err != nil {
		t.Fatalf("直消费连接失败：%v", err)
	}
	defer func() { _ = ch2.Close(); _ = conn2.Close() }()
	select {
	case d := <-deliveries2:
		if d.ContentType != "application/json" || d.ContentEncoding != "UTF-8" ||
			d.DeliveryMode != amqp.Persistent || d.Type != "workbench.message" ||
			d.MessageId != directEnv.MessageID || d.Timestamp.Unix() != mustParseISO(directEnv.CreatedAt).Unix() {
			t.Fatalf("消息属性不正确：ct=%s ce=%s dm=%d type=%s mid=%s ts=%v",
				d.ContentType, d.ContentEncoding, d.DeliveryMode, d.Type, d.MessageId, d.Timestamp)
		}
		var got Envelope
		if err := json.Unmarshal(d.Body, &got); err != nil || got.MessageID != directEnv.MessageID {
			t.Fatalf("消息体不正确：%v %+v", err, got)
		}
		if err := d.Ack(false); err != nil {
			t.Fatalf("直消费 ack 失败：%v", err)
		}
	case <-deadline:
		t.Fatal("等待直消费消息超时")
	}
}

func mustParseISO(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}
