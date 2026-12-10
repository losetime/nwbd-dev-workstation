// Package dingtalk 封装钉钉开放平台调用（登录、通讯录、管理员）。
package dingtalk

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"nwbd-dev-workstation/internal/config"
)

// Client 负责取 access_token 与调用钉钉接口。
type Client struct {
	cfg  config.Config
	http *http.Client

	mu          sync.Mutex
	token       string
	expiresUnix int64
}

// maxTokenTTL 限制 token 的本地缓存时长。
//
// 钉钉 token 有效期 2 小时，但容器（Docker Desktop / WSL2）休眠时 Go 的单调时钟
// 会跟着暂停，唤醒后按单调时钟判断会以为旧 token 还没过期，导致持续用失效 token
// 调接口（errcode=88 subcode=40014）。因此这里统一用墙上时钟，并把缓存压到 30 分钟。
const maxTokenTTL = 30 * time.Minute

// APIError 是钉钉 oapi 返回的业务错误，保留 errcode 供上层区分原因。
type APIError struct {
	Code int
	Msg  string
}

func (e *APIError) Error() string {
	if e.Msg == "" {
		return fmt.Sprintf("钉钉接口返回错误（errcode=%d）", e.Code)
	}
	return fmt.Sprintf("%s（errcode=%d）", e.Msg, e.Code)
}

// TokenInvalid 表示错误原因是 access_token 失效。
func (e *APIError) TokenInvalid() bool { return isTokenInvalid(e.Code, e.Msg) }

// isTokenInvalid 识别 access_token 失效类错误。
// 钉钉 oapi 用 errcode=88 包一层，真正的 subcode 在 errmsg 里（如 40014）。
func isTokenInvalid(code int, msg string) bool {
	switch code {
	case 40014, 40001, 33001:
		return true
	case 88:
		return strings.Contains(msg, "40014") ||
			strings.Contains(msg, "40001") ||
			strings.Contains(msg, "不合法的access_token") ||
			strings.Contains(msg, "InvalidAuthentication")
	}
	return false
}

// NewClient 构造客户端。
func NewClient(cfg config.Config) *Client {
	return &Client{
		cfg:  cfg,
		http: &http.Client{Timeout: cfg.DingTalkTimeout},
	}
}

// AccessToken 取应用级 token，进程内缓存并提前 1 分钟过期。
func (c *Client) AccessToken(ctx context.Context, force bool) (string, error) {
	if !c.cfg.HasDingTalkCredentials() {
		return "", fmt.Errorf("未配置钉钉应用凭据")
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now().Unix()
	if !force && c.token != "" && now < c.expiresUnix {
		return c.token, nil
	}

	endpoint := c.cfg.DingTalkOAPIBase + "/gettoken?appkey=" + url.QueryEscape(c.cfg.DingTalkClientID) +
		"&appsecret=" + url.QueryEscape(c.cfg.DingTalkClientSecret)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("无法访问钉钉开放平台: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}

	var payload struct {
		ErrCode     int    `json:"errcode"`
		ErrMsg      string `json:"errmsg"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("钉钉鉴权响应无法解析: %w", err)
	}
	if payload.ErrCode != 0 || payload.AccessToken == "" {
		return "", fmt.Errorf("钉钉鉴权失败: %s", payload.ErrMsg)
	}

	c.token = payload.AccessToken
	ttl := payload.ExpiresIn
	if ttl <= 0 {
		ttl = 7200
	}
	if ttl > int(maxTokenTTL/time.Second) {
		ttl = int(maxTokenTTL / time.Second)
	}
	c.expiresUnix = now + int64(ttl) - 60
	return c.token, nil
}

// postOAPI 调用旧版 OpenAPI（access_token 走 query）。
// token 失效时会强制刷新一次并重试。
func (c *Client) postOAPI(ctx context.Context, path, token string, body any, out any) error {
	raw, err := c.postOAPIRaw(ctx, path, token, body)
	if err != nil {
		return err
	}

	var probe struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	_ = json.Unmarshal(raw, &probe)
	if isTokenInvalid(probe.ErrCode, probe.ErrMsg) {
		fresh, ferr := c.AccessToken(ctx, true)
		if ferr == nil && fresh != "" && fresh != token {
			if raw, err = c.postOAPIRaw(ctx, path, fresh, body); err != nil {
				return err
			}
		}
	}

	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("解析钉钉响应失败: %w", err)
	}
	return nil
}

func (c *Client) postOAPIRaw(ctx context.Context, path, token string, body any) ([]byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	endpoint := c.cfg.DingTalkOAPIBase + path + "?access_token=" + url.QueryEscape(token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("调用钉钉接口失败: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("钉钉接口 HTTP %d: %s", resp.StatusCode, summarize(raw))
	}
	return raw, nil
}

// summarize 截断响应体，避免把长错误写进日志。
func summarize(body []byte) string {
	text := strings.TrimSpace(string(body))
	if len([]rune(text)) > 300 {
		return string([]rune(text)[:300]) + "…"
	}
	return text
}
