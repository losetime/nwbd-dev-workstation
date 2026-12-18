package oa

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultBaseURL 是总体工作台对外基址。
	DefaultBaseURL = "https://workbench.nwbd.net"
	// DefaultWorkspace 是研发部工作台在总体登记的 code。
	DefaultWorkspace = "rd"
)

// Options 是客户端构造参数。
type Options struct {
	BaseURL        string
	AppID          string
	AppSecret      string
	Workspace      string
	ConnectTimeout time.Duration
	ReadTimeout    time.Duration
	Log            *slog.Logger
	// HTTPClient 可选，测试或特殊网络环境可注入；不传则按超时参数构造。
	HTTPClient *http.Client
}

// Client 是总体工作台 API 客户端。并发安全。
type Client struct {
	baseURL   string
	appID     string
	appSecret string
	workspace string
	http      *http.Client
	log       *slog.Logger
}

// NewClient 构造客户端。
func NewClient(opts Options) *Client {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	connect := opts.ConnectTimeout
	if connect <= 0 {
		connect = 5 * time.Second
	}
	read := opts.ReadTimeout
	if read <= 0 {
		read = 10 * time.Second
	}
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		transport := &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   connect,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   connect,
			ResponseHeaderTimeout: read,
			IdleConnTimeout:       60 * time.Second,
			MaxIdleConns:          32,
			MaxIdleConnsPerHost:   16,
		}
		httpClient = &http.Client{
			Transport: transport,
			Timeout:   connect + read,
		}
	}
	workspace := strings.TrimSpace(opts.Workspace)
	if workspace == "" {
		workspace = DefaultWorkspace
	}
	return &Client{
		baseURL:   base,
		appID:     strings.TrimSpace(opts.AppID),
		appSecret: strings.TrimSpace(opts.AppSecret),
		workspace: workspace,
		http:      httpClient,
		log:       log,
	}
}

// BaseURL 返回客户端基址。
func (c *Client) BaseURL() string { return c.baseURL }

// Workspace 返回登记的工作台 code。
func (c *Client) Workspace() string { return c.workspace }

// HasCredentials 判断是否配置了 appId + appSecret。
func (c *Client) HasCredentials() bool {
	return strings.TrimSpace(c.appID) != "" && strings.TrimSpace(c.appSecret) != ""
}

// APIError 是总体工作台调用错误，携带 HTTP 状态、业务 code 与 traceId。
type APIError struct {
	HTTPStatus int
	Code       int
	Message    string
	TraceID    string
	// Network 为 true 表示连接失败/超时；Malformed 为 true 表示 2xx 但响应无法解析。
	Network   bool
	Timeout   bool
	Malformed bool
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("总体工作台调用失败：status=%d code=%d message=%s traceId=%s",
		e.HTTPStatus, e.Code, e.Message, e.TraceID)
}

// IsRetryable 仅网络错误与 5xx 可重试（tasks/create、tasks/report 由发件箱重试）。
func (e *APIError) IsRetryable() bool {
	if e == nil {
		return false
	}
	if e.Network || e.Malformed {
		return e.Network
	}
	status := e.EffectiveStatus()
	return status >= 500 || status == 0
}

// EffectiveStatus 返回按业务 code/100 推导后的 HTTP 语义状态。
func (e *APIError) EffectiveStatus() int {
	if e == nil {
		return 0
	}
	if e.HTTPStatus > 0 {
		return e.HTTPStatus
	}
	return 0
}

// AsAPIError 把错误转成 *APIError。
func AsAPIError(err error) (*APIError, bool) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}
	return nil, false
}

type rawEnvelope struct {
	Code      int             `json:"code"`
	Message   string          `json:"message"`
	Data      json.RawMessage `json:"data"`
	TraceID   string          `json:"traceId"`
	Timestamp int64           `json:"timestamp"`
}

