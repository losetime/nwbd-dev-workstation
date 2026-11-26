package main

import (
	"strings"
	"testing"

	"nwbd-dev-workstation/internal/store"
)

func TestCitationChecks(t *testing.T) {
	refs := []store.KnowledgeRef{{Ref: "K1"}, {Ref: "K2"}}
	if issues := citationChecks("依据 [K1] 和 [K2]", refs); len(issues) != 0 {
		t.Fatalf("有效引用不应报错：%v", issues)
	}
	issues := citationChecks("依据 [K3]，另见 [K3]", refs)
	if len(issues) != 1 {
		t.Fatalf("应只报一条无效引用，实际：%v", issues)
	}
	if !strings.Contains(issues[0], "K3") {
		t.Fatalf("应指出 K3：%s", issues[0])
	}
	if issues := citationChecks("依据 [K9]", nil); len(issues) != 0 {
		t.Fatalf("没有引用记录时不应硬校验：%v", issues)
	}
}

func TestGradeWeeklyOutput(t *testing.T) {
	output := "## 一、本周概览\n滨江园区项目处于需求分析阶段，需求对接已于 2026-11-24 完成 [K1]。"
	refs := []store.KnowledgeRef{{Ref: "K1"}}
	exp := evalExpectations{
		RequiredSections: []string{"本周概览", "数据附录"},
		MinChars:         10,
		MustInclude:      []string{"滨江园区", "需求分析"},
		MustNotInclude:   []string{"完成率 100%"},
		MustCite:         true,
	}
	checks := gradeWeeklyOutput(output, refs, exp)
	status, score, detail := gradeEval(checks)
	if status != "失败" {
		t.Fatalf("缺数据附录时应失败，实际 %s", status)
	}
	if score != 88 {
		t.Fatalf("8 项过 7 项应为 88 分，实际 %d", score)
	}
	if !strings.Contains(detail, "数据附录") {
		t.Fatalf("失败原因应包含缺失章节：%s", detail)
	}

	// 引用编号不存在必须单独报错。
	bad := gradeWeeklyOutput("## 本周概览\n[K7] 完成率 100%", refs,
		evalExpectations{MustCite: true, MustNotInclude: []string{"完成率 100%"}})
	_, _, badDetail := gradeEval(bad)
	if !strings.Contains(badDetail, "K7") {
		t.Fatalf("应报无效引用 K7：%s", badDetail)
	}
	if !strings.Contains(badDetail, "完成率 100%") {
		t.Fatalf("应报不该出现的内容：%s", badDetail)
	}
}

func TestGradeEvalAllPassed(t *testing.T) {
	status, score, detail := gradeEval([]evalCheck{{Name: "a", Passed: true}, {Name: "b", Passed: true}})
	if status != "通过" || score != 100 || detail != "" {
		t.Fatalf("全部通过应 100 分无明细，实际 %s %d %q", status, score, detail)
	}
}
