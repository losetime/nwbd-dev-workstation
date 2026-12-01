package main

import (
	"testing"
	"time"

	"nwbd-dev-workstation/internal/filemanage"
)

func TestPageProjectID(t *testing.T) {
	cases := []struct {
		url  string
		want string
		ok   bool
	}{
		{"https://files.nwbd.net/projects/01M8847HA25EJRDWWZMNM8ACC9", "01M8847HA25EJRDWWZMNM8ACC9", true},
		{"https://files.nwbd.net/projects/01M8847HA25EJRDWWZMNM8ACC9?folder=x", "01M8847HA25EJRDWWZMNM8ACC9", true},
		{"https://files.nwbd.net/nwbd-file-manage/projects/01M8847HA25EJRDWWZMNM8ACC9/a.pdf?X-Amz-Signature=x", "", false},
		{"https://example.com/api/files/01M8847HA25EJRDWWZMNM8ACC9/download", "", false},
	}
	for _, c := range cases {
		got, ok := pageProjectID(c.url)
		if got != c.want || ok != c.ok {
			t.Fatalf("pageProjectID(%q)=(%q,%v)，期望 (%q,%v)", c.url, got, ok, c.want, c.ok)
		}
	}
}

func TestPickContractDraft(t *testing.T) {
	now := time.Now()
	old := now.Add(-2 * time.Hour)
	files := []filemanage.PublicFile{
		{Name: "某装备_项目策划任务书.docx", FolderPath: "立项与策划", Ext: "docx", Source: "dev-workstation", CreatedAt: &now},
		{Name: "中标通知书.pdf", FolderPath: "售前与合同签订", Ext: "pdf", Source: "web", CreatedAt: &now},
		{Name: "合同测试初稿.pdf", FolderPath: "售前与合同签订", Ext: "pdf", Source: "web", CreatedAt: &old},
	}
	got := pickContractDraft(files)
	if got == nil || got.Name != "合同测试初稿.pdf" {
		t.Fatalf("应选合同初稿，实际 %+v", got)
	}
}

func TestPickContractDraftNewestWhenNoKeyword(t *testing.T) {
	now := time.Now()
	old := now.Add(-time.Hour)
	files := []filemanage.PublicFile{
		{Name: "扫描件A.pdf", FolderPath: "售前与合同签订", Ext: "pdf", Source: "web", CreatedAt: &old},
		{Name: "扫描件B.pdf", FolderPath: "售前与合同签订", Ext: "pdf", Source: "web", CreatedAt: &now},
	}
	got := pickContractDraft(files)
	if got == nil || got.Name != "扫描件B.pdf" {
		t.Fatalf("没有关键词时应取最新，实际 %+v", got)
	}
}

func TestPickContractDraftSkipsInternalOutputs(t *testing.T) {
	now := time.Now()
	files := []filemanage.PublicFile{
		{Name: "项目策划书.docx", FolderPath: "立项与策划", Ext: "docx", Source: "dev-workstation", CreatedAt: &now},
	}
	if got := pickContractDraft(files); got != nil {
		t.Fatalf("不应选研发系统自己的产出，实际 %+v", got)
	}
}
