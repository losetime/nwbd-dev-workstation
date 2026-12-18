package wbmq

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func sampleInboundRaw(t *testing.T, eventType string) ([]byte, Envelope) {
	t.Helper()
	env := NewEnvelope(eventType, "evt-1", SenderRDWorkbench, SenderRDName, "", "标题", "内容", "",
		Data{ProjectCode: "26HT112", ProjectName: "课程考核管理系统", OccurredAt: FormatISO(fixedNow)}, fixedNow)
	raw, err := env.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return raw, env
}

func TestProcessDeliverySuccessAcks(t *testing.T) {
	raw, env := sampleInboundRaw(t, EventQualityReviewRejected)
	calls := 0
	var letters []DeadLetter
	res := ProcessDelivery(context.Background(), raw, DeliveryOptions{
		Handler: func(_ context.Context, got Envelope) error {
			calls++
			if got.MessageID != env.MessageID || got.EventKey != env.EventKey {
				t.Fatalf("解析消息不一致：%+v", got)
			}
			return nil
		},
		PublishDLQ: func(_ context.Context, letter DeadLetter) error {
			letters = append(letters, letter)
			return nil
		},
		Now: func() time.Time { return fixedNow },
	})
	if !res.Ack || res.Requeue || res.DeadLettered || res.Attempts != 1 || calls != 1 {
		t.Fatalf("成功处理结果不正确：res=%+v calls=%d", res, calls)
	}
	if len(letters) != 0 {
		t.Fatalf("成功不应进死信：%+v", letters)
	}
}

func TestProcessDeliveryMalformedJSONGoesDLQ(t *testing.T) {
	var letters []DeadLetter
	res := ProcessDelivery(context.Background(), []byte(`{bad json`), DeliveryOptions{
		Handler: func(context.Context, Envelope) error {
			t.Fatal("非法 JSON 不应调用处理器")
			return nil
		},
		PublishDLQ: func(_ context.Context, letter DeadLetter) error {
			letters = append(letters, letter)
			return nil
		},
		Now: func() time.Time { return fixedNow },
	})
	if !res.Ack || !res.DeadLettered || res.Requeue {
		t.Fatalf("malformed 应进 DLQ 并 ack：%+v", res)
	}
	if len(letters) != 1 || letters[0].Category != "malformed" || letters[0].RawBody != `{bad json` ||
		letters[0].FailedAt != "2026-12-18T15:04:05+08:00" {
		t.Fatalf("死信内容不正确：%+v", letters)
	}
}

func TestProcessDeliveryPermanentErrorGoesDLQ(t *testing.T) {
	raw, env := sampleInboundRaw(t, EventProcurementPriceCompareCompleted)
	var letters []DeadLetter
	res := ProcessDelivery(context.Background(), raw, DeliveryOptions{
		Handler: func(context.Context, Envelope) error {
			return Permanent("project_not_found: NOPE")
		},
		PublishDLQ: func(_ context.Context, letter DeadLetter) error {
			letters = append(letters, letter)
			return nil
		},
		Now: func() time.Time { return fixedNow },
	})
	if !res.Ack || !res.DeadLettered || res.Attempts != 1 || res.Requeue {
		t.Fatalf("永久错误应进 DLQ 并 ack：%+v", res)
	}
	if len(letters) != 1 {
		t.Fatalf("死信数量=%d", len(letters))
	}
	l := letters[0]
	if l.Category != "permanent" || l.EventType != env.EventType || l.EventKey != env.EventKey ||
		l.MessageID != env.MessageID || l.Attempts != 1 || l.Reason == "" {
		t.Fatalf("死信字段不正确：%+v", l)
	}
	var original map[string]any
	if err := json.Unmarshal(l.Original, &original); err != nil || original["eventKey"] != env.EventKey {
		t.Fatalf("死信应包含原始消息：err=%v original=%s", err, l.Original)
	}
}

