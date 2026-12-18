package wbmq

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"nwbd-dev-workstation/internal/store"
)

type fakeRow struct {
	id          string
	eventKey    string
	eventType   string
	targetQueue string
	payload     []byte
	status      string
	attempts    int
	lastError   string
	nextRetryAt *time.Time
	sent        bool
}

type fakeOutboxRepo struct {
	rows      []*fakeRow
	now       time.Time
	lastDelay time.Duration
}

func (f *fakeOutboxRepo) ClaimOutboxBatch(_ context.Context, limit int, lease time.Duration) ([]store.OutboxMessage, error) {
	out := []store.OutboxMessage{}
	for _, row := range f.rows {
		if len(out) >= limit {
			break
		}
		if row.status != "pending" {
			continue
		}
		if row.nextRetryAt != nil && row.nextRetryAt.After(f.now) {
			continue
		}
		row.nextRetryAt = timePointer(f.now.Add(lease))
		out = append(out, store.OutboxMessage{
			ID: row.id, EventKey: row.eventKey, EventType: row.eventType,
			TargetQueue: row.targetQueue, Payload: append([]byte(nil), row.payload...),
			Attempts: row.attempts, CreatedAt: f.now,
		})
	}
	return out, nil
}

func (f *fakeOutboxRepo) MarkOutboxSent(_ context.Context, id string) error {
	for _, row := range f.rows {
		if row.id == id {
			row.attempts++
			row.status = "sent"
			row.sent = true
			row.lastError = ""
			row.nextRetryAt = nil
		}
	}
	return nil
}

func (f *fakeOutboxRepo) MarkOutboxFailed(_ context.Context, id, errText string, maxAttempts int, retryDelay time.Duration) error {
	for _, row := range f.rows {
		if row.id != id {
			continue
		}
		row.attempts++
		row.lastError = errText
		f.lastDelay = retryDelay
		if row.attempts >= maxAttempts {
			row.status = "failed"
			row.nextRetryAt = nil
		} else {
			row.status = "pending"
			row.nextRetryAt = timePointer(f.now.Add(retryDelay))
		}
	}
	return nil
}

func timePointer(t time.Time) *time.Time { return &t }

type publishCall struct {
	queue string
	env   Envelope
	body  []byte
}

type fakePublisher struct {
	err   error
	calls []publishCall
}

func (f *fakePublisher) Publish(_ context.Context, routingKey string, env Envelope, body []byte) error {
	f.calls = append(f.calls, publishCall{queue: routingKey, env: env, body: append([]byte(nil), body...)})
	return f.err
}

func outboxRowFromEnvelope(t *testing.T, id, queue string, env Envelope) *fakeRow {
	t.Helper()
	raw, err := env.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return &fakeRow{
		id: id, eventKey: env.EventKey, eventType: env.EventType,
		targetQueue: queue, payload: raw, status: "pending",
	}
}

func TestRelayPublishesAndMarksSent(t *testing.T) {
	env := BuildProjectArchived(ArchiveInput{
		ProjectID: "1024", ProjectCode: "26HT112", ProjectName: "课程考核管理系统",
		DirName: "26HT112", Source: "rd-workbench", NextcloudBase: "https://files.workbench.nwbd.net",
		NextcloudRoot: "项目", Now: fixedNow,
	})
	row := outboxRowFromEnvelope(t, "o1", DefaultQueueQuality, env)
	repo := &fakeOutboxRepo{rows: []*fakeRow{row}, now: fixedNow}
	pub := &fakePublisher{}
	relay := &Relay{
		Repo: repo, Publisher: pub,
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		BatchSize: 10, Lease: time.Minute, MaxAttempts: 3, RetryBase: time.Second,
	}
	n, err := relay.ProcessOnce(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("ProcessOnce = %d, %v", n, err)
	}
	if len(pub.calls) != 1 {
		t.Fatalf("发布次数 = %d", len(pub.calls))
	}
	call := pub.calls[0]
	if call.queue != DefaultQueueQuality || call.env.MessageID != env.MessageID {
		t.Fatalf("发布参数不正确：%+v", call)
	}
	if string(call.body) != string(row.payload) {
		t.Fatalf("发布 body 应为发件箱 payload 原样")
	}
	if row.status != "sent" || !row.sent || row.attempts != 1 {
		t.Fatalf("状态迁移不正确：%+v", row)
	}
	// 已发送消息不再被认领。
	if n, err := relay.ProcessOnce(context.Background()); err != nil || n != 0 {
		t.Fatalf("再次中继应无消息：%d %v", n, err)
	}
}

