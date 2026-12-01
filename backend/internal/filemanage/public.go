package filemanage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// publicMaxBytes 是公开接口上传/下载的默认上限。
const publicMaxBytes = 100 << 20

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
// 公开接口可以列目录、上传、现场生成下载地址，线上文件管理只需要一个用户令牌。
type PublicClient struct {
	base  string
	token string
	http  *http.Client
}

// PublicProject 是公开接口项目列表里的一项。
type PublicProject struct {
	ID          string `json:"id"`
	InstanceID  string `json:"instance_id"`
	DirName     string `json:"dir_name"`
	Status      string `json:"status"`
	FolderCount int    `json:"folder_count"`
	Kind        string `json:"kind"`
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
func (c *PublicClient) DownloadBytes(ctx context.Context, fileID string, limit int64) ([]byte, string, error) {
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

// ProjectByInstance 按合同审批实例号找项目（公开列表里带 instance_id）。
func (c *PublicClient) ProjectByInstance(ctx context.Context, instanceID string) (*Project, error) {
	if !c.Enabled() {
		return nil, ErrDisabled
	}
	instanceID = strings.TrimSpace(instanceID)
	if instanceID == "" {
		return nil, &APIError{Status: 404, Code: "PROJECT_NOT_FOUND", Message: "缺少合同实例号"}
	}
	basePath := "/api/projects?page=%d&page_size=100&status=ready"
	if instanceID == "space:public" {
		basePath = "/api/projects?page=%d&page_size=100"
	}
	for page := 1; page <= 10; page++ {
		var out struct {
			Items []PublicProject `json:"items"`
			Total int             `json:"total"`
		}
		if err := c.get(ctx, fmt.Sprintf(basePath, page), &out); err != nil {
			return nil, err
		}
		for _, item := range out.Items {
			if item.InstanceID == instanceID {
				return &Project{
					ID: item.ID, InstanceID: item.InstanceID, DirName: item.DirName,
					Status: item.Status, FolderCount: item.FolderCount,
				}, nil
			}
		}
		if len(out.Items) < 100 || page*100 >= out.Total {
			break
		}
	}
	return nil, &APIError{Status: 404, Code: "PROJECT_NOT_FOUND", Message: "文件管理里没有找到合同对应的项目"}
}

// Upload 用公开接口把文件写进指定目录；返回文件管理里的文件信息。
func (c *PublicClient) Upload(ctx context.Context, projectID, folder, filename, uploadedBy string, body io.Reader) (*UploadResult, error) {
	if !c.Enabled() {
		return nil, ErrDisabled
	}
	data, err := io.ReadAll(io.LimitReader(body, publicMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > publicMaxBytes {
		return nil, fmt.Errorf("文件超过 %d MB", publicMaxBytes>>20)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("文件内容为空")
	}
	folder = strings.Trim(strings.TrimSpace(folder), "/")
	if folder == "" {
		return nil, fmt.Errorf("缺少归档目录")
	}
	name := strings.TrimSpace(filename)
	if name == "" {
		name = "产出文件"
	}

	params := url.Values{}
	params.Set("path", folder)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.base+"/api/projects/"+url.PathEscape(projectID)+"/files?"+params.Encode(),
		bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-File-Name", url.QueryEscape(name))
	req.Header.Set("Content-Type", contentTypeByName(name))
	req.ContentLength = int64(len(data))

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("文件管理令牌无效或已过期")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, decodePublicError(resp.StatusCode, raw)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("文件管理返回格式异常: %w", err)
	}
	if env.Code != "OK" {
		return nil, &APIError{Status: resp.StatusCode, Code: env.Code, Message: env.Message}
	}
	var file PublicFile
	if err := json.Unmarshal(env.Data, &file); err != nil {
		return nil, err
	}
	result := &UploadResult{
		ID: file.ID, Name: file.Name, Size: file.Size, Folder: file.FolderPath,
		Path: file.FolderPath, UploadedBy: uploadedBy,
	}
	if file.CreatedAt != nil {
		result.CreatedAt = *file.CreatedAt
	}
	return result, nil
}

// Download 生成现场下载地址并打开文件流；调用方负责关闭。
func (c *PublicClient) Download(ctx context.Context, fileID string) (io.ReadCloser, string, int64, error) {
	if !c.Enabled() {
		return nil, "", 0, ErrDisabled
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := c.get(ctx, "/api/files/"+url.PathEscape(fileID)+"/download", &out); err != nil {
		return nil, "", 0, err
	}
	link := strings.TrimSpace(out.URL)
	if link == "" {
		return nil, "", 0, fmt.Errorf("文件管理没有返回下载地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, "", 0, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", 0, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, "", 0, fmt.Errorf("下载文件返回 HTTP %d", resp.StatusCode)
	}
	return resp.Body, resp.Header.Get("Content-Type"), resp.ContentLength, nil
}

// Delete 删除文件管理里的文件；404 视为已清理。
func (c *PublicClient) Delete(ctx context.Context, fileID string) error {
	if !c.Enabled() {
		return ErrDisabled
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete,
		c.base+"/api/files/"+url.PathEscape(fileID), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return decodePublicError(resp.StatusCode, raw)
	}
	return nil
}

func decodePublicError(status int, raw []byte) error {
	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &body)
	return &APIError{Status: status, Code: body.Code, Message: body.Message}
}

func contentTypeByName(name string) string {
	if detected := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); detected != "" {
		return detected
	}
	return "application/octet-stream"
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
