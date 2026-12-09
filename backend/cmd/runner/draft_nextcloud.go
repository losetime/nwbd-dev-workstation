package main

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"nwbd-dev-workstation/internal/deposit"
	"nwbd-dev-workstation/internal/nextcloud"
	"nwbd-dev-workstation/internal/store"
)

// draftFolder 是合同初稿在项目里的默认目录。
const draftFolder = "售前与合同签订"

// isNextcloudURL 判断链接是否指向本平台的 Nextcloud 页面。
func isNextcloudURL(base, raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	baseURL, err := url.Parse(base)
	if err != nil || baseURL.Host == "" || !strings.EqualFold(u.Host, baseURL.Host) {
		return false
	}
	if strings.Contains(u.Path, "/apps/files") || strings.Contains(u.Path, "/remote.php/dav") {
		return true
	}
	return u.Query().Get("dir") != ""
}

// loadDraftFromNextcloud 用服务账号解析 Nextcloud 链接并取回初稿。
func loadDraftFromNextcloud(
	ctx context.Context, deps *skillDeps, project *store.Project, rawURL string,
) (string, string, []byte, error) {
	dep := deposit.Active()
	if dep == nil || dep.DAV == nil {
		return "", "", nil, fmt.Errorf("平台未配置 Nextcloud 服务账号")
	}
	segs, err := draftSegments(ctx, deps, project, rawURL)
	if err != nil {
		return "", "", nil, err
	}
	if len(segs) > 0 && isDraftExt(segs[len(segs)-1]) {
		return fetchDraft(ctx, dep.DAV, segs)
	}

	infos, err := dep.DAV.List(ctx, segs...)
	if err != nil {
		return "", "", nil, fmt.Errorf("读取 Nextcloud 目录失败：%w", err)
	}
	best := pickDraftFile(infos)
	if best == nil {
		return "", "", nil, fmt.Errorf("目录「%s」里没有可用的合同初稿（.doc/.docx/.pdf）", strings.Join(segs, "/"))
	}
	return fetchDraft(ctx, dep.DAV, append(segs, best.Name))
}

// draftSegments 把链接或空值解析成相对组文件夹的路径片段。
func draftSegments(ctx context.Context, deps *skillDeps, project *store.Project, rawURL string) ([]string, error) {
	root := strings.Trim(deps.cfg.NextcloudRoot, "/")

	if strings.TrimSpace(rawURL) == "" {
		dep := deposit.Active()
		if dep == nil {
			return nil, fmt.Errorf("平台未配置 Nextcloud 服务账号")
		}
		dir, err := dep.ProjectDir(ctx, project)
		if err != nil {
			return nil, fmt.Errorf("项目目录未就绪：%w", err)
		}
		return []string{dir, draftFolder}, nil
	}

	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("链接格式不正确")
	}
	rel := strings.TrimSpace(u.Query().Get("dir"))
	if rel == "" && strings.HasPrefix(u.Path, "/remote.php/dav/files/") {
		rest := strings.TrimPrefix(u.Path, "/remote.php/dav/files/")
		if idx := strings.Index(rest, "/"); idx >= 0 {
			rel = rest[idx:]
		}
	}
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return nil, fmt.Errorf("链接里没有目录信息")
	}

	segs := strings.Split(rel, "/")
	if root != "" && segs[0] != root {
		return nil, fmt.Errorf("链接不在「%s」目录下", root)
	}
	if len(segs) < 2 {
		return nil, fmt.Errorf("链接指向根目录，请指向具体项目目录")
	}
	return segs[1:], nil
}

// fetchDraft 读取初稿内容。
func fetchDraft(ctx context.Context, dav *nextcloud.Client, segs []string) (string, string, []byte, error) {
	body, contentType, _, err := dav.Get(ctx, segs...)
	if err != nil {
		return "", "", nil, fmt.Errorf("下载 Nextcloud 文件失败：%w", err)
	}
	defer body.Close()

	data, err := io.ReadAll(io.LimitReader(body, contractDraftMaxBytes+1))
	if err != nil {
		return "", "", nil, err
	}
	if int64(len(data)) > contractDraftMaxBytes {
		return "", "", nil, fmt.Errorf("合同初稿超过 %d MB", contractDraftMaxBytes>>20)
	}
	if len(data) == 0 {
		return "", "", nil, fmt.Errorf("合同初稿内容为空")
	}

	name := segs[len(segs)-1]
	if strings.TrimSpace(contentType) == "" {
		contentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return name, contentType, data, nil
}

// pickDraftFile 在目录里挑合同初稿：先按文件名偏好，再按修改时间。
func pickDraftFile(infos []nextcloud.FileInfo) *nextcloud.FileInfo {
	var best *nextcloud.FileInfo
	bestScore := -1
	for i := range infos {
		info := &infos[i]
		if info.IsDir || !isDraftExt(info.Name) {
			continue
		}
		score := draftNameScore(info.Name)
		if best == nil || score > bestScore ||
			(score == bestScore && info.Modified.After(best.Modified)) {
			best = info
			bestScore = score
		}
	}
	return best
}

func draftNameScore(name string) int {
	score := 0
	switch {
	case strings.Contains(name, "初稿"):
		score += 4
	case strings.Contains(name, "合同"):
		score += 2
	}
	if strings.Contains(name, "协议") {
		score++
	}
	return score
}

func isDraftExt(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".doc", ".docx", ".pdf":
		return true
	}
	return false
}
