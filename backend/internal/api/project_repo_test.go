package api

import (
	"testing"

	"nwbd-dev-workstation/internal/store"
)

func TestNormalizeRepoURL(t *testing.T) {
	valid := []string{
		"git@git.nwbd.net:course/exam.git",
		"https://git.nwbd.net/course/exam.git",
		"ssh://git@git.nwbd.net/course/exam.git",
		"https://git.nwbd.net/group/sub/repo",
	}
	for _, raw := range valid {
		got, err := NormalizeRepoURL("  " + raw + "  ")
		if err != nil {
			t.Fatalf("%q 应通过校验：%v", raw, err)
		}
		if got != raw {
			t.Fatalf("%q 规整后 = %q", raw, got)
		}
	}

	if got, err := NormalizeRepoURL("   "); err != nil || got != "" {
		t.Fatalf("空地址应表示未绑定，got=%q err=%v", got, err)
	}

	invalid := []string{
		"not-a-repo",
		"ftp://git.nwbd.net/course/exam.git",
		"https://git.nwbd.net",
		"https://user:secret@git.nwbd.net/course/exam.git",
		"git@git.nwbd.net:",
		"git@git.nwbd.net:course/exam repo.git",
	}
	for _, raw := range invalid {
		if _, err := NormalizeRepoURL(raw); err == nil {
			t.Fatalf("%q 应校验失败", raw)
		}
	}
}

func TestNormalizeRepoBranch(t *testing.T) {
	cases := map[string]string{
		"":            "main",
		"main":        "main",
		"release/1.0": "release/1.0",
		" feature ":   "feature",
	}
	for raw, want := range cases {
		got, err := NormalizeRepoBranch(raw)
		if err != nil || got != want {
			t.Fatalf("%q => %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"-x", "a..b", "main/", "feat branch", "release."} {
		if _, err := NormalizeRepoBranch(raw); err == nil {
			t.Fatalf("%q 应校验失败", raw)
		}
	}
}

func TestRepoRequiredForTask(t *testing.T) {
	coding := &store.BoardTask{TaskTypeCode: "TT18"}
	if !repoRequiredForTask(coding, "") {
		t.Fatal("编码任务未绑定仓库时应拦截")
	}
	if repoRequiredForTask(coding, "git@git.nwbd.net:course/exam.git") {
		t.Fatal("已绑定仓库时不应拦截")
	}
	if !repoRequiredForTask(&store.BoardTask{TaskTypeCode: "TT19"}, "  ") {
		t.Fatal("自测试任务未绑定仓库时也应拦截")
	}
	for _, code := range []string{"TT01", "TT07", "TT33"} {
		if repoRequiredForTask(&store.BoardTask{TaskTypeCode: code}, "") {
			t.Fatalf("%s 不是编码任务，不应拦截", code)
		}
	}
}

func TestCanBindTaskRepo(t *testing.T) {
	task := &store.BoardTask{OwnerID: "dev-1", TaskTypeCode: "TT18"}
	if !canBindTaskRepo(task, "dev-1", false) {
		t.Fatal("???????????")
	}
	if !canBindTaskRepo(task, "pm-1", true) {
		t.Fatal("??????????")
	}
	if canBindTaskRepo(task, "other-1", false) {
		t.Fatal("???????????")
	}
	if canBindTaskRepo(nil, "dev-1", true) {
		t.Fatal("???????")
	}
}