func TestProcessDeliveryRetriesTransientWithoutHotLoop(t *testing.T) {
	raw, _ := sampleInboundRaw(t, EventQualityReviewRejected)
	calls := 0
	var sleeps []time.Duration
	var letters []DeadLetter
	res := ProcessDelivery(context.Background(), raw, DeliveryOptions{
		Handler: func(context.Context, Envelope) error {
			calls++
			if calls < 3 {
				return errors.New("db temporarily unavailable")
			}
			return nil
		},
		PublishDLQ: func(_ context.Context, letter DeadLetter) error {
			letters = append(letters, letter)
			return nil
		},
		MaxAttempts: 5,
		RetryDelay: func(attempt int) time.Duration {
			return time.Duration(attempt) * 10 * time.Second
		},
		Sleep: func(_ context.Context, d time.Duration) error {
			sleeps = append(sleeps, d)
			return nil
		},
		Now: func() time.Time { return fixedNow },
	})
	if !res.Ack || res.DeadLettered || res.Attempts != 3 || calls != 3 {
		t.Fatalf("瞬时错误应退避重试后成功：res=%+v calls=%d", res, calls)
	}
	if len(sleeps) != 2 || sleeps[0] != 10*time.Second || sleeps[1] != 20*time.Second {
		t.Fatalf("退避间隔不正确：%v", sleeps)
	}
	if len(letters) != 0 {
		t.Fatalf("成功不应进死信：%+v", letters)
	}
}

func TestProcessDeliveryTransientExhaustedGoesDLQ(t *testing.T) {
	raw, _ := sampleInboundRaw(t, EventQualityReviewRejected)
	calls := 0
	var letters []DeadLetter
	res := ProcessDelivery(context.Background(), raw, DeliveryOptions{
		Handler: func(context.Context, Envelope) error {
			calls++
			return errors.New("db down")
		},
		PublishDLQ: func(_ context.Context, letter DeadLetter) error {
			letters = append(letters, letter)
			return nil
		},
		MaxAttempts: 3,
		RetryDelay:  func(int) time.Duration { return time.Second },
		Sleep:       func(context.Context, time.Duration) error { return nil },
		Now:         func() time.Time { return fixedNow },
	})
	if !res.Ack || !res.DeadLettered || res.Attempts != 3 || calls != 3 {
		t.Fatalf("重试耗尽应进 DLQ 并 ack：res=%+v calls=%d", res, calls)
	}
	if len(letters) != 1 || letters[0].Category != "transient" || letters[0].Attempts != 3 {
		t.Fatalf("死信内容不正确：%+v", letters)
	}
}

func TestProcessDeliveryCancelledDuringBackoffRequeues(t *testing.T) {
	raw, _ := sampleInboundRaw(t, EventQualityReviewRejected)
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	dlqCalls := 0
	res := ProcessDelivery(ctx, raw, DeliveryOptions{
		Handler: func(context.Context, Envelope) error {
			calls++
			return errors.New("db down")
		},
		PublishDLQ: func(context.Context, DeadLetter) error {
			dlqCalls++
			return nil
		},
		MaxAttempts: 3,
		RetryDelay:  func(int) time.Duration { return time.Second },
		Sleep: func(context.Context, time.Duration) error {
			cancel()
			return context.Canceled
		},
	})
	if res.Ack || !res.Requeue || calls != 1 || dlqCalls != 0 {
		t.Fatalf("关闭时中断应 requeue 不丢消息：res=%+v calls=%d dlq=%d", res, calls, dlqCalls)
	}
}

func TestProcessDeliveryDLQPublishFailureRequeues(t *testing.T) {
	raw, _ := sampleInboundRaw(t, EventQualityReviewRejected)
	res := ProcessDelivery(context.Background(), raw, DeliveryOptions{
		Handler: func(context.Context, Envelope) error {
			return Permanent("bad")
		},
		PublishDLQ: func(context.Context, DeadLetter) error {
			return errors.New("broker down")
		},
	})
	if res.Ack || !res.Requeue || res.DeadLettered {
		t.Fatalf("死信发布失败应 requeue：%+v", res)
	}
}
