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
