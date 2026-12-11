package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// maxDocxTextBytes 限制从 docx 抽取的正文大小，避免把整本书塞进模型上下文。
const maxDocxTextBytes = 2 << 20

// docxText 从 docx 二进制里抽取纯文本（段落按行拼接，表格单元格用空格分隔）。
func docxText(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("不是有效的 docx：%w", err)
	}
	var doc *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			doc = f
			break
		}
	}
	if doc == nil {
		return "", fmt.Errorf("docx 缺少 word/document.xml")
	}
	rc, err := doc.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, maxDocxTextBytes))
	if err != nil {
		return "", err
	}

	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = false
	var b strings.Builder
	inText := false
	pendingBreak := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return strings.TrimSpace(b.String()), nil
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				inText = true
			case "tab":
				b.WriteString("\t")
			case "br", "cr":
				b.WriteString("\n")
			}
		case xml.CharData:
			if inText {
				b.WriteString(string(t))
				pendingBreak = false
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				if !pendingBreak {
					b.WriteString("\n")
					pendingBreak = true
				}
			case "tc":
				b.WriteString(" ")
			}
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "", fmt.Errorf("docx 正文为空")
	}
	return out, nil
}

// artifactText 读取任务产出正文：优先平台 blob，其次从 Nextcloud 下载。
// 非 docx（比如 md/txt）直接按文本返回。
func (a *API) artifactText(ctx context.Context, art *store.TaskArtifact) string {
	if art == nil {
		return ""
	}
	content, err := a.store.GetArtifactContent(ctx, art.ID)
	if err != nil {
		a.log.Warn("读取产出正文失败", "artifact", art.ID, "error", err)
	}
	if len(content) == 0 && art.FilePath != "" && a.dav != nil && a.dav.Enabled() {
		segs := strings.Split(strings.Trim(art.FilePath, "/"), "/")
		body, _, _, getErr := a.dav.Get(ctx, segs...)
		if getErr != nil {
			a.log.Warn("从 Nextcloud 读取产出失败", "artifact", art.ID, "error", getErr)
		} else {
			defer body.Close()
			content, _ = io.ReadAll(io.LimitReader(body, maxDocxTextBytes))
		}
	}
	if len(content) == 0 {
		return ""
	}

	name := strings.ToLower(art.Name)
	contentType := strings.ToLower(art.ContentType)
	isDocx := strings.HasSuffix(name, ".docx") ||
		strings.Contains(contentType, "wordprocessingml")
	if !isDocx {
		return strings.TrimSpace(string(content))
	}
	text, err := docxText(content)
	if err != nil {
		a.log.Warn("解析 docx 正文失败", "artifact", art.ID, "error", err)
		return ""
	}
	return text
}

// latestArtifactOfType 取项目内某任务类型最近一次上传的产出。
func (a *API) latestArtifactOfType(ctx context.Context, projectID string, codes ...string) *store.TaskArtifact {
	taskIDs, err := a.store.ProjectTaskIDsByType(ctx, projectID, codes)
	if err != nil {
		return nil
	}
	for _, taskID := range taskIDs {
		arts, err := a.store.ListArtifacts(ctx, taskID)
		if err != nil {
			continue
		}
		for i := range arts {
			if arts[i].ConfirmStatus == "失败" {
				continue
			}
			return &arts[i]
		}
	}
	return nil
}
