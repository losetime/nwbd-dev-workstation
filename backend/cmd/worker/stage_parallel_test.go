package main

import (
	"testing"

	"nwbd-dev-workstation/internal/store"
)

// parallelTestBook 造一条含并行支线的流程：
// 1 项目策划 → 2 需求分析 → 3 系统设计 → 4 硬件设计 → 5 采购生产(并行) → 6 开发实现 → 7 测试出厂
// 其中「采购生产」blocking=false、start_after=系统设计。
func parallelTestBook() *store.Playbook {
	return &store.Playbook{
		ID:          "pb_test",
		ProjectType: "合同实施项目",
		Status:      "已发布",
		Stages: []store.PlaybookStage{
			{Key: "项目策划", Name: "项目策划", SortOrder: 1, Blocking: true},
			{Key: "需求分析", Name: "需求分析", SortOrder: 2, Blocking: true},
			{Key: "系统设计", Name: "系统设计", SortOrder: 3, Blocking: true},
			{Key: "硬件设计", Name: "硬件设计", SortOrder: 4, Blocking: true, Optional: true},
			{Key: "采购生产", Name: "采购生产", SortOrder: 5, Blocking: false, StartAfter: "系统设计"},
			{Key: "开发实现", Name: "开发实现", SortOrder: 6, Blocking: true},
			{Key: "测试出厂", Name: "测试出厂", SortOrder: 7, Blocking: true},
		},
	}
}

// TestNextBlockingStageSkipsParallel 覆盖：下一阶段跳过并行阶段。
func TestNextBlockingStageSkipsParallel(t *testing.T) {
	book := parallelTestBook()
	cases := map[string]string{
		"项目策划":   "需求分析", // 正常串行
		"系统设计":   "硬件设计", // 下一个就是阻塞阶段
		"硬件设计":   "开发实现", // 关键：跳过并行的「采购生产」
		"采购生产":   "开发实现", // 并行阶段自己之后仍是阻塞阶段
		"测试出厂":   "",     // 最后一个阶段之后没有下一阶段
		"不存在的阶段": "",     // 找不到当前阶段 → 空（与原 stageAfter 行为一致）
	}
	for current, want := range cases {
		if got := nextBlockingStage(book, current); got != want {
			t.Errorf("nextBlockingStage(%q)=%q，期望 %q", current, got, want)
		}
	}
	if got := nextBlockingStage(nil, "系统设计"); got != "" {
		t.Errorf("nil playbook 应返回空，got %q", got)
	}
	// 全并行的流程里没有阻塞阶段可推进
	allParallel := &store.Playbook{Stages: []store.PlaybookStage{
		{Key: "A", Blocking: false}, {Key: "B", Blocking: false},
	}}
	if got := nextBlockingStage(allParallel, "A"); got != "" {
		t.Errorf("全部并行时应无下一阻塞阶段，got %q", got)
	}
}

// TestStageGateEligibleSkipsParallel 覆盖：并行阶段不参与门禁。
func TestStageGateEligibleSkipsParallel(t *testing.T) {
	book := parallelTestBook()
	if stageGateEligible(book, "采购生产", "开发实现") {
		t.Error("并行阶段不应评估门禁")
	}
	if !stageGateEligible(book, "开发实现", "开发实现") {
		t.Error("当前阻塞阶段应评估门禁")
	}
	if stageGateEligible(book, "开发实现", "测试出厂") {
		t.Error("非当前阶段（历史/跨阶段任务）不应评估门禁")
	}
	// 没有流程定义时保持原行为：照常评估
	if !stageGateEligible(nil, "开发实现", "开发实现") {
		t.Error("book 为 nil 时应评估门禁")
	}
	if isParallelStage(book, "开发实现") || !isParallelStage(book, "采购生产") {
		t.Error("isParallelStage 判断错误")
	}
}

// TestParallelStageAllDone 覆盖：并行阶段完成判定（只更新自己里程碑的前置条件）。
func TestParallelStageAllDone(t *testing.T) {
	if parallelStageAllDone(nil) {
		t.Error("没有任务（缺任务模板）不应算完成")
	}
	if parallelStageAllDone([]store.StageTask{{Status: "进行中"}}) {
		t.Error("有未完成任务不应算完成")
	}
	if parallelStageAllDone([]store.StageTask{
		{Status: "已完成"}, {Status: "已完成", ReviewStatus: "待复核"},
	}) {
		t.Error("还有待复核任务不应算完成")
	}
	if parallelStageAllDone([]store.StageTask{
		{Status: "已完成", ReviewStatus: "通过"}, {Status: "已完成"},
	}) != true {
		t.Error("全部完成且复核通过应算完成")
	}
}

// TestParallelStageReady 覆盖：并行阶段启动时机（start_after / 默认前一阶段）。
func TestParallelStageReady(t *testing.T) {
	book := parallelTestBook()

	status := map[string]string{"系统设计": "进行中", "采购生产": "未开始"}
	if parallelStageReady(book, status, "采购生产") {
		t.Error("start_after 还在进行中时不应启动")
	}
	status["系统设计"] = "已完成"
	if !parallelStageReady(book, status, "采购生产") {
		t.Error("start_after 完成后应启动")
	}
	status["系统设计"] = "不适用" // 被跳过的前置阶段也算走过
	if !parallelStageReady(book, status, "采购生产") {
		t.Error("start_after 为不适用时应启动")
	}
	if parallelStageReady(book, status, "开发实现") {
		// 开发实现 start_after 为空 → 默认前一阶段「采购生产」，尚未完成
		t.Error("默认前一阶段未完成时不应启动")
	}
	status["采购生产"] = "已完成"
	if !parallelStageReady(book, status, "开发实现") {
		t.Error("默认前一阶段完成后应启动")
	}
	if parallelStageReady(book, status, "不存在的阶段") {
		t.Error("阶段不在流程里不应启动")
	}
}
