// Package filedir 负责项目目录命名与 Nextcloud 目录骨架。
//
// 规则与 nwbd-file-manage 完全一致，唯一实现；
// 研发平台不再重复实现命名逻辑。
package filedir

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"nwbd-dev-workstation/internal/nextcloud"
)

const (
	// PendingCode 是项目代号缺失时的占位前缀。
	PendingCode = "待定"
	// MaxDirNameLength 是目录名上限（按 Unicode 字符数）。
	MaxDirNameLength = 120
)

// Folders 是项目一级目录模板，顺序即创建顺序。
var Folders = []string{
	"售前与合同签订",
	"立项与策划",
	"需求分析",
	"设计开发",
	"试制",
	"试验",
	"鉴定与定型",
	"采购与外包",
	"生产",
	"检验与放行",
	"交付与售后",
	"软件专项",
	"项目归档(含质量管理)",
	"过程审批",
}

var (
	illegalRe = regexp.MustCompile(`[<>:"/\\|?*]`)
	controlRe = regexp.MustCompile(`[\x00-\x1f\x7f]`)
	spaceRe   = regexp.MustCompile(`\s+`)
	multiDot  = regexp.MustCompile(`·{2,}`)
)

// BuildDirectoryName 按业务规则生成目录名。
//
//   - {项目代号}-{合同名称}
//   - 代号为空 → 待定-{合同名称}
//   - 代号或合同名结尾的 * 表示涉密，去掉并返回 secret
//   - 代号不做格式校验，按表单原值使用
func BuildDirectoryName(codeRaw, contractName string) (dirName string, secret bool) {
	codeText, codeSecret := stripSecret(codeRaw)
	nameText, nameSecret := stripSecret(contractName)
	secret = codeSecret || nameSecret

	code := sanitize(codeText, 60)
	if code == "" {
		code = PendingCode
	}
	name := sanitize(nameText, 80)

	dirName = code
	if name != "" {
		dirName = code + "-" + name
	}
	if runes := []rune(dirName); len(runes) > MaxDirNameLength {
		dirName = strings.TrimRight(string(runes[:MaxDirNameLength]), " .·-")
	}
	return dirName, secret
}

// Ensure 幂等创建「组文件夹/目录名」及其下 14 个一级目录，返回创建的子目录数。
func Ensure(ctx context.Context, dav *nextcloud.Client, dirName string) (int, error) {
	dirName = strings.TrimSpace(dirName)
	if dirName == "" {
		return 0, errors.New("项目目录名为空")
	}
	if err := dav.Mkdir(ctx, dirName); err != nil {
		return 0, err
	}
	created := 0
	for _, folder := range Folders {
		if err := dav.Mkdir(ctx, dirName, folder); err != nil {
			return created, err
		}
		created++
	}
	return created, nil
}

// Rename 重命名项目目录；from 为空或与 to 相同时直接返回。
func Rename(ctx context.Context, dav *nextcloud.Client, from, to string) error {
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if from == "" || from == to {
		return nil
	}
	return dav.Move(ctx, []string{from}, []string{to})
}

func stripSecret(value string) (string, bool) {
	text := strings.TrimSpace(value)
	if strings.HasSuffix(text, "*") {
		return strings.TrimSpace(strings.TrimSuffix(text, "*")), true
	}
	return text, false
}

// sanitize 把表单原文变成安全的路径片段：非法字符换成间隔点，避免撞名。
func sanitize(value string, maxLength int) string {
	if maxLength <= 0 {
		maxLength = 80
	}
	text := controlRe.ReplaceAllString(value, "")
	text = illegalRe.ReplaceAllString(text, "·")
	text = multiDot.ReplaceAllString(text, "·")
	text = spaceRe.ReplaceAllString(text, " ")
	text = strings.TrimSpace(text)
	text = strings.Trim(text, " .·")
	if runes := []rune(text); len(runes) > maxLength {
		text = strings.TrimRight(string(runes[:maxLength]), " .·")
	}
	return text
}
