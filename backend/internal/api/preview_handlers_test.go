package api

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
	"time"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/preview"
)

func TestBuildPreviewURL(t *testing.T) {
	a := &API{
		cfg: config.Config{
			PublicBaseURL:   "https://app.example",
			PreviewBase:     "https://preview.example",
			PreviewFileBase: "https://files.example",
		},
		preview: preview.NewSigner("secret", time.Minute),
	}

	pv, raw, err := a.buildPreviewURL(preview.KindArtifact, "art_1", "需求 文档.docx")
	if err != nil {
		t.Fatalf("buildPreviewURL() error = %v", err)
	}
	if !strings.HasPrefix(raw, "https://files.example/api/public/files/") || !strings.HasSuffix(raw, ".docx") {
		t.Fatalf("raw = %q", raw)
	}
	if !strings.HasPrefix(pv, "https://preview.example/onlinePreview?url=") {
		t.Fatalf("preview url = %q", pv)
	}

	encoded := strings.TrimPrefix(pv, "https://preview.example/onlinePreview?url=")
	decoded, err := url.QueryUnescape(encoded)
	if err != nil {
		t.Fatalf("QueryUnescape() error = %v", err)
	}
	plain, err := base64.StdEncoding.DecodeString(decoded)
	if err != nil {
		t.Fatalf("base64 decode error = %v", err)
	}
	if string(plain) != raw {
		t.Fatalf("decoded = %q, want %q", string(plain), raw)
	}

	// 没有扩展名的文件不支持在线预览
	if _, _, err := a.buildPreviewURL(preview.KindPlan, "p1", "README"); err == nil {
		t.Fatal("无扩展名应返回错误")
	}
}
