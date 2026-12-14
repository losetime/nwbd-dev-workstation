package main

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

// buildXlsx 用给定条目构造一个 xlsx（zip），条目名 → 文件内容。
func buildXlsx(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	// 固定写入顺序，保证测试可复现
	for i := 0; i < len(names); i++ {
		for j := i + 1; j < len(names); j++ {
			if names[j] < names[i] {
				names[i], names[j] = names[j], names[i]
			}
		}
	}
	for _, name := range names {
		f, err := w.Create(name)
		if err != nil {
			t.Fatalf("创建 zip 条目 %s 失败: %v", name, err)
		}
		if _, err := f.Write([]byte(entries[name])); err != nil {
			t.Fatalf("写入 zip 条目 %s 失败: %v", name, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("关闭 zip 失败: %v", err)
	}
	return buf.Bytes()
}

const sharedStringsXML = `<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="4" uniqueCount="4">
<si><t>设备名称</t></si>
<si><t>规格型号</t></si>
<si><t>机架式服务器</t></si>
<si><t>核心交换机</t></si>
</sst>`

func TestXlsxToTextSharedStrings(t *testing.T) {
	sheet := `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
<sheetData>
<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1" t="s"><v>2</v></c></row>
<row r="2"><c r="A2" t="s"><v>2</v></c><c r="C2"><v>2</v></c><c r="D2"><v>35000</v></c></row>
<row r="3"><c r="A3" t="s"><v>3</v></c><c r="C3"><v>1</v></c></row>
</sheetData>
</worksheet>`
	payload := buildXlsx(t, map[string]string{
		"xl/sharedStrings.xml":     sharedStringsXML,
		"xl/worksheets/sheet1.xml": sheet,
	})

	got, err := xlsxToText(payload)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	want := "设备名称 | 规格型号 | 机架式服务器\n" +
		"机架式服务器 |  | 2 | 35000\n" +
		"核心交换机 |  | 1\n"
	if got != want {
		t.Errorf("解析结果不一致\ngot:\n%q\nwant:\n%q", got, want)
	}
}

func TestXlsxToTextInlineString(t *testing.T) {
	// 全 inlineStr、没有 sharedStrings.xml 的写法（本项目技能脚本的输出格式）
	sheet := `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
<sheetData>
<row r="1"><c r="A1" t="inlineStr"><is><t>项目</t></is></c><c r="B1" t="inlineStr"><is><r><t>名</t></r><r><t>称</t></r></is></c></row>
</sheetData>
</worksheet>`
	payload := buildXlsx(t, map[string]string{
		"xl/worksheets/sheet1.xml": sheet,
	})

	got, err := xlsxToText(payload)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if got != "项目 | 名称\n" {
		t.Errorf("内联字符串解析结果=%q", got)
	}
}

func TestXlsxToTextCellWithoutRef(t *testing.T) {
	// 没有 r 属性的单元格按出现顺序落列
	sheet := `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
<sheetData>
<row><c t="inlineStr"><is><t>甲</t></is></c><c t="inlineStr"><is><t>乙</t></is></c></row>
</sheetData>
</worksheet>`
	payload := buildXlsx(t, map[string]string{
		"xl/worksheets/sheet1.xml": sheet,
	})
	got, err := xlsxToText(payload)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if got != "甲 | 乙\n" {
		t.Errorf("无 r 属性解析结果=%q", got)
	}
}

func TestXlsxToTextInvalidPayload(t *testing.T) {
	if _, err := xlsxToText([]byte("not a zip")); err == nil {
		t.Error("非法负载应当报错")
	}
}

func TestXlsxToTextNoWorksheet(t *testing.T) {
	payload := buildXlsx(t, map[string]string{
		"[Content_Types].xml": `<Types/>`,
	})
	_, err := xlsxToText(payload)
	if err == nil || !strings.Contains(err.Error(), "没有工作表") {
		t.Errorf("缺工作表时的错误=%v", err)
	}
}

func TestXlsxToTextTruncateLongTable(t *testing.T) {
	long := strings.Repeat("长", xlsxMaxChars+1000)
	sheet := `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
<sheetData>
<row r="1"><c r="A1" t="inlineStr"><is><t>` + long + `</t></is></c></row>
</sheetData>
</worksheet>`
	payload := buildXlsx(t, map[string]string{
		"xl/worksheets/sheet1.xml": sheet,
	})
	got, err := xlsxToText(payload)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if !strings.Contains(got, "已截断") {
		t.Error("超长表格应当截断并给出提示")
	}
	if len([]rune(got)) > xlsxMaxChars+100 {
		t.Errorf("截断后长度=%d，超出上限过多", len([]rune(got)))
	}
}

func TestColumnIndexOf(t *testing.T) {
	cases := map[string]int{
		"A1": 0, "B3": 1, "Z1": 25, "AA1": 26, "ab7": 27, "": -1, "12": -1,
	}
	for ref, want := range cases {
		if got := columnIndexOf(ref); got != want {
			t.Errorf("columnIndexOf(%q)=%d，期望 %d", ref, got, want)
		}
	}
}
