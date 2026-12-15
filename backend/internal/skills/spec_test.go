package skills

import "testing"

func TestParseManifestScalarOptional(t *testing.T) {
	m, err := ParseManifest("---\nname: demo\ndescription: d\ninputs: optional\n---\n# x\n")
	if err != nil {
		t.Fatal(err)
	}
	if !m.InputsDeclared || len(m.Inputs) != 0 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
}

func TestParseManifestInputList(t *testing.T) {
	text := `---
name: demo
description: 演示
outputs: multiple
inputs:
  - key: requirements_analysis
    title: 需求分析报告
    required: true
    accept: [docx, pdf]
    source: upstream
  - key: extra
    title: 参考材料
    accept: [".DOCX"]
---
`
	m, err := ParseManifest(text)
	if err != nil {
		t.Fatal(err)
	}
	if !m.InputsDeclared || len(m.Inputs) != 2 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	if !m.MultiOutput {
		t.Fatal("outputs: multiple should enable multi output")
	}
	if m.Inputs[0].Source != "upstream" || !m.Inputs[0].Required {
		t.Fatalf("first spec = %+v", m.Inputs[0])
	}
	if m.Inputs[0].Accept[0] != ".docx" || m.Inputs[0].Accept[1] != ".pdf" {
		t.Fatalf("accept = %v", m.Inputs[0].Accept)
	}
	if m.Inputs[1].Source != "optional" || m.Inputs[1].Accept[0] != ".docx" {
		t.Fatalf("second spec = %+v", m.Inputs[1])
	}
}

func TestParseManifestInputMatch(t *testing.T) {
	text := `---
name: demo
description: 演示
inputs:
  - key: srs
    title: 需求规格说明书（评审修改版）
    required: true
    accept: [docx]
    source: upstream
    from: [TT10]
    match: "  需求规格说明书 "
  - key: test_plan
    source: upstream
    from: [TT04]
---
`
	m, err := ParseManifest(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Inputs) != 2 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	if m.Inputs[0].Match != "需求规格说明书" {
		t.Fatalf("match = %q, 应去掉首尾空白", m.Inputs[0].Match)
	}
	if m.Inputs[0].From[0] != "TT10" {
		t.Fatalf("from = %v", m.Inputs[0].From)
	}
	// match 是可选字段，不声明时为空（不做过滤）。
	if m.Inputs[1].Match != "" {
		t.Fatalf("match should default empty, got %q", m.Inputs[1].Match)
	}
}

func TestParseManifestSkipSections(t *testing.T) {
	text := `---
name: demo
description: 演示
inputs:
  - key: factory_test
    title: 出厂测试
    required: true
    accept: [docx]
    source: upstream
    from: [TT23]
    skip_sections: ["5.1.5"]
---
`
	m, err := ParseManifest(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Inputs) != 1 || len(m.Inputs[0].SkipSections) != 1 || m.Inputs[0].SkipSections[0] != "5.1.5" {
		t.Fatalf("skip_sections not parsed: %+v", m.Inputs)
	}
}
