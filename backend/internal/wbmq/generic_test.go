package wbmq

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"nwbd-dev-workstation/internal/store"
)

const sampleGenericRaw = `{
  "messageId": "6f0c2b1e-8a4d-4c5e-9b21-2f7d9a1c3e44",
  "eventKey": "ex:T-EX1:start-notice",
  "senderWorkbench": "qa",
  "senderName": "质量部工作台",
  "senderStaffId": "S10086",
  "title": "关于开展武器装备质量管理体系外部审核的通知",
  "content": "请各部门按审核计划做好迎审准备。",
  "link": "/tasks",
  "createdAt": "2026-12-18T15:30:00+08:00",
  "recipients": [
    {"staffId": "S20001", "name": "张三", "deptId": "研发部", "workbench": "rd"},
    {"staffId": "S30001", "name": "李四", "deptId": "生产部", "workbench": "prod"}
  ]
}`

type fakeGenericStore struct {
	msgs             []store.WorkbenchGenericMessage
	insertedOverride *int
	err              error
}

func (f *fakeGenericStore) HandleWorkbenchGenericMessage(_ context.Context, msg store.WorkbenchGenericMessage) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.msgs = append(f.msgs, msg)
	if f.insertedOverride != nil {
		return *f.insertedOverride, nil
	}
	return len(msg.Recipients), nil
}

