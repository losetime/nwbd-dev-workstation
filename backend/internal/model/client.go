// Package model 是平台执行器的模型网关。
//
// 用 OpenAI 兼容的 Chat Completions 调用 OpenCode Go；只做一次请求，
// 不保存 prompt/响应，调用方负责把 token/费用写进 run。
package model

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Message 是对话的一条消息。
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Usage 是一次调用的计量。
type Usage struct {
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	AllowanceUSD     float64 `json:"allowance_usd"`
}

// Result 是模型输出。
type Result struct {
	Content string
	Usage   Usage
}

// Client 是模型网关客户端。
type Client struct {
	base  string
	key   string
	model string
	http  *http.Client
}

// New 构造客户端；base 例如 https://opencode.ai/inference/go。
// forceTLS12 用于某些 Docker 桥接网络下 TLS 1.3 握手超时的环境。
func New(base, key, model string, timeout time.Duration, forceTLS12 bool) *Client {
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if forceTLS12 {
		transport.TLSClientConfig = &tls.Config{MaxVersion: tls.VersionTLS12}
	}
	return &Client{
		base:  strings.TrimRight(base, "/"),
		key:   strings.TrimSpace(key),
		model: strings.TrimSpace(model),
		http:  &http.Client{Timeout: timeout, Transport: transport},
	}
}

// Enabled 判断是否配置了密钥。
func (c *Client) Enabled() bool {
	return c != nil && c.key != ""
}

// ModelName 返回当前模型名。
func (c *Client) ModelName() string {
	if c == nil {
		return ""
	}
	return c.model
}

// Chat 调用一次 Chat Completions。
func (c *Client) Chat(ctx context.Context, sessionID string, messages []Message, maxTokens int) (*Result, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("未配置模型 API Key")
	}
	payload := map[string]any{
		"model":       c.model,
		"messages":    messages,
		"temperature": 0.3,
	}
	if maxTokens > 0 {
		payload["max_tokens"] = maxTokens
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		chatCompletionsURL(c.base), bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "nwbd-dev-workstation-agent/1.0")
	if strings.TrimSpace(sessionID) != "" {
		req.Header.Set("x-opencode-session", sessionID)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("调用模型失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("读取模型响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("模型返回 %d: %s", resp.StatusCode, truncate(string(body), 400))
	}

	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int     `json:"prompt_tokens"`
			CompletionTokens int     `json:"completion_tokens"`
			Cost             float64 `json:"cost"`
			OpenCode         struct {
				Allowance float64 `json:"allowance"`
			} `json:"opencode"`
		} `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("模型响应格式异常: %w", err)
	}
	if out.Error != nil && out.Error.Message != "" {
		return nil, fmt.Errorf("模型错误: %s", out.Error.Message)
	}
	if len(out.Choices) == 0 {
		return nil, fmt.Errorf("模型没有返回内容")
	}
	content := strings.TrimSpace(out.Choices[0].Message.Content)
	if content == "" {
		return nil, fmt.Errorf("模型返回空内容")
	}
	return &Result{
		Content: content,
		Usage: Usage{
			PromptTokens:     out.Usage.PromptTokens,
			CompletionTokens: out.Usage.CompletionTokens,
			CostUSD:          out.Usage.Cost,
			AllowanceUSD:     out.Usage.OpenCode.Allowance,
		},
	}, nil
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// chatCompletionsURL 兼容两种 base：
//   - 平台网关 https://opencode.ai/inference/go → .../openai/v1/chat/completions
//   - 标准 OpenAI 兼容 https://.../compatible-mode/v1 → .../chat/completions
func chatCompletionsURL(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(strings.ToLower(base), "/v1") {
		return base + "/chat/completions"
	}
	return base + "/openai/v1/chat/completions"
}
