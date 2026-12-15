// Package projectnotice 在项目状态变为「已结束」时通知总经办。
//
// 外部接口：
// POST /api/messages/push
// body: {"token":"...","title":"项目已结束通知","content":"..."}
package projectnotice

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/store"
)

const pushTitle = "项目已结束通知"

// Notifier 负责发送项目结束通知。
type Notifier struct {
	url   string
	token string
	http  *http.Client
	store *store.Store
	log   *slog.Logger
}

var active *Notifier

// Configure 装载全局通知配置；URL 或 token 为空时自动禁用。
func Configure(cfg config.Config, st *store.Store, log *slog.Logger) {
	n := &Notifier{
		url:   strings.TrimSpace(cfg.ProjectClosedNotifyURL),
		token: strings.TrimSpace(cfg.ProjectClosedNotifyToken),
		http:  &http.Client{Timeout: cfg.ProjectClosedNotifyTimeout},
		store: st,
		log:   log,
	}
	active = n
	if n.Enabled() {
		log.Info("项目结束通知已启用", "url", n.url)
	}
}

// Enabled 判断是否配置了项目结束通知。
func (n *Notifier) Enabled() bool {
	return n != nil && n.url != "" && n.token != ""
}

// NotifyClosedAsync 异步发送项目结束通知，不阻塞状态更新。
func NotifyClosedAsync(projectID string) {
	if active == nil || !active.Enabled() || strings.TrimSpace(projectID) == "" {
		return
	}
	go active.notify(projectID)
}

func (n *Notifier) notify(projectID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	project, err := n.store.GetProject(ctx, projectID)
	if err != nil {
		n.log.Warn("读取项目结束通知项目失败", "project", projectID, "error", err)
		return
	}
	if project == nil {
		return
	}
	if err := n.send(ctx, project); err != nil {
		n.log.Warn("发送项目结束通知失败", "project", projectID,
			"code", project.Code, "error", err)
		return
	}
	n.log.Info("项目结束通知已发送", "project", projectID, "code", project.Code)
}

func (n *Notifier) send(ctx context.Context, project *store.Project) error {
	content := fmt.Sprintf("项目「%s（%s）」已完成全部阶段，状态变更为已结束。", project.Name, project.Code)
	payload, err := json.Marshal(map[string]string{
		"token":   n.token,
		"title":   pushTitle,
		"content": content,
	})
	if err != nil {
		return err
	}

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.url, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json; charset=utf-8")

		resp, err := n.http.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()

		if resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("通知接口 HTTP %d", resp.StatusCode)
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("通知接口 HTTP %d: %s", resp.StatusCode, summarize(data))
		}
		return nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("通知接口请求失败")
	}
	return lastErr
}

func summarize(body []byte) string {
	text := strings.TrimSpace(string(body))
	if len([]rune(text)) > 300 {
		return string([]rune(text)[:300]) + "…"
	}
	return text
}
