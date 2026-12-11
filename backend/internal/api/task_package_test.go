package api

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestParsePackageModules(t *testing.T) {
	raw := "```json\n" + `{"modules":[{"name":"用户与权限","path":"backend/internal/user","allow":["backend/internal/user/**"],"deny":["go.mod"],"requirements":"登录、角色","design":"JWT 鉴权","acceptance":["编译通过","单测通过"],"stack":{"language":"Go","framework":"net/http","build":"go build ./...","test":"go test ./..."}}]}` + "\n```"
	modules, err := parsePackageModules(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(modules) != 1 {
		t.Fatalf("期望 1 个模块，实际 %d", len(modules))
	}
	if modules[0].Name != "用户与权限" {
		t.Fatalf("模块名不对: %s", modules[0].Name)
	}
	if modules[0].Stack.Build != "go build ./..." {
		t.Fatalf("构建命令不对: %s", modules[0].Stack.Build)
	}
}

func TestParsePackageModulesDefaultsAcceptance(t *testing.T) {
	raw := `{"modules":[{"name":"题库"}]}`
	modules, err := parsePackageModules(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(modules) != 1 || len(modules[0].Acceptance) == 0 {
		t.Fatal("没有验收项时应给默认验收项")
	}
}

func TestParsePackageModulesIgnoresEmptyName(t *testing.T) {
	raw := `{"modules":[{"name":"  "},{"name":"课程管理"}]}`
	modules, err := parsePackageModules(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(modules) != 1 || modules[0].Name != "课程管理" {
		t.Fatalf("空模块名应被忽略: %+v", modules)
	}
}

func TestDocxText(t *testing.T) {
	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	xmlBody := `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
<w:p><w:r><w:t>需求一：登录</w:t></w:r></w:p>
<w:p><w:r><w:t>需求二：权限</w:t></w:r></w:p>
</w:body>
</w:document>`
	if _, err := w.Write([]byte(xmlBody)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	text, err := docxText(buf.Bytes())
	if err != nil {
		t.Fatalf("解析 docx 失败: %v", err)
	}
	if !strings.Contains(text, "需求一：登录") || !strings.Contains(text, "需求二：权限") {
		t.Fatalf("docx 文本不完整: %q", text)
	}
}

func TestURLSafeFilename(t *testing.T) {
	if got := urlSafeFilename("用户/权限"); got != "用户-权限" {
		t.Fatalf("文件名不安全: %s", got)
	}
	if got := urlSafeFilename("  "); got == "" {
		t.Fatal("空文件名应有兜底")
	}
}
