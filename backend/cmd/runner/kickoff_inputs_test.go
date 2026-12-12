package main

import (
	"testing"

	"nwbd-dev-workstation/internal/sandbox"
)

func TestHasBidProposal(t *testing.T) {
	cases := []struct {
		name  string
		files []sandbox.InputFile
		want  bool
	}{
		{"空", nil, false},
		{"只有自动输入", []sandbox.InputFile{{Name: "00-合同初稿.docx"}, {Name: "01-项目策划.docx"}, {Name: "02-项目背景.md"}}, false},
		{"投标方案docx", []sandbox.InputFile{{Name: "投标技术方案.docx"}}, true},
		{"技术方案pdf", []sandbox.InputFile{{Name: "技术方案-v2.pdf"}}, true},
		{"参考素材ppt", []sandbox.InputFile{{Name: "参考素材-同类项目.pptx"}}, false},
		{"参考素材docx", []sandbox.InputFile{{Name: "参考-同类项目.docx"}}, false},
	}
	for _, c := range cases {
		if got := hasBidProposal(c.files); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestMergeInputFiles(t *testing.T) {
	user := []sandbox.InputFile{{Name: "投标技术方案.docx", Content: []byte("user")}}
	auto := []sandbox.InputFile{
		{Name: "00-合同初稿.docx", Content: []byte("auto")},
		{Name: "投标技术方案.docx", Content: []byte("auto-should-not-win")},
	}
	merged := mergeInputFiles(user, auto)
	if len(merged) != 2 {
		t.Fatalf("去重失败: %d", len(merged))
	}
	for _, f := range merged {
		if f.Name == "投标技术方案.docx" && string(f.Content) != "user" {
			t.Fatal("同名文件应以用户上传为准")
		}
	}
}

func TestAutoInputName(t *testing.T) {
	if got := autoInputName("合同.docx", "00-合同初稿", ""); got != "00-合同初稿-合同.docx" {
		t.Fatalf("前缀拼接不对: %s", got)
	}
	if got := autoInputName("00-合同初稿.docx", "00-合同初稿", ""); got != "00-合同初稿.docx" {
		t.Fatalf("已有前缀不应重复: %s", got)
	}
	if got := autoInputName("合同", "00-合同初稿", "application/pdf"); got != "00-合同初稿-合同.pdf" {
		t.Fatalf("缺扩展名时未按类型补: %s", got)
	}
}
