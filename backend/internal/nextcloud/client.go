// Package nextcloud 是 Nextcloud WebDAV 的最小客户端。
//
// 只做文件目录业务需要的四件事：判断存在、建目录、改名、上传。
// 不提供删除——目录销毁不应由代码触发。
package nextcloud

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// IsNotFound 判断错误是否是 404。
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// Config 是连接 Nextcloud 的配置。
//
// Root 是组文件夹名（例如「项目」），所有业务路径都挂在它下面。
type Config struct {
	BaseURL  string
	User     string
	Password string
	Root     string
	Timeout  time.Duration
}

// Client 是 WebDAV 客户端。
type Client struct {
	cfg  Config
	http *http.Client
}

// New 构造客户端；配置不完整时仍返回对象，Enabled() 为 false。
func New(cfg Config) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	cfg.Root = strings.Trim(strings.TrimSpace(cfg.Root), "/")
	return &Client{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}}
}

// Enabled 判断配置是否完整。
func (c *Client) Enabled() bool {
	return c != nil && c.cfg.BaseURL != "" && c.cfg.User != "" && c.cfg.Password != ""
}

// Root 返回组文件夹名。
func (c *Client) Root() string { return c.cfg.Root }

// BaseURL 返回 Nextcloud 地址。
func (c *Client) BaseURL() string { return c.cfg.BaseURL }

// Error 是 WebDAV 返回的错误。
type Error struct {
	Op     string
	Status int
	Body   string
}

func (e *Error) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 300 {
		body = body[:300]
	}
	if body == "" {
		return fmt.Sprintf("Nextcloud %s 失败：HTTP %d", e.Op, e.Status)
	}
	return fmt.Sprintf("Nextcloud %s 失败：HTTP %d %s", e.Op, e.Status, body)
}

// filesURL 拼接 /remote.php/dav/files/{user}/{root}/{seg...}，每段单独转义。
//
// 业务路径一律相对组文件夹（Root），调用方不需要自己拼 Root。
func (c *Client) filesURL(segs ...string) string {
	all := make([]string, 0, len(segs)+2)
	all = append(all, c.cfg.User)
	if c.cfg.Root != "" {
		all = append(all, c.cfg.Root)
	}
	all = append(all, segs...)

	parts := make([]string, 0, len(all))
	for _, s := range all {
		parts = append(parts, url.PathEscape(s))
	}
	return c.cfg.BaseURL + "/remote.php/dav/files/" + strings.Join(parts, "/")
}

// newRequest 构造请求并带上 Basic Auth。
func (c *Client) newRequest(ctx context.Context, method, target string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.cfg.User, c.cfg.Password)
	return req, nil
}

// do 发送请求并返回响应；调用方负责关闭 Body。
func (c *Client) do(req *http.Request) (*http.Response, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("访问 Nextcloud 失败：%w", err)
	}
	return resp, nil
}

// errorFrom 把非预期状态码转成 *Error。
func (c *Client) errorFrom(op string, resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return &Error{Op: op, Status: resp.StatusCode, Body: string(raw)}
}

// Exists 判断路径是否存在。
func (c *Client) Exists(ctx context.Context, segs ...string) (bool, error) {
	req, err := c.newRequest(ctx, "PROPFIND", c.filesURL(segs...), nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Depth", "0")

	resp, err := c.do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusMultiStatus:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, c.errorFrom("PROPFIND", resp)
	}
}

// Mkdir 建目录；已经存在视为成功（Nextcloud 返回 405）。
func (c *Client) Mkdir(ctx context.Context, segs ...string) error {
	req, err := c.newRequest(ctx, "MKCOL", c.filesURL(segs...), nil)
	if err != nil {
		return err
	}

	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusCreated, http.StatusNoContent, http.StatusMethodNotAllowed:
		return nil
	case http.StatusConflict:
		return fmt.Errorf("Nextcloud MKCOL 失败：父目录不存在（%s）", strings.Join(segs, "/"))
	default:
		return c.errorFrom("MKCOL", resp)
	}
}

// Move 把 from 改名为 to；目标父目录必须存在。
func (c *Client) Move(ctx context.Context, from, to []string) error {
	req, err := c.newRequest(ctx, "MOVE", c.filesURL(from...), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Destination", c.filesURL(to...))
	req.Header.Set("Overwrite", "T")

	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusCreated, http.StatusNoContent:
		return nil
	default:
		return c.errorFrom("MOVE", resp)
	}
}