func TestRelayRetriesWithBackoffThenFails(t *testing.T) {
	env := BuildProjectClosed(ProjectClosedInput{
		ProjectID: "1024", ProjectCode: "26HT112", ProjectName: "课程考核管理系统", Now: fixedNow,
	})
	row := outboxRowFromEnvelope(t, "o2", DefaultQueueGMO, env)
	repo := &fakeOutboxRepo{rows: []*fakeRow{row}, now: fixedNow}
	pub := &fakePublisher{err: io.ErrUnexpectedEOF}
	relay := &Relay{
		Repo: repo, Publisher: pub,
		BatchSize: 10, Lease: time.Minute, MaxAttempts: 2,
		RetryBase: 10 * time.Second, RetryMax: time.Minute,
	}

	if n, err := relay.ProcessOnce(context.Background()); err != nil || n != 0 {
		t.Fatalf("首次失败应返回 0,nil：%d %v", n, err)
	}
	if row.status != "pending" || row.attempts != 1 || row.lastError == "" {
		t.Fatalf("首次失败状态不正确：%+v", row)
	}
	if repo.lastDelay != 10*time.Second {
		t.Fatalf("首次退避 = %v，期望 10s", repo.lastDelay)
	}
	if row.nextRetryAt == nil || !row.nextRetryAt.Equal(fixedNow.Add(10*time.Second)) {
		t.Fatalf("nextRetryAt 不正确：%v", row.nextRetryAt)
	}

	// 退避期未到不认领，避免热循环。
	if n, _ := relay.ProcessOnce(context.Background()); n != 0 || len(pub.calls) != 1 {
		t.Fatalf("退避期内不应重复发布：n=%d calls=%d", n, len(pub.calls))
	}
	repo.now = fixedNow.Add(10 * time.Second)
	if n, err := relay.ProcessOnce(context.Background()); err != nil || n != 0 {
		t.Fatalf("第二次失败应返回 0,nil：%d %v", n, err)
	}
	if row.status != "failed" || row.attempts != 2 || row.nextRetryAt != nil {
		t.Fatalf("达到最大次数应置为 failed：%+v", row)
	}
	if repo.lastDelay != 20*time.Second {
		t.Fatalf("第二次退避 = %v，期望 20s", repo.lastDelay)
	}
	if n, _ := relay.ProcessOnce(context.Background()); n != 0 || len(pub.calls) != 2 {
		t.Fatalf("failed 消息不应继续重试：n=%d calls=%d", n, len(pub.calls))
	}
}

func TestRelayMalformedPayloadMarksFailedWithoutPublishing(t *testing.T) {
	row := &fakeRow{
		id: "bad", eventKey: "k", eventType: "t", targetQueue: DefaultQueueQuality,
		payload: []byte(`not-json`), status: "pending",
	}
	repo := &fakeOutboxRepo{rows: []*fakeRow{row}, now: fixedNow}
	pub := &fakePublisher{}
	relay := &Relay{Repo: repo, Publisher: pub, BatchSize: 5, MaxAttempts: 5}
	n, err := relay.ProcessOnce(context.Background())
	if err != nil || n != 0 {
		t.Fatalf("ProcessOnce = %d, %v", n, err)
	}
	if len(pub.calls) != 0 {
		t.Fatalf("非法 payload 不应发布：%d", len(pub.calls))
	}
	if row.status != "failed" || row.attempts != 1 || row.lastError == "" {
		t.Fatalf("非法 payload 应立即标记 failed：%+v", row)
	}
}
