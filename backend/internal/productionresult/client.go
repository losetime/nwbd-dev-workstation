// Package productionresult 把研发工作台的比价结论回传生产部工作台。
//
// 契约见「docs/生产部-比价结果回传对接.md」：
// POST {base}/api/xjbj/rd-result，请求体带 appId/appSecret/eventId/decision/note；
// 成功是 HTTP 200 且响应体 code 为数字 0（不是本系统惯用的字符串 code）。
// 对同一 eventId 的结论只生效一次，超时可原样重试（duplicate=true 也视为成功）。
package productionresult

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// DecisionAgree 同意本次比价。
	DecisionAgree = "agree"
	// DecisionOpinion 有意见，生产部按意见重新询价。
	DecisionOpinion = "opinion"

	// noteMaxLen 意见正文上限（对方限制 2000 字）。
	noteMaxLen = 2000
	// defaultTimeout 出站超时：超时后对方可能已受理，按幂等规则原样重试即可。
	defaultTimeout = 10 * time.Second
)

// Config 出站配置；BaseURL/AppID/AppSecret 任一为空即视为未启用。
type Config struct {
	BaseURL   string
	AppID     string
	AppSecret string
	Timeout   time.Duration
}

// Result 回传受理结果（对应对方响应的 data）。
type Result struct {
	EventID   string `json:"eventId"`
	Decision  string `json:"decision"`
	Status    string `json:"status"`
	Duplicate bool   `json:"duplicate"`
	Message   string `json:"message"`
}

// Error 是对方返回的业务 / 协议错误，保留 HTTP 状态码与对方 code，便于映射成用户可读提示。
type Error struct {
	HTTPStatus int
	Code       int
	Message    string
}

func (e *Error) Error() string {
	return fmt.Sprintf("比价结果回传失败（HTTP %d, code=%d）：%s", e.HTTPStatus, e.Code, e.Message)
}

// Client 负责一次比价结论回传。
type Client struct {
	base   string
	appID  string
	secret string
	http   *http.Client
}

// New 构造客户端；配置不全时 Enabled() 为 false，调用方据此给出「未配置」提示。
func New(cfg Config) *Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &Client{
		base:   strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		appID:  strings.TrimSpace(cfg.AppID),
		secret: strings.TrimSpace(cfg.AppSecret),
		http:   &http.Client{Timeout: timeout},
	}
}

// Enabled 地址与凭据齐全才启用。
func (c *Client) Enabled() bool {
	return c != nil && c.base != "" && c.appID != "" && c.secret != ""
}

// SendResult 回传一次比价结论。decision 只接受 agree / opinion；
// note 仅 opinion 需要，按 2000 字截断。duplicate=true 也返回 nil（对方已受理，视为成功）。
func (c *Client) SendResult(ctx context.Context, eventId, decision, note string) (*Result, error) {
	if !c.Enabled() {
		return nil, &Error{
			HTTPStatus: http.StatusServiceUnavailable,
			Code:       1312,
			Message:    "比价结果回传未配置（缺少生产部地址或凭据）",
		}
	}
	eventId = strings.TrimSpace(eventId)
	decision = strings.ToLower(strings.TrimSpace(decision))
	if eventId == "" {
		return nil, &Error{HTTPStatus: http.StatusBadRequest, Code: 400, Message: "缺少 eventId"}
	}
	if decision != DecisionAgree && decision != DecisionOpinion {
		return nil, &Error{HTTPStatus: http.StatusBadRequest, Code: 1311, Message: "decision 只能是 agree 或 opinion"}
	}
	note = trimNote(note)
	if decision == DecisionOpinion && note == "" {
		return nil, &Error{HTTPStatus: http.StatusBadRequest, Code: 1311, Message: "给出反馈意见时，意见正文不能为空"}
	}

	body := map[string]string{
		"appId":     c.appID,
		"appSecret": c.secret,
		"eventId":   eventId,
		"decision":  decision,
	}
	if decision == DecisionOpinion {
		body["note"] = note
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/xjbj/rd-result", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("回传生产部网络错误（可重试）：%w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("读取回传响应失败：%w", err)
	}
	// 对方的 code 是数字；兼容被包成字符串的写法。
	var envelope struct {
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, &Error{
			HTTPStatus: resp.StatusCode,
			Code:       resp.StatusCode,
			Message:    "生产部返回了无法解析的响应",
		}
	}
	code, err := parseCode(envelope.Code)
	if err != nil {
		return nil, &Error{
			HTTPStatus: resp.StatusCode,
			Code:       resp.StatusCode,
			Message:    "生产部返回了无法识别的 code",
		}
	}
	if resp.StatusCode != http.StatusOK || code != 0 {
		message := strings.TrimSpace(envelope.Message)
		if message == "" {
			message = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return nil, &Error{HTTPStatus: resp.StatusCode, Code: code, Message: message}
	}

	var result Result
	if len(envelope.Data) > 0 {
		_ = json.Unmarshal(envelope.Data, &result)
	}
	if result.EventID == "" {
		result.EventID = eventId
	}
	if result.Decision == "" {
		result.Decision = decision
	}
	return &result, nil
}

// parseCode 解析响应里的 code：数字或带引号的数字都接受。
func parseCode(raw json.RawMessage) (int, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return 0, fmt.Errorf("missing code")
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return 0, err
		}
		trimmed = []byte(strings.TrimSpace(s))
	}
	return strconv.Atoi(string(trimmed))
}

// trimNote 截断意见正文，按字符截断，避免切在多字节字符中间。
func trimNote(note string) string {
	note = strings.TrimSpace(note)
	runes := []rune(note)
	if len(runes) <= noteMaxLen {
		return note
	}
	return string(runes[:noteMaxLen])
}
