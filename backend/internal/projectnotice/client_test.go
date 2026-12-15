package projectnotice

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"nwbd-dev-workstation/internal/store"
)

func TestSendProjectClosedNotice(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
			t.Fatalf("content-type = %q", ct)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	n := &Notifier{
		url:   srv.URL,
		token: "test-token",
		http:  &http.Client{Timeout: time.Second},
		log:   slog.Default(),
	}
	project := &store.Project{Name: "课程考核管理系统", Code: "26HT112"}
	if err := n.send(context.Background(), project); err != nil {
		t.Fatalf("send: %v", err)
	}
	if got["token"] != "test-token" {
		t.Fatalf("token = %q", got["token"])
	}
	if got["title"] != pushTitle {
		t.Fatalf("title = %q", got["title"])
	}
	if got["content"] != "项目「课程考核管理系统（26HT112）」已完成全部阶段，状态变更为已结束。" {
		t.Fatalf("content = %q", got["content"])
	}
}

func TestSendProjectClosedNoticeRejects4xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad request", http.StatusBadRequest)
	}))
	defer srv.Close()

	n := &Notifier{
		url:   srv.URL,
		token: "test-token",
		http:  &http.Client{Timeout: time.Second},
		log:   slog.Default(),
	}
	if err := n.send(context.Background(), &store.Project{Name: "x", Code: "y"}); err == nil {
		t.Fatal("expected error for 4xx")
	}
}
