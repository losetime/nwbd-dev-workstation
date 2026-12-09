package nextcloud

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(Config{BaseURL: srv.URL, User: "svc", Password: "pw", Root: "项目"})
}

func requireAuth(t *testing.T, r *http.Request) {
	t.Helper()
	user, pass, ok := r.BasicAuth()
	if !ok || user != "svc" || pass != "pw" {
		t.Fatalf("Basic Auth 不正确: %v %v %v", user, pass, ok)
	}
}

func TestExists(t *testing.T) {
	cases := []struct {
		status int
		want   bool
	}{{http.StatusMultiStatus, true}, {http.StatusNotFound, false}}

	for _, tc := range cases {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			requireAuth(t, r)
			if r.Method != "PROPFIND" || r.Header.Get("Depth") != "0" {
				t.Fatalf("请求不对: %s depth=%q", r.Method, r.Header.Get("Depth"))
			}
			if r.URL.Path != "/remote.php/dav/files/svc/项目/26HT100-测试/需求分析" {
				t.Fatalf("路径不对: %s", r.URL.Path)
			}
			w.WriteHeader(tc.status)
		})

		got, err := c.Exists(context.Background(), "26HT100-测试", "需求分析")
		if err != nil {
			t.Fatalf("Exists 返回错误: %v", err)
		}
		if got != tc.want {
			t.Fatalf("status=%d 期望 %v 实际 %v", tc.status, tc.want, got)
		}
	}
}

func TestMkdirIdempotent(t *testing.T) {
	for _, status := range []int{http.StatusCreated, http.StatusMethodNotAllowed} {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			requireAuth(t, r)
			if r.Method != "MKCOL" {
				t.Fatalf("方法不对: %s", r.Method)
			}
			w.WriteHeader(status)
		})
		if err := c.Mkdir(context.Background(), "项目", "待定-测试"); err != nil {
			t.Fatalf("status=%d 不应报错: %v", status, err)
		}
	}
}

func TestMkdirConflictMeansMissingParent(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
	})
	err := c.Mkdir(context.Background(), "项目", "待定-测试")
	if err == nil || !strings.Contains(err.Error(), "父目录不存在") {
		t.Fatalf("期望父目录错误，实际 %v", err)
	}
}

func TestMoveSetsDestination(t *testing.T) {
	var destination string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r)
		if r.Method != "MOVE" {
			t.Fatalf("方法不对: %s", r.Method)
		}
		destination = r.Header.Get("Destination")
		w.WriteHeader(http.StatusCreated)
	})

	if err := c.Move(context.Background(),
		[]string{"待定-测试"}, []string{"26HT100-测试"}); err != nil {
		t.Fatalf("Move 失败: %v", err)
	}
	want := c.filesURL("26HT100-测试")
	if destination != want {
		t.Fatalf("Destination 不对: %q != %q", destination, want)
	}
	if !strings.Contains(destination, "%E9%A1%B9%E7%9B%AE") {
		t.Fatalf("Destination 未转义: %q", destination)
	}
}

func TestPutSendsBodyAndLength(t *testing.T) {
	const body = "hello nextcloud"
	var got string
	var length int64
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r)
		raw, _ := io.ReadAll(r.Body)
		got = string(raw)
		length = r.ContentLength
		w.WriteHeader(http.StatusCreated)
	})

	if err := c.Put(context.Background(), strings.NewReader(body), int64(len(body)), "项目", "a", "b.txt"); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	if got != body || length != int64(len(body)) {
		t.Fatalf("body=%q length=%d", got, length)
	}
}

func TestLinkEncodesPath(t *testing.T) {
	c := New(Config{BaseURL: "https://files.example.com/", User: "svc", Password: "pw", Root: "项目"})
	link := c.Link("26HT100-测试")
	want := "https://files.example.com/index.php/apps/files/?dir=%2F%E9%A1%B9%E7%9B%AE%2F26HT100-%E6%B5%8B%E8%AF%95"
	if link != want {
		t.Fatalf("link=%q want=%q", link, want)
	}
}

func TestListParsesMultiStatus(t *testing.T) {
	raw := []byte(`<?xml version="1.0"?>
<d:multistatus xmlns:d="DAV:">
  <d:response>
    <d:href>/remote.php/dav/files/svc/%E9%A1%B9%E7%9B%AE/%E5%90%88%E5%90%8C.pdf</d:href>
    <d:propstat><d:prop>
      <d:getcontentlength>1024</d:getcontentlength>
      <d:getcontenttype>application/pdf</d:getcontenttype>
      <d:getlastmodified>Wed, 09 Dec 2026 08:00:00 GMT</d:getlastmodified>
      <d:resourcetype/>
    </d:prop></d:propstat>
  </d:response>
  <d:response>
    <d:href>/remote.php/dav/files/svc/%E9%A1%B9%E7%9B%AE/sub/</d:href>
    <d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop></d:propstat>
  </d:response>
</d:multistatus>`)

	items := parseMultiStatus(raw, "svc")
	if len(items) != 2 {
		t.Fatalf("解析出 %d 项", len(items))
	}
	if items[0].Name != "合同.pdf" || items[0].Size != 1024 || items[0].IsDir {
		t.Fatalf("文件项不对: %+v", items[0])
	}
	if items[0].Modified.IsZero() {
		t.Fatalf("修改时间未解析")
	}
	if !items[1].IsDir || items[1].Name != "sub" {
		t.Fatalf("目录项不对: %+v", items[1])
	}
}
