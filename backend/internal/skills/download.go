package skills

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Package 是一次解析并下载好的技能包。
type Package struct {
	Name    string
	Version int
	SHA256  string
	Zip     []byte
}

// Download 下载指定版本；version <= 0 时取当前发布版。
// 技能库不返回版本头，所以先查详情拿 current_version，再按版本下载。
func (c *Client) Download(ctx context.Context, name string, version int) (*Package, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("技能名不能为空")
	}
	if version <= 0 {
		detail, err := c.Get(ctx, name)
		if err != nil {
			return nil, err
		}
		if detail.CurrentVersion <= 0 {
			return nil, fmt.Errorf("技能 %s 还没有发布版本", name)
		}
		version = detail.CurrentVersion
	}

	endpoint := fmt.Sprintf("%s/api/skills/%s/download?version=%d", c.base, url.PathEscape(name), version)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载技能包失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("技能库返回 HTTP %d", resp.StatusCode)
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 128<<20))
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 {
		return nil, fmt.Errorf("技能包为空")
	}
	sum := sha256.Sum256(payload)
	return &Package{Name: name, Version: version, SHA256: hex.EncodeToString(sum[:]), Zip: payload}, nil
}

// Cache 按 name@sha 缓存解压后的技能包，返回目录。
// 同一 sha 只解压一次；版本更新会落到新目录，旧目录保留供追溯。
func (c *Client) Cache(ctx context.Context, root, name string, version int) (*Package, string, error) {
	pkg, err := c.Download(ctx, name, version)
	if err != nil {
		return nil, "", err
	}
	dir := filepath.Join(root, name, pkg.SHA256)
	if ok, _ := skillDirReady(dir); ok {
		return pkg, dir, nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return nil, "", err
	}
	tmp := dir + ".tmp"
	_ = os.RemoveAll(tmp)
	if err := extractZip(pkg.Zip, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return nil, "", err
	}
	if err := flattenSkillDir(tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return nil, "", err
	}
	if err := os.RemoveAll(dir); err != nil && !os.IsNotExist(err) {
		_ = os.RemoveAll(tmp)
		return nil, "", err
	}
	if err := os.Rename(tmp, dir); err != nil {
		_ = os.RemoveAll(tmp)
		return nil, "", err
	}
	return pkg, dir, nil
}

func skillDirReady(dir string) (bool, error) {
	info, err := os.Stat(filepath.Join(dir, "SKILL.md"))
	if err != nil || info.IsDir() {
		return false, err
	}
	return true, nil
}

// flattenSkillDir 处理 zip 里多套一层目录的情况：把 <root>/<name>/SKILL.md 提升到根。
func flattenSkillDir(dir string) error {
	if ok, _ := skillDirReady(dir); ok {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var only string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if only != "" {
			return nil
		}
		only = entry.Name()
	}
	if only == "" {
		return nil
	}
	inner := filepath.Join(dir, only)
	if ok, _ := skillDirReady(inner); !ok {
		return nil
	}
	children, err := os.ReadDir(inner)
	if err != nil {
		return err
	}
	for _, child := range children {
		if err := os.Rename(filepath.Join(inner, child.Name()), filepath.Join(dir, child.Name())); err != nil {
			return err
		}
	}
	return os.Remove(inner)
}

// extractZip 解压技能包，防止 ../ 越权，并跳过缓存和版本库文件。
func extractZip(payload []byte, target string) error {
	reader, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return fmt.Errorf("技能包不是有效 zip：%w", err)
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	for _, file := range reader.File {
		name := path.Clean(strings.ReplaceAll(file.Name, "\\", "/"))
		if name == "." || strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") {
			return fmt.Errorf("技能包包含非法路径：%s", file.Name)
		}
		if strings.Contains(name, "__pycache__") || strings.HasPrefix(name, ".git/") {
			continue
		}
		dest := filepath.Join(target, filepath.FromSlash(name))
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		src, err := file.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, file.Mode().Perm()|0o200)
		if err != nil {
			_ = src.Close()
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(src, 64<<20))
		_ = out.Close()
		_ = src.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}