func newTraceID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("%016x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}

// post 统一 POST JSON：自动附凭据、X-Trace-Id、解析 R 信封并做错误映射。
func (c *Client) post(ctx context.Context, endpoint string, payload any, out any) error {
	body := map[string]any{}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("序列化总体请求失败：%w", err)
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return fmt.Errorf("序列化总体请求失败：%w", err)
		}
	}
	body["appId"] = c.appID
	body["appSecret"] = c.appSecret
	encoded, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("序列化总体请求失败：%w", err)
	}

	traceID := newTraceID()
	url := c.baseURL + endpoint
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(encoded))
	if err != nil {
		return &APIError{Message: "构造总体工作台请求失败", TraceID: traceID}
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Trace-Id", traceID)

	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		apiErr := &APIError{Message: "总体工作台网络不可用", TraceID: traceID, Network: true}
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			apiErr.Timeout = true
			apiErr.Message = "总体工作台请求超时"
		}
		c.log.Warn("总体工作台调用失败", "endpoint", endpoint, "trace_id", traceID,
			"duration_ms", time.Since(start).Milliseconds(), "error", apiErr.Message)
		return apiErr
	}
	defer resp.Body.Close()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if readErr != nil {
		apiErr := &APIError{Message: "读取总体工作台响应失败", TraceID: traceID, Network: true}
		if errors.Is(readErr, context.DeadlineExceeded) || isTimeout(readErr) {
			apiErr.Timeout = true
			apiErr.Message = "总体工作台请求超时"
		}
		c.log.Warn("读取总体工作台响应失败", "endpoint", endpoint, "trace_id", traceID, "error", readErr.Error())
		return apiErr
	}

	respTraceID := strings.TrimSpace(resp.Header.Get("X-Trace-Id"))
	if respTraceID == "" {
		respTraceID = traceID
	}
	var env rawEnvelope
	parseErr := json.Unmarshal(raw, &env)
	if parseErr != nil {
		apiErr := &APIError{
			HTTPStatus: resp.StatusCode,
			Message:    fmt.Sprintf("总体工作台返回了无法解析的响应（HTTP %d）", resp.StatusCode),
			TraceID:    respTraceID,
			Malformed:  true,
		}
		if resp.StatusCode >= 400 {
			apiErr.Malformed = false
			apiErr.Message = fmt.Sprintf("总体工作台返回错误（HTTP %d）", resp.StatusCode)
		}
		c.log.Warn("总体工作台响应解析失败", "endpoint", endpoint, "http_status", resp.StatusCode,
			"trace_id", respTraceID, "duration_ms", time.Since(start).Milliseconds())
		return apiErr
	}
	if value := strings.TrimSpace(env.TraceID); value != "" {
		respTraceID = value
	}

	if resp.StatusCode >= 400 || env.Code != 0 {
		status := resp.StatusCode
		if env.Code > 0 {
			derived := env.Code / 100
			if derived >= 400 && derived <= 599 {
				status = derived
			}
		}
		if status < 400 && env.Code == 0 {
			status = resp.StatusCode
		}
		message := strings.TrimSpace(env.Message)
		if message == "" {
			if resp.StatusCode >= 400 {
				message = fmt.Sprintf("总体工作台返回错误（HTTP %d）", resp.StatusCode)
			} else {
				message = "总体工作台调用失败"
			}
		}
		apiErr := &APIError{
			HTTPStatus: status,
			Code:       env.Code,
			Message:    message,
			TraceID:    respTraceID,
		}
		c.log.Warn("总体工作台返回业务错误", "endpoint", endpoint, "http_status", resp.StatusCode,
			"code", env.Code, "status", status, "trace_id", respTraceID,
			"duration_ms", time.Since(start).Milliseconds(), "message", message)
		return apiErr
	}

	if out != nil {
		if len(env.Data) == 0 || string(env.Data) == "null" {
			apiErr := &APIError{
				HTTPStatus: resp.StatusCode,
				Message:    "总体工作台响应缺少 data",
				TraceID:    respTraceID,
				Malformed:  true,
			}
			c.log.Warn("总体工作台响应缺少 data", "endpoint", endpoint, "trace_id", respTraceID)
			return apiErr
		}
		if err := json.Unmarshal(env.Data, out); err != nil {
			apiErr := &APIError{
				HTTPStatus: resp.StatusCode,
				Message:    "总体工作台响应 data 格式异常",
				TraceID:    respTraceID,
				Malformed:  true,
			}
			c.log.Warn("总体工作台响应 data 解析失败", "endpoint", endpoint, "trace_id", respTraceID, "error", err.Error())
			return apiErr
		}
	}

	c.log.Info("总体工作台调用成功", "endpoint", endpoint, "http_status", resp.StatusCode,
		"trace_id", respTraceID, "duration_ms", time.Since(start).Milliseconds())
	return nil
}

