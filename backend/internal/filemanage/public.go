package filemanage

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// PublicFile 是文件管理公开接口返回的文件元数据。
type PublicFile struct {
	ID          string     `json:"id"`
	ProjectID   string     `json:"project_id"`
	FolderPath  string     `json:"folder_path"`
	Name        string     `json:"name"`
	Ext         string     `json:"ext"`
	Size        int64      `json:"size"`
	ContentType string     `json:"content_type"`
	Source      string     `json:"source"`
	CreatedAt   *time.Time `json:"created_at"`
}

// PublicClient 用用户令牌访问文件管理的公开接口。
//
// 合同初稿由合同专员从网页上传，内部下载接口只允许研发系统自己上传的文件；
// 公开接口可以列目录，并在下载时现场生成一个短时预签名地址。
type PublicClient struct {
	base  string
	token string
	http  *http.Client
}

// NewPublicClient 构造公开接口客户端；base 或 token 为空时视为未启用。
func NewPublicClient(base, token string, timeout time.Duration) *PublicClient {
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	return &PublicClient{
		base:  strings.TrimRight(strings.TrimSpace(base), "/"),
		token: strings.TrimSpace(token),
		http:  &http.Client{Timeout: timeout},
	}
}

// Enabled 是否配置了公开接口地址与用户令牌。
func (c *PublicClient) Enabled() bool {
	return c != nil && c.base != "" && c.token != ""
}

// ListFiles 列出一个项目下的全部文件（含网页上传）。
func (c *PublicClient) ListFiles(ctx context.Context, projectID string) ([]PublicFile, error) {
	if !c.Enabled() {
		return nil, ErrDisabled
	}
	var out struct {
		Items []PublicFile `json:"items"`
	}
	if err := c.get(ctx, "/api/projects/"+url.PathEscape(projectID)+"/files", &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// Download 生成现场下载地址并取回文件内容；limit 为字节上限。
func (c *PublicClient) Download(ctx context.Context, fileID string, limit int64) ([]byte, string, error) {
	if !c.Enabled() {
		return nil, "", ErrDisabled
	}
	var out struct {
		URL       string `json:"url"`
		ExpiresIn int    `json:"expires_in"`
	}
	if err := c.get(ctx, "/api/files/"+url.PathEscape(fileID)+"/download", &out); err != nil {
		return nil, "", err
	}
	link := strings.TrimSpace(out.URL)
	if link == "" {
		return nil, "", fmt.Errorf("文件管理没有返回下载地址")
	}
	if limit <= 0 {
		limit = 50 << 20
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("下载文件失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("下载文件返回 HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > limit {
		return nil, "", fmt.Errorf("文件超过 %d MB", limit>>20)
	}
	if len(data) == 0 {
		return nil, "", fmt.Errorf("下载内容为空")
	}
	return data, resp.Header.Get("Content-Type"), nil
}

func (c *PublicClient) get(ctx context.Context, path string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("文件管理令牌无效或已过期")
	}
	if resp.StatusCode != http.StatusOK {
		var body struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &body)
		return &APIError{Status: resp.StatusCode, Code: body.Code, Message: body.Message}
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("文件管理返回格式异常: %w", err)
	}
	if env.Code != "OK" {
		return &APIError{Status: resp.StatusCode, Code: env.Code, Message: env.Message}
	}
	if target == nil || len(env.Data) == 0 {
		return nil
	}
	return json.Unmarshal(env.Data, target)
}
