// Package deposit 把任务产出与策划书写进 Nextcloud 项目目录。
//
// 目录规则与 file-manage 一致：{组文件夹}/{项目代号}-{合同名称}/{一级目录}/{文件名}。
// 合同项目用审批建好的目录；平台自建项目按 code-name 现算并补齐 14 个一级目录。
package deposit

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"path"
	"strings"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/filedir"
	"nwbd-dev-workstation/internal/nextcloud"
	"nwbd-dev-workstation/internal/store"
)

// DefaultFolder 是归档目录缺失时的落点。
const DefaultFolder = "项目归档(含质量管理)"

// Depositor 是归档依赖。
type Depositor struct {
	Store *store.Store
	DAV   *nextcloud.Client
	Cfg   config.Config
	Log   *slog.Logger
}

var active *Depositor

// Configure 装配归档器；进程启动时调用一次。
func Configure(d *Depositor) { active = d }

// Active 返回可用归档器；未配置 Nextcloud 时为 nil。
func Active() *Depositor {
	if active == nil || active.Store == nil || active.DAV == nil || !active.DAV.Enabled() {
		return nil
	}
	return active
}

// ProjectDir 返回项目目录名：优先用台账里已记录的名字，否则按 code-name 现算并补齐骨架。
func (d *Depositor) ProjectDir(ctx context.Context, project *store.Project) (string, error) {
	if fd, err := d.Store.FileDir(ctx, project.ID); err == nil && fd != nil && fd.DirName != "" {
		return fd.DirName, nil
	}

	dirName, _ := filedir.BuildDirectoryName(project.Code, project.Name)
	if err := d.Store.UpsertFileDir(ctx, project.ID, dirName, "creating", ""); err != nil {
		return "", err
	}
	if _, err := filedir.Ensure(ctx, d.DAV, dirName); err != nil {
		_ = d.Store.UpsertFileDir(ctx, project.ID, dirName, "failed", err.Error())
		return "", err
	}
	if err := d.Store.UpsertFileDir(ctx, project.ID, dirName, "ready", ""); err != nil {
		return "", err
	}
	if d.Log != nil {
		d.Log.Info("已为项目补齐文件目录", "project", project.ID, "dir", dirName)
	}
	return dirName, nil
}

// Put 归档到项目目录下的指定一级目录，返回相对组文件夹的路径。
func (d *Depositor) Put(
	ctx context.Context, project *store.Project, folder, filename string, content []byte,
) (string, error) {
	dirName, err := d.ProjectDir(ctx, project)
	if err != nil {
		return "", err
	}
	return d.PutToDir(ctx, dirName, folder, filename, content)
}

// PutToDir 是 Put 的无台账版本，便于测试与补传。
func (d *Depositor) PutToDir(
	ctx context.Context, dirName, folder, filename string, content []byte,
) (string, error) {
	if len(content) == 0 {
		return "", fmt.Errorf("文件内容为空")
	}
	folder = CleanFolder(folder)
	name := CleanName(filename)

	if err := d.DAV.Mkdir(ctx, dirName, folder); err != nil {
		return "", fmt.Errorf("创建归档目录失败: %w", err)
	}
	if err := d.DAV.Put(ctx, bytes.NewReader(content), int64(len(content)), dirName, folder, name); err != nil {
		return "", fmt.Errorf("上传到 Nextcloud 失败: %w", err)
	}
	return strings.Join([]string{dirName, folder, name}, "/"), nil
}

// CleanFolder 归一化归档目录名：去空、去路径分隔符，空值落到 DefaultFolder。
func CleanFolder(folder string) string {
	folder = strings.TrimSpace(folder)
	folder = strings.ReplaceAll(folder, "/", "·")
	folder = strings.ReplaceAll(folder, "\\", "·")
	folder = strings.Trim(folder, " .·")
	if folder == "" {
		return DefaultFolder
	}
	return folder
}

// CleanName 只保留文件名本身，避免 ../ 穿越。
func CleanName(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	name = path.Base(name)
	name = strings.Trim(name, " ")
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if name == "" || name == "." || name == ".." {
		return "产出文件"
	}
	return name
}