func isTimeout(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "timeout") || strings.Contains(text, "deadline exceeded")
}

// Exchange 消费正向票据换取身份与能力视图。
func (c *Client) Exchange(ctx context.Context, ticket string) (*SsoIdentityVo, error) {
	var out SsoIdentityVo
	if err := c.post(ctx, "/api/sso/exchange", map[string]any{"ticket": strings.TrimSpace(ticket)}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// IdentityResolve 用钉钉 userid 解析总体身份与能力视图。
func (c *Client) IdentityResolve(ctx context.Context, dingtalkUserID string) (*SsoIdentityVo, error) {
	var out SsoIdentityVo
	if err := c.post(ctx, "/api/sso/identity/resolve", map[string]any{"dingtalkUserId": strings.TrimSpace(dingtalkUserID)}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// IssueTicket 为指定 staffId 领取回跳总体的反向票。
func (c *Client) IssueTicket(ctx context.Context, staffID string) (*SsoTicketVo, error) {
	var out SsoTicketVo
	if err := c.post(ctx, "/api/sso/tickets/issue", map[string]any{"staffId": strings.TrimSpace(staffID)}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Check 调用总体写操作实时权限判定。不缓存、不重试。
func (c *Client) Check(ctx context.Context, input CheckInput) (*CheckResult, error) {
	var out CheckResult
	if err := c.post(ctx, "/api/sso/check", input, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReportCapabilities 全量上报能力清单（不传 workspace）。
func (c *Client) ReportCapabilities(ctx context.Context, caps []Capability) (*CapabilityReportVo, error) {
	payload := map[string]any{"capabilities": caps}
	var out CapabilityReportVo
	if err := c.post(ctx, "/api/sso/capabilities/report", payload, &out); err != nil {
		return nil, err
	}
	if out.Added == nil {
		out.Added = []string{}
	}
	if out.Changed == nil {
		out.Changed = []string{}
	}
	if out.Unchanged == nil {
		out.Unchanged = []string{}
	}
	if out.Drift == nil {
		out.Drift = []CapabilityDrift{}
	}
	return &out, nil
}

// TasksCreate 在总体登记部门任务。重试由调用方（发件箱）复用同一 requestId。
func (c *Client) TasksCreate(ctx context.Context, input TaskCreateInput) (*TaskVo, error) {
	var out TaskVo
	if err := c.post(ctx, "/api/sso/tasks/create", input, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TasksReport 回传进度/状态。重试由调用方（发件箱）复用同一 requestId。
func (c *Client) TasksReport(ctx context.Context, input TaskReportInput) (*TaskVo, error) {
	var out TaskVo
	if err := c.post(ctx, "/api/sso/tasks/report", input, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TasksLogs 查询总体任务日志时间线（倒序，最新在前）。
func (c *Client) TasksLogs(ctx context.Context, code string) ([]TaskLogVo, error) {
	var out []TaskLogVo
	if err := c.post(ctx, "/api/sso/tasks/logs", map[string]any{"code": strings.TrimSpace(code)}, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []TaskLogVo{}
	}
	return out, nil
}

// DirectoryDepts 拉取只读部门花名册。
func (c *Client) DirectoryDepts(ctx context.Context) ([]DirectoryDept, error) {
	var out []DirectoryDept
	if err := c.post(ctx, "/api/sso/directory/depts", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []DirectoryDept{}
	}
	return out, nil
}

// DirectoryStaffQuery 按部门名（可空）与关键字（可空）查询在职人员花名册。
func (c *Client) DirectoryStaffQuery(ctx context.Context, deptName, keyword string) ([]DirectoryStaff, error) {
	payload := map[string]any{}
	if v := strings.TrimSpace(deptName); v != "" {
		payload["deptName"] = v
	}
	if v := strings.TrimSpace(keyword); v != "" {
		payload["keyword"] = v
	}
	var out []DirectoryStaff
	if err := c.post(ctx, "/api/sso/directory/staff/query", payload, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []DirectoryStaff{}
	}
	return out, nil
}
