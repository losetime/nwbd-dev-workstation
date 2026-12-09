package main

import (
	"testing"
	"time"

	"nwbd-dev-workstation/internal/nextcloud"
)

func TestIsNextcloudURL(t *testing.T) {
	base := "https://files.workbench.nwbd.net"
	cases := map[string]bool{
		"https://files.workbench.nwbd.net/apps/files/folders/4764?dir=/项目/26HT112/售前与合同签订": true,
		"https://files.workbench.nwbd.net/remote.php/dav/files/svc/项目/a.pdf":              true,
		"https://files.workbench.nwbd.net/s/abcdef/download":                              false,
		"https://example.com/文件.pdf":                                                      false,
	}
	for raw, want := range cases {
		if got := isNextcloudURL(base, raw); got != want {
			t.Fatalf("isNextcloudURL(%q)=%v，期望 %v", raw, got, want)
		}
	}
}

func TestPickDraftFile(t *testing.T) {
	older := time.Now().Add(-time.Hour)
	items := []nextcloud.FileInfo{
		{Name: "合同扫描件.pdf", Modified: older},
		{Name: "合同初稿.docx", Modified: time.Now()},
		{Name: "说明.txt"},
		{Name: "子目录", IsDir: true},
	}
	best := pickDraftFile(items)
	if best == nil || best.Name != "合同初稿.docx" {
		t.Fatalf("挑中的文件不对: %+v", best)
	}
}

func TestIsDraftExt(t *testing.T) {
	for _, name := range []string{"a.pdf", "A.DOCX", "合同.Doc"} {
		if !isDraftExt(name) {
			t.Fatalf("%q 应识别为初稿", name)
		}
	}
	if isDraftExt("a.txt") {
		t.Fatal("txt 不应识别为初稿")
	}
}
