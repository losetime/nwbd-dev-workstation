package plandoc

import (
	"archive/zip"
	"bytes"
	"os"
	"strings"
	"testing"
)

// buildDocx 造一个只含 word/document.xml 的最小 docx。
func buildDocx(t *testing.T, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	xml := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		body + `</w:body></w:document>`
	if _, err := w.Write([]byte(xml)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func p(text string) string {
	return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>`
}

func heading(text string) string {
	return `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
}

func table(rows [][]string) string {
	var sb strings.Builder
	sb.WriteString("<w:tbl>")
	for _, row := range rows {
		sb.WriteString("<w:tr>")
		for _, cell := range row {
			sb.WriteString("<w:tc>" + p(cell) + "</w:tc>")
		}
		sb.WriteString("</w:tr>")
	}
	sb.WriteString("</w:tbl>")
	return sb.String()
}

func TestParseSections(t *testing.T) {
	body := table([][]string{
		{"版  本", "A", "状  态", "CFC", "密  级", ""},
		{"标  题", "项目策划任务书"},
		{"编  号", "26HT001-102"},
		{"编  制", "张三"},
		{"审  核", "李四"},
		{"批  准", "王五"},
	}) +
		// 目录（应被跳过）
		p("目  录") + p("项目概述") + p("项目标识") + p("进度计划") +
		heading("项目策划任务书") +
		p("项目概述") + p("项目标识") +
		p("项目名称：************系统") + p("项目代号：26HT001") +
		p("引用标准") + p("《GJB438B-2009 军用软件开发文档通用要求》") + p("《GJB438B-2009 军用软件开发文档通用要求》") +
		p("技术要求") + p("运行环境（用户）") +
		p("硬件环境") + table([][]string{{"序号", "名称", "数量", "配置"}, {"", "服务器", "1", "8C16G"}}) +
		p("软件环境") + table([][]string{{"序号", "名称", "数量", "配置"}, {"", "Windows", "1", ""}}) +
		p("网络环境") + table([][]string{{"序号", "名称", "数量", "配置"}}) +
		p("指标要求") +
		p("人员分配") + table([][]string{{"序号", "岗位", "人数", "投入天数"}, {"", "开发", "3", "60"}}) +
		p("进度计划") + table([][]string{
		{"序号", "项目阶段", "开始时间", "结束时间"},
		{"", "项目策划", "2026.11.01", "2026.11.10"},
		{"", "开发实现", "2026.11.11", "2026.12.31"},
	}) +
		p("经费计划") + table([][]string{
		{"费用项", "费用", "备注"},
		{"1-硬件费用", "530000", ""},
		{"2-直接人工", "120000", ""},
	}) +
		p("项目风险识别") + table([][]string{
		{"序号", "风险类型（资源、进度、经费、客户、技术）", "风险描述", "解决方案", "备注"},
		{"1", "进度", "合同工期紧张", "提前启动长周期采购", "依据合同工期条款"},
		{"2", "技术", "国产化适配风险", "提前验证国产环境", ""},
	}) +
		p("项目交付清单") + table([][]string{
		{"序号", "名称", "单位", "数量", "备注（配置）"},
		{"", "软件系统", "套", "1", ""},
	})

	doc, err := ParseBytes(buildDocx(t, body))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if doc.Version != "A" || doc.DocNo != "26HT001-102" || doc.PreparedBy != "张三" {
		t.Fatalf("封面解析错误: %+v", doc)
	}
	if doc.ProjectCode != "26HT001" {
		t.Fatalf("项目代号 = %q", doc.ProjectCode)
	}
	if doc.ProjectName != "" {
		t.Fatalf("占位项目名称应忽略，得到 %q", doc.ProjectName)
	}
	if len(doc.Standards) != 1 {
		t.Fatalf("引用标准应去重为 1 条，得到 %v", doc.Standards)
	}
	if len(doc.Hardware) != 1 || doc.Hardware[0].Name != "服务器" {
		t.Fatalf("硬件环境 = %+v", doc.Hardware)
	}
	if len(doc.Staffing) != 1 || doc.Staffing[0].Role != "开发" || doc.Staffing[0].Days != "60" {
		t.Fatalf("人员分配 = %+v", doc.Staffing)
	}
	if len(doc.Schedule) != 2 || doc.Schedule[1].Stage != "开发实现" || doc.Schedule[1].End != "2026.12.31" {
		t.Fatalf("进度计划 = %+v", doc.Schedule)
	}
	if len(doc.Budget) != 2 || doc.Budget[1].Amount != "120000" {
		t.Fatalf("经费计划 = %+v", doc.Budget)
	}
	if len(doc.Risks) != 2 || doc.Risks[0].Type != "进度" || doc.Risks[0].Description != "合同工期紧张" ||
		doc.Risks[0].Solution != "提前启动长周期采购" || doc.Risks[0].Note != "依据合同工期条款" {
		t.Fatalf("项目风险识别 = %+v", doc.Risks)
	}
	if len(doc.Deliverables) != 1 || doc.Deliverables[0].Unit != "套" {
		t.Fatalf("交付清单 = %+v", doc.Deliverables)
	}
}

func TestParseNotDocx(t *testing.T) {
	if _, err := ParseBytes([]byte("not a zip")); err == nil {
		t.Fatal("非 docx 应报错")
	}
}

// TestParseLocalDocx 用真实模板跑一遍：NWBD_PLAN_DOCX 指向本地 docx 时生效。
func TestParseLocalDocx(t *testing.T) {
	path := os.Getenv("NWBD_PLAN_DOCX")
	if path == "" {
		t.Skip("未设置 NWBD_PLAN_DOCX")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := ParseBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s | 阶段 %d 经费 %d 风险 %d 人员 %d 交付 %d 标准 %d",
		doc, len(doc.Schedule), len(doc.Budget), len(doc.Risks), len(doc.Staffing), len(doc.Deliverables), len(doc.Standards))
	for _, s := range doc.Schedule {
		t.Logf("阶段 %s %s ~ %s", s.Stage, s.Start, s.End)
	}
	for _, b := range doc.Budget {
		t.Logf("经费 %s = %s", b.Item, b.Amount)
	}
}
