package plandoc

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ParseJSON 从模型输出中提取 JSON 并解析为 Document。
func ParseJSON(raw string) (*Document, error) {
	text := strings.TrimSpace(raw)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	text = strings.TrimSpace(text)
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("模型没有返回 JSON")
	}
	var doc Document
	if err := json.Unmarshal([]byte(text[start:end+1]), &doc); err != nil {
		return nil, fmt.Errorf("策划 JSON 解析失败: %w", err)
	}
	return &doc, nil
}

// PlainText 把策划内容转成复核可读的纯文本。
func (d Document) PlainText() string {
	if d.ProjectName == "" && len(d.Schedule) == 0 && len(d.Budget) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "项目名称：%s\n项目代号：%s\n", d.ProjectName, d.ProjectCode)
	if d.Overview != "" {
		fmt.Fprintf(&b, "项目概述：%s\n", d.Overview)
	}
	if len(d.Standards) > 0 {
		fmt.Fprintf(&b, "引用标准：%s\n", strings.Join(d.Standards, "；"))
	}
	if d.Indicators != "" {
		fmt.Fprintf(&b, "指标要求：%s\n", d.Indicators)
	}
	if len(d.Staffing) > 0 {
		b.WriteString("人员分配：\n")
		for _, row := range d.Staffing {
			if strings.TrimSpace(row.Role) == "" {
				continue
			}
			fmt.Fprintf(&b, "- %s：%s 人，%s 天\n", row.Role, row.Count, row.Days)
		}
	}
	if len(d.Schedule) > 0 {
		b.WriteString("进度计划：\n")
		for _, row := range d.Schedule {
			if strings.TrimSpace(row.Stage) == "" {
				continue
			}
			fmt.Fprintf(&b, "- %s：%s ~ %s\n", row.Stage, row.Start, row.End)
		}
	}
	if len(d.Budget) > 0 {
		b.WriteString("经费计划：\n")
		for _, row := range d.Budget {
			if strings.TrimSpace(row.Item) == "" {
				continue
			}
			fmt.Fprintf(&b, "- %s：%s 元\n", row.Item, row.Amount)
		}
	}
	if len(d.Deliverables) > 0 {
		b.WriteString("交付清单：\n")
		for _, row := range d.Deliverables {
			if strings.TrimSpace(row.Name) == "" {
				continue
			}
			fmt.Fprintf(&b, "- %s：%s %s\n", row.Name, row.Count, row.Unit)
		}
	}
	return b.String()
}
