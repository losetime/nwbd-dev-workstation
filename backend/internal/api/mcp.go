package api

import (
	"net/http"
	"strings"
)

// mcpManifest 是给 MCP Agent 的通用连接清单（nwbd.mcp-connect/v1）。
// 用户把这段 JSON 复制给支持 MCP 的 Agent，由 Agent 自行安装并注册本地 stdio 服务。
type mcpManifest struct {
	Schema    string     `json:"schema"`
	Name      string     `json:"name"`
	Platform  string     `json:"platform"`
	Transport string     `json:"transport"`
	Version   string     `json:"version"`
	Install   mcpInstall `json:"install"`
	Launch    mcpLaunch  `json:"launch"`
	Notes     []string   `json:"notes"`
}

type mcpInstall struct {
	Type   string `json:"type"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

type mcpLaunch struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

// publicBaseURL 优先用配置的对外地址；未配置时回退到本次请求的 Host，
// 这样本地开发（127.0.0.1:8090）与线上（PublicBaseURL）都能生成正确的清单。
func (a *API) publicBaseURL(r *http.Request) string {
	if base := strings.TrimRight(strings.TrimSpace(a.cfg.PublicBaseURL), "/"); base != "" {
		return base
	}
	if r == nil {
		return ""
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); forwarded != "" {
		scheme = strings.Split(forwarded, ",")[0]
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return ""
	}
	return scheme + "://" + host
}

// GET /api/mcp/manifest 返回无需登录的通用连接清单（不包含任何令牌）。
func (a *API) mcpManifest(w http.ResponseWriter, r *http.Request) {
	base := a.publicBaseURL(r)
	version := strings.TrimSpace(a.cfg.NwaiVersion)
	if version == "" {
		version = "0.1.0"
	}
	manifest := mcpManifest{
		Schema:    "nwbd.mcp-connect/v1",
		Name:      "nwbd",
		Platform:  base,
		Transport: "stdio",
		Version:   version,
		Install: mcpInstall{
			Type: "zip",
			URL:  base + "/install/nwai-windows.zip",
		},
		Launch: mcpLaunch{
			Command: "%LOCALAPPDATA%\\nwbd\\nwai\\bin\\nwbd-mcp.cmd",
			Args:    []string{"--platform", base},
		},
		Notes: []string{
			"复制本清单给支持 MCP 的 Agent，让它按自身配置格式安装并注册 nwbd MCP。",
			"首次使用调用 auth_start 完成浏览器授权，再用 auth_status 确认登录。",
			"任务执行由宿主 Agent 自己完成，MCP 只负责登录、项目绑定、任务包拉取与产出提交。",
		},
	}
	writeOK(w, manifest)
}