// Put 上传一个文件；size 小于 0 时不显式设置 Content-Length。
func (c *Client) Put(ctx context.Context, body io.Reader, size int64, segs ...string) error {
	req, err := c.newRequest(ctx, http.MethodPut, c.filesURL(segs...), body)
	if err != nil {
		return err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	if len(segs) > 0 {
		req.Header.Set("X-OC-Mtime", fmt.Sprint(time.Now().Unix()))
	}

	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusCreated, http.StatusNoContent:
		return nil
	default:
		return c.errorFrom("PUT", resp)
	}
}

// Get 读取文件内容；调用方负责关闭 body。
func (c *Client) Get(ctx context.Context, segs ...string) (io.ReadCloser, string, int64, error) {
	req, err := c.newRequest(ctx, http.MethodGet, c.filesURL(segs...), nil)
	if err != nil {
		return nil, "", 0, err
	}

	resp, err := c.do(req)
	if err != nil {
		return nil, "", 0, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, "", 0, c.errorFrom("GET", resp)
	}
	return resp.Body, resp.Header.Get("Content-Type"), resp.ContentLength, nil
}

// Delete 删除路径（目录会连同内容一起删）；404 视为已删除。
func (c *Client) Delete(ctx context.Context, segs ...string) error {
	req, err := c.newRequest(ctx, http.MethodDelete, c.filesURL(segs...), nil)
	if err != nil {
		return err
	}

	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		return nil
	default:
		return c.errorFrom("DELETE", resp)
	}
}

// FileInfo 是列目录返回的一项。
type FileInfo struct {
	Name        string
	Size        int64
	ContentType string
	Modified    time.Time
	IsDir       bool
}

// List 列出目录下的直接子项（Depth 1）。
func (c *Client) List(ctx context.Context, segs ...string) ([]FileInfo, error) {
	req, err := c.newRequest(ctx, "PROPFIND", c.filesURL(segs...), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", "1")

	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		return nil, c.errorFrom("PROPFIND", resp)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	return parseMultiStatus(raw, c.cfg.User), nil
}

func parseMultiStatus(raw []byte, user string) []FileInfo {
	var doc struct {
		Responses []struct {
			Href     string `xml:"href"`
			Propstat []struct {
				Prop struct {
					Length       string `xml:"getcontentlength"`
					ContentType  string `xml:"getcontenttype"`
					LastModified string `xml:"getlastmodified"`
					ResourceType struct {
						Collection *struct{} `xml:"collection"`
					} `xml:"resourcetype"`
				} `xml:"prop"`
			} `xml:"propstat"`
		} `xml:"response"`
	}
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return nil
	}

	prefix := "/remote.php/dav/files/" + user + "/"
	out := make([]FileInfo, 0, len(doc.Responses))
	for _, item := range doc.Responses {
		href, err := url.PathUnescape(item.Href)
		if err != nil || !strings.HasPrefix(href, prefix) {
			continue
		}
		rel := strings.TrimSuffix(strings.TrimPrefix(href, prefix), "/")
		if rel == "" {
			continue // 目录自身
		}

		info := FileInfo{Name: path.Base(rel)}
		for _, ps := range item.Propstat {
			info.Size, _ = strconv.ParseInt(strings.TrimSpace(ps.Prop.Length), 10, 64)
			if ps.Prop.ContentType != "" {
				info.ContentType = ps.Prop.ContentType
			}
			info.IsDir = ps.Prop.ResourceType.Collection != nil
			if t, err := http.ParseTime(ps.Prop.LastModified); err == nil {
				info.Modified = t
			}
		}
		out = append(out, info)
	}
	return out
}

// Link 返回可在浏览器打开的目录地址。
func (c *Client) Link(segs ...string) string {
	parts := make([]string, 0, len(segs)+1)
	if c.cfg.Root != "" {
		parts = append(parts, c.cfg.Root)
	}
	parts = append(parts, segs...)
	dir := "/" + strings.Join(parts, "/")
	return c.cfg.BaseURL + "/index.php/apps/files/?dir=" + url.QueryEscape(dir)
}
