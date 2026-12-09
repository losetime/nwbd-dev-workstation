//go:build manual

package nextcloud_test

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"nwbd-dev-workstation/internal/nextcloud"
)

// TestLive 是手动联调用的冒烟测试，需要真实 Nextcloud 服务账号：
//
//	$env:NC_URL="https://files.workbench.nwbd.net"
//	$env:NC_USER="nwbd-dev-ws"
//	$env:NC_PASS="<app password>"
//	$env:NC_ROOT="项目"
//	go test -tags manual -run TestLive ./internal/nextcloud -v
func TestLive(t *testing.T) {
	base := strings.TrimRight(os.Getenv("NC_URL"), "/")
	user := os.Getenv("NC_USER")
	pass := os.Getenv("NC_PASS")
	root := strings.TrimSpace(os.Getenv("NC_ROOT"))
	if root == "" {
		root = "项目"
	}
	if base == "" || user == "" || pass == "" {
		t.Skip("未设置 NC_URL / NC_USER / NC_PASS")
	}

	ctx := context.Background()
	c := nextcloud.New(nextcloud.Config{BaseURL: base, User: user, Password: pass, Root: root})
	if !c.Enabled() {
		t.Fatal("客户端未启用")
	}

	const dir = "_dsh-go-selftest"
	dirURL := base + "/remote.php/dav/files/" + url.PathEscape(user) + "/" +
		url.PathEscape(root) + "/" + url.PathEscape(dir)
	cleanup := func() {
		req, _ := http.NewRequest(http.MethodDelete, dirURL, nil)
		req.SetBasicAuth(user, pass)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
		req, _ = http.NewRequest(http.MethodDelete, base+"/remote.php/dav/trashbin/"+url.PathEscape(user)+"/trash", nil)
		req.SetBasicAuth(user, pass)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	if err := c.Mkdir(ctx, dir); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if err := c.Mkdir(ctx, dir, "需求分析"); err != nil {
		t.Fatalf("建子目录失败: %v", err)
	}
	if ok, err := c.Exists(ctx, dir, "需求分析"); err != nil || !ok {
		t.Fatalf("Exists=%v err=%v", ok, err)
	}
	if ok, err := c.Exists(ctx, dir, "不存在"); err != nil || ok {
		t.Fatalf("不存在目录 Exists=%v err=%v", ok, err)
	}
	if err := c.Put(ctx, strings.NewReader("hello nextcloud"), 15, dir, "需求分析", "a.txt"); err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	if err := c.Move(ctx, []string{dir}, []string{dir + "-2"}); err != nil {
		t.Fatalf("改名失败: %v", err)
	}
	if ok, err := c.Exists(ctx, dir+"-2", "需求分析", "a.txt"); err != nil || !ok {
		t.Fatalf("改名后文件丢失 ok=%v err=%v", ok, err)
	}
	if link := c.Link("26HT100-测试"); !strings.Contains(link, url.QueryEscape("/"+root)) {
		t.Fatalf("链接未编码: %s", link)
	}
}
