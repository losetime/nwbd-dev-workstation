package main

import (
	"strings"
	"testing"

	"nwbd-dev-workstation/internal/plandoc"
	"nwbd-dev-workstation/internal/store"
)

func TestPlanContentChecksIgnoresSkippedStages(t *testing.T) {
	active := []string{"项目策划", "需求分析", "系统设计", "采购生产", "开发实现", "测试出厂", "合同验收", "整改结项"}
	skipped := map[string]bool{"硬件设计": true, "现场调试": true, "交付试用": true}
	milestones := []store.Milestone{
		{Stage: "项目策划"}, {Stage: "需求分析"}, {Stage: "系统设计"},
		{Stage: "硬件设计"}, {Stage: "采购生产"}, {Stage: "开发实现"},
		{Stage: "测试出厂"}, {Stage: "现场调试"}, {Stage: "交付试用"},
		{Stage: "合同验收"}, {Stage: "整改结项"},
	}
	doc := &plandoc.Document{ProjectName: "课程考核管理系统", ProjectCode: "26HT112"}
	for _, stage := range active {
		doc.Schedule = append(doc.Schedule, plandoc.ScheduleRow{Stage: stage, Start: "2026-12-16", End: "2026-12-31"})
	}
	issues := planContentChecks(doc, &store.Project{Name: "课程考核管理系统", Code: "26HT112"}, milestones, skipped)
	if len(issues) != 0 {
		t.Fatalf("跳过阶段不应参与日期校验，got %v", issues)
	}

	doc.Schedule = doc.Schedule[1:]
	issues = planContentChecks(doc, &store.Project{Name: "课程考核管理系统", Code: "26HT112"}, milestones, skipped)
	if len(issues) != 1 || !strings.Contains(issues[0], "1 个阶段") {
		t.Fatalf("启用阶段缺日期仍应报错，got %v", issues)
	}
}
