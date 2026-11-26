package main

import (
	"testing"

	"nwbd-dev-workstation/internal/store"
)

func TestChooseAssignee(t *testing.T) {
	members := []store.AssignableMember{
		{UserID: "pm", Name: "项目经理", ProjectRole: "项目经理", OpenTasks: 0},
		{UserID: "dev-a", Name: "开发甲", ProjectRole: "软件开发", OpenTasks: 3},
		{UserID: "dev-b", Name: "开发乙", ProjectRole: "软件开发", OpenTasks: 1},
		{UserID: "test-a", Name: "测试甲", ProjectRole: "测试", OpenTasks: 2},
	}
	if got, ok := chooseAssignee(members, "impl"); !ok || got.UserID != "dev-b" {
		t.Fatalf("impl 应派给负载最低的开发乙，实际 %+v", got)
	}
	if got, ok := chooseAssignee(members, "review"); !ok || got.UserID != "test-a" {
		t.Fatalf("review 应派给测试甲，实际 %+v", got)
	}
	if _, ok := chooseAssignee(members, "doc.write"); ok {
		t.Fatal("doc.write 不应自动派单")
	}

	onlyPM := []store.AssignableMember{{UserID: "pm", ProjectRole: "项目经理"}}
	if _, ok := chooseAssignee(onlyPM, "impl"); ok {
		t.Fatal("没有匹配角色时不应派单")
	}
}