func newTestGenericHandler(st GenericInboundStore) *GenericHandler {
	return NewGenericHandler(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestClassifyMessageFixedAndGeneric(t *testing.T) {
	fixedRaw, _ := sampleInboundRaw(t, EventQualityReviewRejected)
	if kind, err := ClassifyMessage(fixedRaw); err != nil || kind != MessageKindFixed {
		t.Fatalf("固定契约事件应分类为 fixed：kind=%q err=%v", kind, err)
	}
	if kind, err := ClassifyMessage([]byte(sampleGenericRaw)); err != nil || kind != MessageKindGeneric {
		t.Fatalf("通用消息应分类为 generic：kind=%q err=%v", kind, err)
	}

	cases := []struct {
		name string
		raw  string
		want MessageKind
		err  error
	}{
		{name: "empty eventType with recipients array", raw: `{"eventType":"","recipients":[]}`, want: MessageKindGeneric},
		{name: "non-string eventType with recipients array", raw: `{"eventType":123,"recipients":[]}`, want: MessageKindGeneric},
		{name: "fixed eventType wins over recipients array", raw: `{"eventType":"quality.review.rejected","recipients":[]}`, want: MessageKindFixed},
		{name: "fixed eventType without recipients", raw: `{"eventType":"unknown.event"}`, want: MessageKindFixed},
		{name: "missing both", raw: `{"messageId":"m1","title":"t"}`, err: ErrUnrecognizedMessage},
		{name: "blank eventType no recipients", raw: `{"eventType":"   "}`, err: ErrUnrecognizedMessage},
		{name: "recipients object not array", raw: `{"recipients":{}}`, err: ErrUnrecognizedMessage},
		{name: "recipients null", raw: `{"recipients":null}`, err: ErrUnrecognizedMessage},
		{name: "malformed JSON", raw: `{bad json`},
		{name: "JSON array", raw: `[]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind, err := ClassifyMessage([]byte(tc.raw))
			if tc.err != nil {
				if !errors.Is(err, tc.err) {
					t.Fatalf("期望错误 %v，实际 kind=%q err=%v", tc.err, kind, err)
				}
				return
			}
			if tc.want == "" {
				if err == nil || errors.Is(err, ErrUnrecognizedMessage) {
					t.Fatalf("期望 JSON 解析错误，实际 kind=%q err=%v", kind, err)
				}
				return
			}
			if err != nil || kind != tc.want {
				t.Fatalf("分类错误：kind=%q err=%v want=%q", kind, err, tc.want)
			}
		})
	}
}

func TestParseGenericMessageOptionalFieldsAndUnknownIgnored(t *testing.T) {
	raw := `{
		"messageId": "m-1",
		"senderWorkbench": "qa",
		"senderName": "质量部工作台",
		"title": "标题",
		"content": "",
		"createdAt": "2026-12-18T15:30:00.123+08:00",
		"recipients": [{"staffId":"S1","name":"","deptId":"研发部","workbench":"rd"}],
		"unknownField": {"nested": true}
	}`
	msg, err := ParseGenericMessage([]byte(raw))
	if err != nil {
		t.Fatalf("解析通用消息失败：%v", err)
	}
	if msg.MessageID != "m-1" || msg.SenderWorkbench != "qa" || msg.SenderName != "质量部工作台" ||
		msg.Title != "标题" || msg.Content != "" || msg.CreatedAt != "2026-12-18T15:30:00.123+08:00" {
		t.Fatalf("字段解析不正确：%+v", msg)
	}
	if msg.EventKey != "" || msg.SenderStaffID != "" || msg.Link != "" {
		t.Fatalf("省略的可选字段应为空：%+v", msg)
	}
	if len(msg.Recipients) != 1 || msg.Recipients[0].StaffID != "S1" || msg.Recipients[0].Workbench != "rd" {
		t.Fatalf("收件人解析不正确：%+v", msg.Recipients)
	}
	if err := ValidateGenericMessage(msg); err != nil {
		t.Fatalf("合法通用消息不应校验失败：%v", err)
	}
	sentAt := ParseGenericSentAt(msg.CreatedAt)
	if sentAt == nil || !sentAt.Equal(time.Date(2026, 12, 18, 15, 30, 0, 123000000, time.FixedZone("CST", 8*3600))) {
		t.Fatalf("createdAt 解析不正确：%v", sentAt)
	}
	if ParseGenericSentAt("not-a-time") != nil || ParseGenericSentAt("") != nil {
		t.Fatal("非法或空 createdAt 应返回 nil")
	}
}

func TestValidateGenericMessageErrors(t *testing.T) {
	valid, err := ParseGenericMessage([]byte(sampleGenericRaw))
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateGenericMessage(valid); err != nil {
		t.Fatalf("示例消息应合法：%v", err)
	}

	cases := []struct {
		name   string
		mutate func(*GenericMessage)
		want   string
	}{
		{name: "missing messageId", mutate: func(m *GenericMessage) { m.MessageID = " " }, want: "messageId"},
		{name: "blank title", mutate: func(m *GenericMessage) { m.Title = "   " }, want: "title"},
		{name: "missing senderWorkbench", mutate: func(m *GenericMessage) { m.SenderWorkbench = "" }, want: "senderWorkbench"},
		{name: "missing senderName", mutate: func(m *GenericMessage) { m.SenderName = " " }, want: "senderName"},
		{name: "missing createdAt", mutate: func(m *GenericMessage) { m.CreatedAt = "" }, want: "createdAt"},
		{name: "nil recipients", mutate: func(m *GenericMessage) { m.Recipients = nil }, want: "recipients"},
		{name: "empty recipients", mutate: func(m *GenericMessage) { m.Recipients = []GenericRecipient{} }, want: "recipients"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := valid
			msg.Recipients = append([]GenericRecipient(nil), valid.Recipients...)
			tc.mutate(&msg)
			err := ValidateGenericMessage(msg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("期望包含 %q 的校验错误，实际 %v", tc.want, err)
			}
		})
	}
	// content 允许为空字符串
	msg := valid
	msg.Content = ""
	if err := ValidateGenericMessage(msg); err != nil {
		t.Fatalf("content 为空应合法：%v", err)
	}
}

func TestFilterRDRecipients(t *testing.T) {
	in := []GenericRecipient{
		{StaffID: "S1", Name: "甲", Workbench: "rd"},
		{StaffID: " S2 ", Name: "乙", Workbench: " RD "},
		{StaffID: "S3", Name: "丙", Workbench: ""},
		{StaffID: "S4", Name: "丁", Workbench: "prod"},
		{StaffID: "S5", Name: "戊", Workbench: "qa"},
		{StaffID: "  ", Name: "空", Workbench: "rd"},
	}
	got := FilterRDRecipients(in)
	if len(got) != 3 {
		t.Fatalf("应保留 3 个研发收件人，实际 %d：%+v", len(got), got)
	}
	if got[0].StaffID != "S1" || got[1].StaffID != "S2" || got[1].Workbench != "RD" ||
		got[2].StaffID != "S3" || got[2].Workbench != "" {
		t.Fatalf("过滤结果不正确：%+v", got)
	}
}

func TestGenericHandlerProcessesFilteredRecipients(t *testing.T) {
	st := &fakeGenericStore{}
	h := newTestGenericHandler(st)
	msg, err := ParseGenericMessage([]byte(sampleGenericRaw))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Handle(context.Background(), msg); err != nil {
		t.Fatalf("处理通用消息失败：%v", err)
	}
	if len(st.msgs) != 1 {
		t.Fatalf("应落库 1 次：%d", len(st.msgs))
	}
	got := st.msgs[0]
	if got.MessageID != msg.MessageID || got.EventKey != msg.EventKey || got.SenderWorkbench != "qa" ||
		got.SenderName != "质量部工作台" || got.SenderStaffID != "S10086" ||
		got.Title != msg.Title || got.Content != msg.Content || got.Link != "/tasks" {
		t.Fatalf("落库字段不正确：%+v", got)
	}
	if got.SentAt == nil || !got.SentAt.Equal(time.Date(2026, 12, 18, 15, 30, 0, 0, time.FixedZone("CST", 8*3600))) {
		t.Fatalf("SentAt 解析不正确：%v", got.SentAt)
	}
	if len(got.Recipients) != 1 || got.Recipients[0].StaffID != "S20001" || got.Recipients[0].Workbench != "rd" {
		t.Fatalf("应只把研发收件人传给存储：%+v", got.Recipients)
	}
}

func TestGenericHandlerNoRDRecipientsAcksWithoutStore(t *testing.T) {
	st := &fakeGenericStore{}
	h := newTestGenericHandler(st)
	msg, err := ParseGenericMessage([]byte(sampleGenericRaw))
	if err != nil {
		t.Fatal(err)
	}
	msg.Recipients = []GenericRecipient{{StaffID: "S1", Workbench: "prod"}, {StaffID: "S2", Workbench: "qa"}}
	if err := h.Handle(context.Background(), msg); err != nil {
		t.Fatalf("无研发收件人应成功跳过：%v", err)
	}
	if len(st.msgs) != 0 {
		t.Fatalf("无研发收件人不应调用存储：%+v", st.msgs)
	}
}

func TestGenericHandlerPermanentAndTransientErrors(t *testing.T) {
	h := newTestGenericHandler(&fakeGenericStore{})
	msg, _ := ParseGenericMessage([]byte(sampleGenericRaw))
	msg.Title = " "
	assertPermanent(t, h.Handle(context.Background(), msg), "空标题应永久失败")

	transient := errors.New("connection refused")
	h = newTestGenericHandler(&fakeGenericStore{err: transient})
	msg, _ = ParseGenericMessage([]byte(sampleGenericRaw))
	err := h.Handle(context.Background(), msg)
	if !errors.Is(err, transient) {
		t.Fatalf("数据库错误应原样返回：%v", err)
	}
	var perm *PermanentError
	if errors.As(err, &perm) {
		t.Fatalf("瞬时错误不应永久失败：%v", err)
	}
}

func TestGenericHandlerToleratesLegacySenderAndBadCreatedAt(t *testing.T) {
	st := &fakeGenericStore{}
	h := newTestGenericHandler(st)
	msg, _ := ParseGenericMessage([]byte(sampleGenericRaw))
	msg.SenderWorkbench = "quality"
	msg.CreatedAt = "not-a-timestamp"
	if err := h.Handle(context.Background(), msg); err != nil {
		t.Fatalf("旧 senderWorkbench 与非法 createdAt 不应拒绝：%v", err)
	}
	if len(st.msgs) != 1 || st.msgs[0].SentAt != nil {
		t.Fatalf("非法 createdAt 应以 SentAt=nil 落库：%+v", st.msgs)
	}

	msg.SenderWorkbench = "other"
	if err := h.Handle(context.Background(), msg); err != nil {
		t.Fatalf("非 quality 发送方不应硬失败：%v", err)
	}
	if len(st.msgs) != 2 {
		t.Fatalf("应继续落库：%d", len(st.msgs))
	}
}

func TestProcessDeliveryGenericSuccessDispatchesGenericOnly(t *testing.T) {
	var letters []DeadLetter
	genericCalls := 0
	res := ProcessDelivery(context.Background(), []byte(sampleGenericRaw), DeliveryOptions{
		Handler: func(context.Context, Envelope) error {
			t.Fatal("通用消息不应调用固定契约处理器")
			return nil
		},
		GenericHandler: func(_ context.Context, msg GenericMessage) error {
			genericCalls++
			if msg.MessageID != "6f0c2b1e-8a4d-4c5e-9b21-2f7d9a1c3e44" || len(msg.Recipients) != 2 {
				t.Fatalf("通用消息解析不正确：%+v", msg)
			}
			return nil
		},
		PublishDLQ: func(_ context.Context, letter DeadLetter) error {
			letters = append(letters, letter)
			return nil
		},
		Now: func() time.Time { return fixedNow },
	})
	if !res.Ack || res.Requeue || res.DeadLettered || res.Attempts != 1 || genericCalls != 1 {
		t.Fatalf("通用消息成功处理结果不正确：res=%+v calls=%d", res, genericCalls)
	}
	if len(letters) != 0 {
		t.Fatalf("成功不应进死信：%+v", letters)
	}
}

func TestProcessDeliveryGenericInvalidMessageGoesDLQ(t *testing.T) {
	fake := &fakeGenericStore{}
	handler := newTestGenericHandler(fake)
	cases := []struct {
		name        string
		raw         string
		wantCat     string
		wantReason  string
		wantMessage string
	}{
		{
			name: "blank title",
			raw: `{"messageId":"gm-1","eventKey":"ek-1","senderWorkbench":"qa","senderName":"质量部工作台",
				"title":" ","content":"","createdAt":"2026-12-18T15:30:00+08:00",
				"recipients":[{"staffId":"S1","name":"张三","deptId":"研发部","workbench":"rd"}]}`,
			wantCat: "permanent", wantReason: "title", wantMessage: "gm-1",
		},
		{
			name: "missing messageId",
			raw: `{"senderWorkbench":"qa","senderName":"质量部工作台","title":"标题","content":"",
				"createdAt":"2026-12-18T15:30:00+08:00",
				"recipients":[{"staffId":"S1","name":"张三","deptId":"研发部","workbench":"rd"}]}`,
			wantCat: "permanent", wantReason: "messageId",
		},
		{
			name: "empty recipients",
			raw: `{"messageId":"gm-2","senderWorkbench":"qa","senderName":"质量部工作台","title":"标题",
				"content":"","createdAt":"2026-12-18T15:30:00+08:00","recipients":[]}`,
			wantCat: "permanent", wantReason: "recipients", wantMessage: "gm-2",
		},
		{
			name:    "absent recipients and eventType",
			raw:     `{"messageId":"gm-3","title":"标题"}`,
			wantCat: "malformed", wantReason: "无法识别",
		},
		{
			name:    "recipients wrong JSON type",
			raw:     `{"messageId":"gm-4","title":"标题","recipients":"oops"}`,
			wantCat: "malformed", wantReason: "无法识别",
		},
		{
			name:    "recipients element wrong type",
			raw:     `{"messageId":"gm-5","senderWorkbench":"qa","senderName":"质量部工作台","title":"标题","content":"","createdAt":"2026-12-18T15:30:00+08:00","recipients":["bad"]}`,
			wantCat: "malformed", wantReason: "解析失败",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var letters []DeadLetter
			res := ProcessDelivery(context.Background(), []byte(tc.raw), DeliveryOptions{
				Handler: func(context.Context, Envelope) error {
					t.Fatal("非法通用消息不应调用固定契约处理器")
					return nil
				},
				GenericHandler: handler.Handle,
				PublishDLQ: func(_ context.Context, letter DeadLetter) error {
					letters = append(letters, letter)
					return nil
				},
				Now: func() time.Time { return fixedNow },
			})
			if !res.Ack || !res.DeadLettered || res.Requeue || res.Attempts != 1 {
				t.Fatalf("非法通用消息应进 DLQ 并 ack：%+v", res)
			}
			if len(letters) != 1 {
				t.Fatalf("死信数量=%d", len(letters))
			}
			letter := letters[0]
			if letter.Category != tc.wantCat || !strings.Contains(letter.Reason, tc.wantReason) ||
				letter.Attempts != 1 || letter.FailedAt != "2026-12-18T15:04:05+08:00" {
				t.Fatalf("死信字段不正确：%+v", letter)
			}
			if tc.wantMessage != "" && letter.MessageID != tc.wantMessage {
				t.Fatalf("死信 messageId=%q，期望 %q", letter.MessageID, tc.wantMessage)
			}
			if tc.wantCat == "permanent" {
				if len(letter.Original) == 0 {
					t.Fatalf("permanent 死信应带原始消息：%+v", letter)
				}
				var parsed map[string]any
				if err := json.Unmarshal(letter.Original, &parsed); err != nil {
					t.Fatalf("死信 original 不是合法 JSON：%v", err)
				}
			} else if letter.RawBody != tc.raw {
				t.Fatalf("malformed 死信应带 rawBody：%+v", letter)
			}
		})
	}
	if len(fake.msgs) != 0 {
		t.Fatalf("校验失败的消息不应落库：%+v", fake.msgs)
	}
}

func TestProcessDeliveryGenericTransientRetriesThenDLQ(t *testing.T) {
	calls := 0
	var letters []DeadLetter
	res := ProcessDelivery(context.Background(), []byte(sampleGenericRaw), DeliveryOptions{
		Handler: func(context.Context, Envelope) error {
			t.Fatal("通用消息不应调用固定契约处理器")
			return nil
		},
		GenericHandler: func(context.Context, GenericMessage) error {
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
		t.Fatalf("通用消息重试耗尽应进 DLQ：res=%+v calls=%d", res, calls)
	}
	if len(letters) != 1 || letters[0].Category != "transient" || letters[0].Attempts != 3 ||
		letters[0].MessageID != "6f0c2b1e-8a4d-4c5e-9b21-2f7d9a1c3e44" ||
		letters[0].EventKey != "ex:T-EX1:start-notice" || len(letters[0].Original) == 0 {
		t.Fatalf("transient 死信内容不正确：%+v", letters)
	}
}

func TestProcessDeliveryGenericNoRDRecipientsAcks(t *testing.T) {
	fake := &fakeGenericStore{}
	handler := newTestGenericHandler(fake)
	raw := `{
		"messageId":"gm-prod-only",
		"senderWorkbench":"qa",
		"senderName":"质量部工作台",
		"title":"仅生产部",
		"content":"",
		"createdAt":"2026-12-18T15:30:00+08:00",
		"recipients":[{"staffId":"S1","name":"甲","deptId":"生产部","workbench":"prod"}]
	}`
	var letters []DeadLetter
	res := ProcessDelivery(context.Background(), []byte(raw), DeliveryOptions{
		Handler: func(context.Context, Envelope) error {
			t.Fatal("通用消息不应调用固定契约处理器")
			return nil
		},
		GenericHandler: handler.Handle,
		PublishDLQ: func(_ context.Context, letter DeadLetter) error {
			letters = append(letters, letter)
			return nil
		},
		Now: func() time.Time { return fixedNow },
	})
	if !res.Ack || res.DeadLettered || res.Requeue || res.Attempts != 1 {
		t.Fatalf("无研发收件人应 ack 不重试：%+v", res)
	}
	if len(letters) != 0 || len(fake.msgs) != 0 {
		t.Fatalf("无研发收件人不应进 DLQ 或落库：letters=%+v msgs=%+v", letters, fake.msgs)
	}
}

func TestProcessDeliveryFixedEventStillUsesFixedHandler(t *testing.T) {
	raw, env := sampleInboundRaw(t, EventQualityReviewRejected)
	genericCalls := 0
	res := ProcessDelivery(context.Background(), raw, DeliveryOptions{
		Handler: func(_ context.Context, got Envelope) error {
			if got.MessageID != env.MessageID || got.EventKey != env.EventKey {
				t.Fatalf("固定事件解析不一致：%+v", got)
			}
			return nil
		},
		GenericHandler: func(context.Context, GenericMessage) error {
			genericCalls++
			return nil
		},
		PublishDLQ: func(context.Context, DeadLetter) error {
			t.Fatal("固定事件成功不应进死信")
			return nil
		},
		Now: func() time.Time { return fixedNow },
	})
	if !res.Ack || res.DeadLettered || res.Requeue || genericCalls != 0 {
		t.Fatalf("固定事件分发回归：res=%+v genericCalls=%d", res, genericCalls)
	}
}
