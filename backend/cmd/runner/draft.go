package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// contractDraftMaxBytes 是自动下载合同初稿的大小上限。
const contractDraftMaxBytes = 50 << 20

type contractDraft struct {
	Name        string
	ContentType string
	Content     []byte
}

// downloadContractDraft 从 03 合同审批表单里的直链下载合同初稿。
// 只接受 http/https；返回网页、空内容或超过上限都算失败，由调用方转「待补充」。
func downloadContractDraft(ctx context.Context, rawURL string, limit int64) (*contractDraft, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("地址不是有效的 http/https 链接")
	}
	if limit <= 0 {
		limit = contractDraftMaxBytes
	}

	reqCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "nwbd-dev-workstation/1.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("文件超过 %d MB", limit>>20)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("下载内容为空")
	}
	contentType := resp.Header.Get("Content-Type")
	if isHTMLPayload(contentType, data) {
		return nil, fmt.Errorf("返回的是网页而不是文件")
	}

	name := draftFileName(resp, parsed)
	return &contractDraft{
		Name:        name,
		ContentType: contentTypeOf(name, contentType),
		Content:     data,
	}, nil
}

func isHTMLPayload(contentType string, data []byte) bool {
	if strings.Contains(strings.ToLower(contentType), "text/html") {
		return true
	}
	sample := data
	if len(sample) > 256 {
		sample = sample[:256]
	}
	head := strings.ToLower(strings.TrimSpace(string(sample)))
	return strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html")
}

func draftFileName(resp *http.Response, parsed *url.URL) string {
	name := ""
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if value, ok := contentDispositionFilename(cd); ok {
			name = value
		}
	}
	if name == "" {
		name = path.Base(parsed.Path)
	}
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == "/" {
		name = "合同初稿"
	}
	if filepath.Ext(name) == "" {
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		switch {
		case strings.Contains(ct, "pdf"):
			name += ".pdf"
		case strings.Contains(ct, "word"), strings.Contains(ct, "docx"):
			name += ".docx"
		default:
			name += ".pdf"
		}
	}
	return safeFileName(name)
}

func contentDispositionFilename(header string) (string, bool) {
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(part), "filename*=") {
			value := part[len("filename*="):]
			if i := strings.Index(value, "''"); i >= 0 {
				value = value[i+2:]
			}
			if decoded, err := url.QueryUnescape(value); err == nil && decoded != "" {
				return decoded, true
			}
		}
	}
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(part), "filename=") {
			value := strings.Trim(part[len("filename="):], `"`)
			if value != "" {
				return value, true
			}
		}
	}
	return "", false
}

func contentTypeOf(name, header string) string {
	if ct := strings.TrimSpace(header); ct != "" && !strings.Contains(strings.ToLower(ct), "octet-stream") {
		return ct
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf":
		return "application/pdf"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".doc":
		return "application/msword"
	case ".zip":
		return "application/zip"
	default:
		return "application/octet-stream"
	}
}
