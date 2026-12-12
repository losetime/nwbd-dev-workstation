package qualitynotice

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"nwbd-dev-workstation/internal/store"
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

func TestArchiveBodyIncludesDirNameAndFileURL(t *testing.T) {
	n := &Notifier{
		appID:         "app",
		secret:        "sec",
		source:        "local",
		nextcloudBase: "https://files.workbench.nwbd.net",
		nextcloudRoot: "项目",
	}
	project := &store.Project{ID: "p1", Code: "26HT112", Name: "课程考核管理系统"}
	fd := &store.FileDir{ProjectID: "p1", DirName: "26HT112-课程考核管理系统"}

	body := n.archiveBody(project, fd)
	if body["dirName"] != "26HT112-课程考核管理系统" {
		t.Fatalf("dirName = %#v", body["dirName"])
	}
	fileURL, _ := body["fileUrl"].(string)
	want := "https://files.workbench.nwbd.net/index.php/apps/files/?dir=" + url.QueryEscape("/项目/26HT112-课程考核管理系统")
	if fileURL != want {
		t.Fatalf("fileUrl = %q, want %q", fileURL, want)
	}
	if body["projectCode"] != "26HT112" || body["eventId"] != "archive:p1" {
		t.Fatalf("body = %#v", body)
	}
}

func TestArchiveBodyOmitsDirFieldsWhenMissing(t *testing.T) {
	n := &Notifier{appID: "app", secret: "sec", source: "local", nextcloudBase: "https://files.workbench.nwbd.net", nextcloudRoot: "项目"}
	project := &store.Project{ID: "p2", Code: "P2", Name: "无目录项目"}

	body := n.archiveBody(project, nil)
	if _, ok := body["dirName"]; ok {
		t.Fatalf("dirName should be omitted: %#v", body["dirName"])
	}
	if _, ok := body["fileUrl"]; ok {
		t.Fatalf("fileUrl should be omitted: %#v", body["fileUrl"])
	}
	archivedAt, _ := body["archivedAt"].(string)
	if strings.TrimSpace(archivedAt) == "" {
		t.Fatalf("archivedAt missing")
	}
}
