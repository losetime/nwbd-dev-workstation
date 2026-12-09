package deposit

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"nwbd-dev-workstation/internal/nextcloud"
)

func TestPutToDir(t *testing.T) {
	var mu sync.Mutex
	var calls []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.Method == http.MethodPut {
			_, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusCreated)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	dav := nextcloud.New(nextcloud.Config{BaseURL: srv.URL, User: "svc", Password: "pw", Root: "项目"})
	d := &Depositor{DAV: dav}

	got, err := d.PutToDir(context.Background(), "26HT100-测试", "需求分析", "../../需求说明书.docx", []byte("hello"))
	if err != nil {
		t.Fatalf("PutToDir 失败: %v", err)
	}
	if got != "26HT100-测试/需求分析/需求说明书.docx" {
		t.Fatalf("路径 = %q", got)
	}
	if len(calls) != 2 {
		t.Fatalf("请求 %d 次: %v", len(calls), calls)
	}
	if calls[0] != "MKCOL /remote.php/dav/files/svc/项目/26HT100-测试/需求分析" {
		t.Fatalf("MKCOL 路径不对: %s", calls[0])
	}
	if calls[1] != "PUT /remote.php/dav/files/svc/项目/26HT100-测试/需求分析/需求说明书.docx" {
		t.Fatalf("PUT 路径不对: %s", calls[1])
	}
}

func TestPutToDirRejectsEmptyContent(t *testing.T) {
	dav := nextcloud.New(nextcloud.Config{BaseURL: "https://example.com", User: "svc", Password: "pw", Root: "项目"})
	if _, err := (&Depositor{DAV: dav}).PutToDir(context.Background(), "a", "b", "c.txt", nil); err == nil {
		t.Fatal("空内容应报错")
	}
}

func TestCleanFolder(t *testing.T) {
	cases := map[string]string{
		"":       DefaultFolder,
		"  ":     DefaultFolder,
		"需求分析":   "需求分析",
		"a/b":    "a·b",
		`a\b`:    "a·b",
		" .. / ": DefaultFolder,
	}
	for in, want := range cases {
		if got := CleanFolder(in); got != want {
			t.Fatalf("CleanFolder(%q)=%q，期望 %q", in, got, want)
		}
	}
}

func TestCleanName(t *testing.T) {
	cases := map[string]string{
		"\u0000a.txt":      "a.txt",
		"../../etc/passwd": "passwd",
		" 合同初稿.pdf ":       "合同初稿.pdf",
		"":                 "产出文件",
		"/":                "产出文件",
	}
	for in, want := range cases {
		if got := CleanName(in); got != want {
			t.Fatalf("CleanName(%q)=%q，期望 %q", in, got, want)
		}
	}
	if got := CleanName("a.txt"); strings.Contains(got, "/") {
		t.Fatalf("文件名仍含斜杠: %q", got)
	}
}
