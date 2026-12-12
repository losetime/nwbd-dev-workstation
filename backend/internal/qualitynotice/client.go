// Package qualitynotice 在项目归档完成时通知质量部工作台。
//
// 契约见「归档通知接收契约（质量部工作台 · 与研发部对接）」：
// POST /api/sso/notices，body 含 appId/appSecret + eventId + projectCode/projectName。
package qualitynotice

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/store"
)

// Result 是质量侧返回的处理结果。
type Result struct {
	EventID        string
	Duplicate      bool
	TaskCode       string
	TaskCreated    bool
	NotificationID *int
}

// Notifier 负责一次归档通知的发送。
type Notifier struct {
	url             string
	appID           string
	secret          string
	source          string
	nextcloudBase   string
	nextcloudRoot   string
	http            *http.Client
	store           *store.Store
	log             *slog.Logger
}

var active *Notifier

// Configure 装配全局通知器；URL 或凭据为空时不启用。
func Configure(cfg config.Config, st *store.Store, log *slog.Logger) {
	n := &Notifier{
		url:           strings.TrimSpace(cfg.QualityNoticeURL),
		appID:         strings.TrimSpace(cfg.QualityNoticeAppID),
		secret:        strings.TrimSpace(cfg.QualityNoticeAppSecret),
		source:        strings.TrimSpace(cfg.QualityNoticeSource),
		nextcloudBase: strings.TrimRight(strings.TrimSpace(cfg.NextcloudBase), "/"),
		nextcloudRoot: strings.Trim(strings.TrimSpace(cfg.NextcloudRoot), "/"),
		http:          &http.Client{Timeout: cfg.QualityNoticeTimeout},
		store:         st,
		log:           log,
	}
	active = n
	if n.Enabled() {
		log.Info("质量部归档通知已启用", "url", n.url)
	}
}

// Enabled 判断是否配置完整。
func (n *Notifier) Enabled() bool {
	return n != nil && n.url != "" && n.appID != "" && n.secret != ""
}

// NotifyArchiveAsync 异步推送项目归档通知，不阻塞状态变更。
func NotifyArchiveAsync(projectID string) {
	if active == nil || !active.Enabled() || strings.TrimSpace(projectID) == "" {
		return
	}
	go active.notify(projectID)
}

func (n *Notifier) notify(projectID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	project, err := n.store.GetProject(ctx, projectID)
	if err != nil {
		n.log.Warn("读取归档项目失败", "project", projectID, "error", err)
		return
	}
	if project == nil {
		return
	}

	var fd *store.FileDir
	if n.store != nil {
		fd, err = n.store.FileDir(ctx, projectID)
		if err != nil {
			n.log.Warn("读取项目目录失败，归档通知将不带目录信息", "project", projectID, "error", err)
		}
	}

	body := n.archiveBody(project, fd)
	result, err := n.post(ctx, body)
	if err != nil {
		n.log.Warn("质量部归档通知发送失败", "project", projectID, "code", project.Code, "error", err)
		return
	}
	n.log.Info("质量部归档通知已发送", "project", projectID, "code", project.Code,
		"duplicate", result.Duplicate, "task_code", result.TaskCode, "task_created", result.TaskCreated)
}

func (n *Notifier) archiveBody(project *store.Project, fd *store.FileDir) map[string]any {
	body := map[string]any{
		"appId":       n.appID,
		"appSecret":   n.secret,
		"eventId":     "archive:" + project.ID,
		"projectCode": project.Code,
		"projectName": project.Name,
		"archivedAt":  time.Now().Format("2006-01-02"),
		"source":      n.source,
		"note":        "研发工作台项目归档完成",
	}
	dirName := ""
	if fd != nil {
		dirName = strings.TrimSpace(fd.DirName)
	}
	if dirName != "" {
		body["dirName"] = dirName
		if n.nextcloudBase != "" {
			root := n.nextcloudRoot
			if root == "" {
				root = "项目"
			}
			dir := "/" + root + "/" + dirName
			body["fileUrl"] = n.nextcloudBase + "/index.php/apps/files/?dir=" + url.QueryEscape(dir)
		}
	}
	return body
}

// post 发送通知；网络错误/5xx 重试一次，4xx 不重试。
func (n *Notifier) post(ctx context.Context, body map[string]any) (Result, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return Result{}, err
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.url, bytes.NewReader(raw))
		if err != nil {
			return Result{}, err
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := n.http.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()

		if resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("质量部返回 HTTP %d", resp.StatusCode)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return Result{}, fmt.Errorf("质量部返回 HTTP %d: %s", resp.StatusCode, summarize(data))
		}

		var out struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
			Data struct {
				EventID        string `json:"eventId"`
				Duplicate      bool   `json:"duplicate"`
				TaskCode       string `json:"taskCode"`
				TaskCreated    bool   `json:"taskCreated"`
				NotificationID *int   `json:"notificationId"`
			} `json:"data"`
		}
		if err := json.Unmarshal(data, &out); err != nil {
			return Result{}, fmt.Errorf("质量部响应无法解析: %w", err)
		}
		if out.Code != 0 {
			return Result{}, fmt.Errorf("质量部返回 code=%d: %s", out.Code, out.Msg)
		}
		return Result{
			EventID: out.Data.EventID, Duplicate: out.Data.Duplicate,
			TaskCode: out.Data.TaskCode, TaskCreated: out.Data.TaskCreated,
			NotificationID: out.Data.NotificationID,
		}, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("质量部通知发送失败")
	}
	return Result{}, lastErr
}

func summarize(body []byte) string {
	text := strings.TrimSpace(string(body))
	if len([]rune(text)) > 200 {
		return string([]rune(text)[:200]) + "…"
	}
	return text
}
