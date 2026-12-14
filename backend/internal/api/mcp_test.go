package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"nwbd-dev-workstation/internal/config"
)

func decodeManifest(t *testing.T, body []byte) mcpManifest {
	t.Helper()
	var envelope struct {
		Code string      `json:"code"`
		Data mcpManifest `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("解析响应失败：%v", err)
	}
	if envelope.Code != "OK" {
		t.Fatalf("code = %q, want OK", envelope.Code)
	}
	return envelope.Data
}

func TestMcpManifestUsesPublicBaseURL(t *testing.T) {
	a := &API{cfg: config.Config{PublicBaseURL: "https://devpm.example.com/", NwaiVersion: "0.2.0"}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/mcp/manifest", nil)
	a.mcpManifest(rec, req)

	manifest := decodeManifest(t, rec.Body.Bytes())
	if manifest.Schema != "nwbd.mcp-connect/v1" || manifest.Name != "nwbd" || manifest.Transport != "stdio" {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	if manifest.Platform != "https://devpm.example.com" {
		t.Fatalf("platform = %q", manifest.Platform)
	}
	if manifest.Version != "0.2.0" {
		t.Fatalf("version = %q", manifest.Version)
	}
	if manifest.Install.URL != "https://devpm.example.com/install/nwai-windows.zip" {
		t.Fatalf("install url = %q", manifest.Install.URL)
	}
	if len(manifest.Launch.Args) != 2 || manifest.Launch.Args[0] != "--platform" {
		t.Fatalf("launch args = %v", manifest.Launch.Args)
	}
	if manifest.Launch.Args[1] != manifest.Platform {
		t.Fatalf("launch platform = %q, want %q", manifest.Launch.Args[1], manifest.Platform)
	}
	if manifest.Launch.Command != `%LOCALAPPDATA%\nwbd\nwai\bin\nwbd-mcp.cmd` {
		t.Fatalf("launch command = %q", manifest.Launch.Command)
	}
	if len(manifest.Notes) == 0 {
		t.Fatal("notes 不应为空")
	}
}

func TestMcpManifestFallsBackToRequestHost(t *testing.T) {
	a := &API{cfg: config.Config{}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8090/api/mcp/manifest", nil)
	req.Host = "127.0.0.1:8090"
	a.mcpManifest(rec, req)

	manifest := decodeManifest(t, rec.Body.Bytes())
	if manifest.Platform != "http://127.0.0.1:8090" {
		t.Fatalf("platform = %q", manifest.Platform)
	}
	if manifest.Version != "0.1.0" {
		t.Fatalf("version = %q", manifest.Version)
	}
}

func TestMcpManifestIsPublic(t *testing.T) {
	if !isPublicPath("/api/mcp/manifest") {
		t.Fatal("/api/mcp/manifest 应免登录")
	}
}
