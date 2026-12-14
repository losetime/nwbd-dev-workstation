package api

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"

	"nwbd-dev-workstation/internal/config"
)

// 外部文件直链（如采购部 MinIO 的比价表）浏览器点开只会下载，
// 要走 kkFileView 在线预览；这里校验地址拼装与编码方式。
func TestExternalPreviewURL(t *testing.T) {
	raw := "http://192.168.1.100:9000/nw-workbench-production/compare/XJ-2026-0001/cmp-15.xlsx"

	// 正常情况：与 buildPreviewURL 一致，先 Base64 再 URL 编码
	a := &API{cfg: config.Config{PreviewBase: "http://192.168.1.49:8012"}}
	got := a.externalPreviewURL(raw)
	const prefix = "http://192.168.1.49:8012/onlinePreview?url="
	if !strings.HasPrefix(got, prefix) {
		t.Fatalf("preview url = %q", got)
	}
	decoded, err := url.QueryUnescape(strings.TrimPrefix(got, prefix))
	if err != nil {
		t.Fatalf("QueryUnescape: %v", err)
	}
	plain, err := base64.StdEncoding.DecodeString(decoded)
	if err != nil {
		t.Fatalf("base64: %v", err)
	}
	if string(plain) != raw {
		t.Fatalf("decoded = %q, want %q", plain, raw)
	}

	// 未配置预览服务 → 空，前端回退为直链
	empty := &API{cfg: config.Config{}}
	if got := empty.externalPreviewURL(raw); got != "" {
		t.Errorf("未配置 PreviewBase 应返回空，got %q", got)
	}

	// 非 http/https 或空值 → 空，不把奇怪的 scheme 交给 kkFileView 去拉
	for _, bad := range []string{"", "   ", "ftp://example.com/a.xlsx", "javascript:alert(1)", "://nope"} {
		if got := a.externalPreviewURL(bad); got != "" {
			t.Errorf("非法输入 %q 应返回空，got %q", bad, got)
		}
	}
}
