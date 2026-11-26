package plandoc

import "testing"

func TestRenderAndParseTemplate(t *testing.T) {
	stages := []string{"项目策划", "需求分析", "系统设计", "硬件设计", "采购生产", "开发实现", "测试出厂", "现场调试", "交付试用", "合同验收", "整改结项"}
	doc := Document{
		ProjectName:  "滨江园区能耗监测平台",
		ProjectCode:  "NW-2026-020",
		DocNo:        "NW-PLAN-001",
		Version:      "A",
		PreparedBy:   "冯占忠",
		ReviewedBy:   "杨盼盼",
		ApprovedBy:   "杨盼盼",
		Overview:     "建设能耗监测平台，覆盖采集、看板与告警。",
		Identifiers:  "项目代号 NW-2026-020。",
		Requirements: "采用 B/S 架构，支持 500 个采集点。",
		Indicators:   "采集成功率不低于 99%。",
		Standards:    []string{"《GB/T 8567-2006 计算机软件文档编制规范》"},
		Hardware:     []EnvRow{{Name: "服务器", Count: "1", Config: "8C16G"}},
		Software:     []EnvRow{{Name: "PostgreSQL", Count: "1", Config: "16"}},
		Network:      []EnvRow{{Name: "交换机", Count: "2", Config: "千兆"}},
		Staffing: []StaffRow{
			{Role: "项目经理", Count: "1", Days: "30"},
			{Role: "开发", Count: "3", Days: "60"},
		},
		Budget: []BudgetRow{
			{Item: "直接人工", Amount: "120000", Note: "3 人 2 月"},
			{Item: "差旅费", Amount: "8000", Note: ""},
		},
		Deliverables: []DeliverableRow{
			{Name: "需求规格说明书", Unit: "份", Count: "1", Note: ""},
		},
	}
	for i, stage := range stages {
		doc.Schedule = append(doc.Schedule, ScheduleRow{
			Stage: stage,
			Start: "2026-12-01",
			End:   "2026-12-0" + string(rune('1'+i%9)),
		})
	}

	data, err := Render(doc)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	parsed, err := ParseBytes(data)
	if err != nil {
		t.Fatalf("parse rendered: %v", err)
	}
	if parsed.ProjectName != doc.ProjectName {
		t.Fatalf("project name = %q", parsed.ProjectName)
	}
	if len(parsed.Schedule) != 11 {
		t.Fatalf("schedule rows = %d, want 11", len(parsed.Schedule))
	}
	if len(parsed.Budget) != 12 {
		t.Fatalf("budget rows = %d, want 12 (11 items + 合计)", len(parsed.Budget))
	}
	if len(parsed.Deliverables) != 1 {
		t.Fatalf("deliverables = %d, want 1", len(parsed.Deliverables))
	}
}
