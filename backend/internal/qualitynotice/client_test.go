package qualitynotice

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPostSuccess(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":{"eventId":"archive:1","duplicate":false,"taskCode":"T-PM","taskCreated":true,"notificationId":7}}`))
	}))
	defer srv.Close()

	n := &Notifier{url: srv.URL, appID: "app", secret: "sec", source: "local",
		http: &http.Client{Timeout: 5 * time.Second}}
	res, err := n.post(context.Background(), map[string]any{
		"appId": "app", "appSecret": "sec", "eventId": "archive:1",
		"projectCode": "26HT112", "projectName": "课程考核管理系统",
	})
	if err != nil {
		t.Fatalf("post() error = %v", err)
	}
	if res.TaskCode != "T-PM" || !res.TaskCreated || res.Duplicate {
		t.Fatalf("result = %+v", res)
	}
	if got["projectCode"] != "26HT112" || got["appId"] != "app" {
		t.Fatalf("request body = %#v", got)
	}
}

func TestPostRetries5xxOnce(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":{"eventId":"e","duplicate":false}}`))
	}))
	defer srv.Close()

	n := &Notifier{url: srv.URL, http: srv.Client()}
	if _, err := n.post(context.Background(), map[string]any{"eventId": "e"}); err != nil {
		t.Fatalf("post() error = %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestPostDoesNotRetry401(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"应用凭据无效，拒绝接收通知"}`))
	}))
	defer srv.Close()

	n := &Notifier{url: srv.URL, http: srv.Client()}
	if _, err := n.post(context.Background(), map[string]any{"eventId": "e"}); err == nil {
		t.Fatal("expected error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}
