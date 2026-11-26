package plandoc

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"fmt"
	"html"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed template.docx
var templateBytes []byte

// Template 返回内置的项目策划任务书模板（带 {{key}} 占位）。
func Template() []byte {
	out := make([]byte, len(templateBytes))
	copy(out, templateBytes)
	return out
}

var placeholderPattern = regexp.MustCompile(`\{\{([a-zA-Z0-9_]+)\}\}`)

// Render 用模板生成 docx。内容里的空值会替换为空。
func Render(doc Document) ([]byte, error) {
	values := templateValues(doc)
	return renderDocx(templateBytes, values)
}

func renderDocx(template []byte, values map[string]string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(template), int64(len(template)))
	if err != nil {
		return nil, fmt.Errorf("读取模板失败: %w", err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		content, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		if f.Name == "word/document.xml" {
			content = []byte(placeholderPattern.ReplaceAllStringFunc(string(content), func(token string) string {
				match := placeholderPattern.FindStringSubmatch(token)
				if len(match) != 2 {
					return ""
				}
				return xmlEscape(values[match[1]])
			}))
		}
		header := f.FileHeader
		w, err := zw.CreateHeader(&header)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(content); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func xmlEscape(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\n", "；")
	return html.EscapeString(value)
}

func templateValues(doc Document) map[string]string {
	values := map[string]string{
		"project_name":  doc.ProjectName,
		"project_code":  doc.ProjectCode,
		"doc_no":        doc.DocNo,
		"version":       doc.Version,
		"prepared_by":   doc.PreparedBy,
		"reviewed_by":   doc.ReviewedBy,
		"approved_by":   doc.ApprovedBy,
		"revision_date": time.Now().Format("2006-01-02"),
		"overview":      doc.Overview,
		"identifiers":   doc.Identifiers,
		"requirements":  doc.Requirements,
		"indicators":    doc.Indicators,
	}
	if values["version"] == "" {
		values["version"] = "A"
	}
	for i := 0; i < 3; i++ {
		values[fmt.Sprintf("standard_%d", i+1)] = ""
		if i < len(doc.Standards) {
			values[fmt.Sprintf("standard_%d", i+1)] = doc.Standards[i]
		}
	}

	fillEnv(values, "hw", doc.Hardware)
	fillEnv(values, "sw", doc.Software)
	fillEnv(values, "net", doc.Network)

	staffRoles := []string{"商务专员", "项目经理", "UI", "开发", "测试", "需求", "实施", "其他"}
	staffByRole := map[string]StaffRow{}
	totalCount, totalDays := 0.0, 0.0
	for _, row := range doc.Staffing {
		staffByRole[row.Role] = row
		if n, ok := number(row.Count); ok {
			totalCount += n
		}
		if n, ok := number(row.Days); ok {
			totalDays += n
		}
	}
	for i, role := range staffRoles {
		row := staffByRole[role]
		values[fmt.Sprintf("staff_%d_count", i+1)] = row.Count
		values[fmt.Sprintf("staff_%d_days", i+1)] = row.Days
	}
	values["staff_total_count"] = formatNumber(totalCount)
	values["staff_total_days"] = formatNumber(totalDays)

	stageOrder := []string{"项目策划", "需求分析", "系统设计", "硬件设计", "采购生产", "开发实现", "测试出厂", "现场调试", "交付试用", "合同验收", "整改结项"}
	scheduleByStage := map[string]ScheduleRow{}
	for _, row := range doc.Schedule {
		scheduleByStage[row.Stage] = row
	}
	for i, stage := range stageOrder {
		row := scheduleByStage[stage]
		values[fmt.Sprintf("sch_%d_start", i+1)] = row.Start
		values[fmt.Sprintf("sch_%d_end", i+1)] = row.End
		values[fmt.Sprintf("sch_%d_note", i+1)] = ""
	}

	budgetOrder := []string{"硬件费用", "直接人工", "软件采购服务", "差旅费", "会议费（会场）", "专家咨询费", "实施费用（驻场）", "检测测试费", "外协费", "智能体费用", "其他直接支出"}
	budgetByItem := map[string]BudgetRow{}
	totalBudget := 0.0
	for _, row := range doc.Budget {
		budgetByItem[row.Item] = row
		if n, ok := number(row.Amount); ok {
			totalBudget += n
		}
	}
	for i, item := range budgetOrder {
		row := budgetByItem[item]
		values[fmt.Sprintf("bud_%d_amount", i+1)] = row.Amount
		values[fmt.Sprintf("bud_%d_note", i+1)] = row.Note
	}
	values["bud_total"] = formatNumber(totalBudget)

	for i := 0; i < 9; i++ {
		values[fmt.Sprintf("del_%d_name", i+1)] = ""
		values[fmt.Sprintf("del_%d_unit", i+1)] = ""
		values[fmt.Sprintf("del_%d_count", i+1)] = ""
		values[fmt.Sprintf("del_%d_note", i+1)] = ""
		if i < len(doc.Deliverables) {
			row := doc.Deliverables[i]
			values[fmt.Sprintf("del_%d_name", i+1)] = row.Name
			values[fmt.Sprintf("del_%d_unit", i+1)] = row.Unit
			values[fmt.Sprintf("del_%d_count", i+1)] = row.Count
			values[fmt.Sprintf("del_%d_note", i+1)] = row.Note
		}
	}
	return values
}

func fillEnv(values map[string]string, prefix string, rows []EnvRow) {
	for i := 0; i < 3; i++ {
		values[fmt.Sprintf("%s_%d_name", prefix, i+1)] = ""
		values[fmt.Sprintf("%s_%d_count", prefix, i+1)] = ""
		values[fmt.Sprintf("%s_%d_config", prefix, i+1)] = ""
		if i < len(rows) {
			values[fmt.Sprintf("%s_%d_name", prefix, i+1)] = rows[i].Name
			values[fmt.Sprintf("%s_%d_count", prefix, i+1)] = rows[i].Count
			values[fmt.Sprintf("%s_%d_config", prefix, i+1)] = rows[i].Config
		}
	}
}

func number(raw string) (float64, bool) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, ",", ""))
	if raw == "" || strings.Contains(raw, "待定") || strings.Contains(raw, "*") {
		return 0, false
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false
	}
	return value, true
}

func formatNumber(value float64) string {
	if value <= 0 {
		return ""
	}
	if value == float64(int64(value)) {
		return strconv.FormatInt(int64(value), 10)
	}
	return strconv.FormatFloat(value, 'f', 1, 64)
}
