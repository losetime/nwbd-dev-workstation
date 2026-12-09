package filedir

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"nwbd-dev-workstation/internal/nextcloud"
)

func TestBuildDirectoryName(t *testing.T) {
	cases := []struct {
		code, name string
		want       string
		secret     bool
	}{
		{"26HT100-测试", "办公信息系统升级改造", "26HT100-测试-办公信息系统升级改造", false},
		{"", "软件开发项目", "待定-软件开发项目", false},
		{"   ", "软件开发项目", "待定-软件开发项目", false},
		{"26HT066-仿真模型*", "仿真合同", "26HT066-仿真模型-仿真合同", true},
		{"26HT001", "涉密合同*", "26HT001-涉密合同", true},
		{`26/HT:001`, `A<B>C?"D"|E*F`, "26·HT·001-A·B·C·D·E·F", false},
		{"测试", "软件开发项目", "测试-软件开发项目", false},
		{"", "", "待定", false},
	}

	for _, tc := range cases {
		got, secret := BuildDirectoryName(tc.code, tc.name)
		if got != tc.want {
			t.Fatalf("BuildDirectoryName(%q,%q)=%q，期望 %q", tc.code, tc.name, got, tc.want)
		}
		if secret != tc.secret {
			t.Fatalf("BuildDirectoryName(%q,%q) secret=%v，期望 %v", tc.code, tc.name, secret, tc.secret)
		}
	}
}

func TestBuildDirectoryNameTruncates(t *testing.T) {
	long := strings.Repeat("长", 200)
	got, _ := BuildDirectoryName("26HT999", long)
	if len([]rune(got)) > MaxDirNameLength {
		t.Fatalf("长度 %d 超过上限", len([]rune(got)))
	}
	if strings.HasSuffix(got, " ") || strings.HasSuffix(got, ".") {
		t.Fatalf("截断后结尾不干净: %q", got)
	}
}

func TestEnsureCreatesProjectAndFolders(t *testing.T) {
	var mu sync.Mutex
	var paths []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "MKCOL" {
			t.Fatalf("方法不对: %s", r.Method)
		}
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	dav := nextcloud.New(nextcloud.Config{BaseURL: srv.URL, User: "svc", Password: "pw", Root: "项目"})
	created, err := Ensure(context.Background(), dav, "26HT100-测试")
	if err != nil {
		t.Fatalf("Ensure 失败: %v", err)
	}
	if created != len(Folders) {
		t.Fatalf("创建 %d 个目录，期望 %d", created, len(Folders))
	}
	if len(paths) != len(Folders)+1 {
		t.Fatalf("请求 %d 次，期望 %d", len(paths), len(Folders)+1)
	}
	if paths[0] != "/remote.php/dav/files/svc/项目/26HT100-测试" {
		t.Fatalf("项目目录路径不对: %s", paths[0])
	}
	if paths[1] != "/remote.php/dav/files/svc/项目/26HT100-测试/售前与合同签订" {
		t.Fatalf("子目录路径不对: %s", paths[1])
	}
}

func TestEnsureRejectsEmptyName(t *testing.T) {
	dav := nextcloud.New(nextcloud.Config{BaseURL: "https://example.com", User: "svc", Password: "pw", Root: "项目"})
	if _, err := Ensure(context.Background(), dav, "  "); err == nil {
		t.Fatal("空目录名应报错")
	}
}

func TestRename(t *testing.T) {
	var destination string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "MOVE" {
			t.Fatalf("方法不对: %s", r.Method)
		}
		destination = r.Header.Get("Destination")
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	dav := nextcloud.New(nextcloud.Config{BaseURL: srv.URL, User: "svc", Password: "pw", Root: "项目"})
	if err := Rename(context.Background(), dav, "待定-测试", "26HT100-测试"); err != nil {
		t.Fatalf("Rename 失败: %v", err)
	}
	if !strings.HasSuffix(destination, "/26HT100-%E6%B5%8B%E8%AF%95") {
		t.Fatalf("Destination 不对: %s", destination)
	}
}
