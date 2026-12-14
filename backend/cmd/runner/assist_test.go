package main

import (
	"testing"

	"nwbd-dev-workstation/internal/sandbox"
	"nwbd-dev-workstation/internal/store"
)

func TestAssistInputNameKeepsExtension(t *testing.T) {
	cases := []struct {
		fallback string
		original string
		want     string
	}{
		{"采购清单结果表.xlsx", "采购清单结果表.xlsx", "采购清单结果表.xlsx"},
		{"合同技术要求.docx", "合同技术要求.PDF", "合同技术要求.pdf"},
		{"项目策划任务书.docx", "项目策划任务书", "项目策划任务书.docx"},
	}
	for _, c := range cases {
		got := assistInputName(c.fallback, c.original)
		if got != c.want {
			t.Errorf("assistInputName(%q, %q) = %q, want %q", c.fallback, c.original, got, c.want)
		}
	}
}

func TestAssistInputsRequireAllFiles(t *testing.T) {
	assist := &store.TaskAssist{
		InputResultName:   "结果.xlsx",
		InputResult:       []byte("PK\x03\x04"),
		InputContractName: "合同.pdf",
		InputContract:     []byte("%PDF"),
	}
	if _, err := assistInputs(assist); err == nil {
		t.Fatal("缺少项目策划任务书时应报错")
	}

	assist.InputPlanName = "策划.docx"
	assist.InputPlan = []byte("PK\x03\x04")
	inputs, err := assistInputs(assist)
	if err != nil {
		t.Fatalf("输入完整时不应报错：%v", err)
	}
	if len(inputs) != 3 || inputs[0].Name != "采购清单结果表.xlsx" ||
		inputs[1].Name != "合同技术要求.pdf" || inputs[2].Name != "项目策划任务书.docx" {
		t.Fatalf("输入文件名不符合约定：%+v", inputs)
	}
}

func TestPickAssistXLSX(t *testing.T) {
	outputs := []sandbox.OutputFile{
		{Name: "qa.md", Content: []byte("ok")},
		{Name: "采购结果.docx", Content: []byte("docx")},
		{Name: "采购核对意见.xlsx", Content: []byte("PK\x03\x04")},
	}
	file, ok := pickAssistXLSX(outputs)
	if !ok || file.Name != "采购核对意见.xlsx" {
		t.Fatalf("应优先选择 xlsx，得到 %+v ok=%v", file, ok)
	}
	if _, ok := pickAssistXLSX(outputs[:2]); ok {
		t.Fatal("没有 xlsx 时不应返回成功")
	}
}
