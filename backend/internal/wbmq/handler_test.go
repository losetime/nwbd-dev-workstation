package wbmq

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"nwbd-dev-workstation/internal/store"
)

type fakeInboundStore struct {
	procEvents []store.ProcurementPriceCompareEvent
	qualEvents []store.QualityReviewRejectedEvent
	processed  map[string]bool
	err        error
	duplicate  bool
}

func (f *fakeInboundStore) HandleProcurementPriceCompareEvent(_ context.Context, in store.ProcurementPriceCompareEvent) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	key := "p:" + in.EventKey
	if f.processed[key] {
		return true, nil
	}
	if f.processed == nil {
		f.processed = map[string]bool{}
	}
	f.processed[key] = true
	f.procEvents = append(f.procEvents, in)
	return f.duplicate, nil
}

func (f *fakeInboundStore) HandleQualityReviewRejectedEvent(_ context.Context, in store.QualityReviewRejectedEvent) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	key := "q:" + in.EventKey
	if f.processed[key] {
		return true, nil
	}
	if f.processed == nil {
		f.processed = map[string]bool{}
	}
	f.processed[key] = true
	f.qualEvents = append(f.qualEvents, in)
	return f.duplicate, nil
}

func newTestHandler(st InboundStore) *InboundHandler {
	return NewInboundHandler(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestInboundHandlerProcurementAndIdempotentDuplicate(t *testing.T) {
	st := &fakeInboundStore{}
	h := newTestHandler(st)
	_, env := sampleInboundRaw(t, EventProcurementPriceCompareCompleted)
	env.Title = ""
	env.Content = "  请确认  "
	env.Data.FileURL = "https://files.example.com/a.xlsx"
	env.Data.ProjectCode = " 26HT112 "

	if err := h.Handle(context.Background(), env); err != nil {
		t.Fatalf("处理失败：%v", err)
	}
	if len(st.procEvents) != 1 {
		t.Fatalf("应处理 1 次：%d", len(st.procEvents))
	}
	got := st.procEvents[0]
	if got.EventKey != env.EventKey || got.ProjectCode != "26HT112" ||
		got.Title != "比价完成，请确认" || got.Content != "请确认" ||
		got.FileURL != "https://files.example.com/a.xlsx" {
		t.Fatalf("落库参数不正确：%+v", got)
	}
	// 重复投递：处理器幂等命中，不产生新的业务副作用。
	if err := h.Handle(context.Background(), env); err != nil {
		t.Fatalf("重复投递不应报错：%v", err)
	}
	if len(st.procEvents) != 1 {
		t.Fatalf("重复投递不应重复落库：%d", len(st.procEvents))
	}
}

func TestInboundHandlerQualityReview(t *testing.T) {
	st := &fakeInboundStore{}
	h := newTestHandler(st)
	_, env := sampleInboundRaw(t, EventQualityReviewRejected)
	env.Title = " "
	if err := h.Handle(context.Background(), env); err != nil {
		t.Fatalf("处理失败：%v", err)
	}
	if len(st.qualEvents) != 1 {
		t.Fatalf("应处理 1 次：%d", len(st.qualEvents))
	}
	got := st.qualEvents[0]
	if got.Title != "质量审查不通过，请确认" || got.ProjectCode != "26HT112" || got.EventKey != "evt-1" {
		t.Fatalf("落库参数不正确：%+v", got)
	}
}

func TestInboundHandlerPermanentErrors(t *testing.T) {
	h := newTestHandler(&fakeInboundStore{})
	_, env := sampleInboundRaw(t, "unknown.event.type")
	assertPermanent(t, h.Handle(context.Background(), env), "未知 eventType 应永久失败")

	_, env = sampleInboundRaw(t, EventProcurementPriceCompareCompleted)
	env.Data.FileURL = ""
	assertPermanent(t, h.Handle(context.Background(), env), "缺少 fileUrl 应永久失败")

	_, env = sampleInboundRaw(t, EventProcurementPriceCompareCompleted)
	env.EventKey = " "
	assertPermanent(t, h.Handle(context.Background(), env), "缺少 eventKey 应永久失败")

	_, env = sampleInboundRaw(t, EventQualityReviewRejected)
	env.Data.ProjectCode = ""
	assertPermanent(t, h.Handle(context.Background(), env), "缺少 projectCode 应永久失败")

	st := &fakeInboundStore{err: errors.Join(store.ErrInboundProjectNotFound, errors.New("26HT999"))}
	h = newTestHandler(st)
	_, env = sampleInboundRaw(t, EventQualityReviewRejected)
	err := h.Handle(context.Background(), env)
	assertPermanent(t, err, "未知项目应永久失败")
}

func TestInboundHandlerTransientErrorNotPermanent(t *testing.T) {
	h := newTestHandler(&fakeInboundStore{err: errors.New("connection refused")})
	_, env := sampleInboundRaw(t, EventQualityReviewRejected)
	err := h.Handle(context.Background(), env)
	if err == nil {
		t.Fatal("应返回错误")
	}
	var perm *PermanentError
	if errors.As(err, &perm) {
		t.Fatalf("数据库瞬时错误不应归类为永久错误：%v", err)
	}
}

func assertPermanent(t *testing.T, err error, message string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s：期望错误但得到 nil", message)
	}
	var perm *PermanentError
	if !errors.As(err, &perm) {
		t.Fatalf("%s：期望 PermanentError，实际 %T %v", message, err, err)
	}
}
