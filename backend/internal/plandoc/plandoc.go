// Package plandoc 解析「项目策划任务书」docx。
//
// 只取项目详情要用的内容（进度计划、经费计划、人员分配、交付清单等），
// 不保留排版。解析按段落文字定位章节，不依赖自动编号，WPS/Word 导出的模板都能认。
package plandoc

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Document 是策划书解析结果（只留项目详情需要的字段）。
type Document struct {
	Title       string `json:"title"`
	Version     string `json:"version"`
	DocNo       string `json:"doc_no"`
	PreparedBy  string `json:"prepared_by"`
	ReviewedBy  string `json:"reviewed_by"`
	ApprovedBy  string `json:"approved_by"`
	ProjectName string `json:"project_name"`
	ProjectCode string `json:"project_code"`

	Overview     string `json:"overview"`
	Identifiers  string `json:"identifiers"`
	Requirements string `json:"requirements"`

	Standards  []string `json:"standards"`
	Indicators string   `json:"indicators"`

	Hardware []EnvRow `json:"hardware"`
	Software []EnvRow `json:"software"`
	Network  []EnvRow `json:"network"`

	Staffing     []StaffRow       `json:"staffing"`
	Schedule     []ScheduleRow    `json:"schedule"`
	Budget       []BudgetRow      `json:"budget"`
	Risks        []RiskRow        `json:"risks"`
	Deliverables []DeliverableRow `json:"deliverables"`
}

// EnvRow 是运行环境表一行（硬件/软件/网络通用）。
type EnvRow struct {
	Name   string `json:"name"`
	Count  string `json:"count"`
	Config string `json:"config"`
}

// StaffRow 是人员分配表一行。
type StaffRow struct {
	Role  string `json:"role"`
	Count string `json:"count"`
	Days  string `json:"days"`
}

// ScheduleRow 是进度计划表一行。
type ScheduleRow struct {
	Stage string `json:"stage"`
	Start string `json:"start"`
	End   string `json:"end"`
}

// BudgetRow 是经费计划表一行。
type BudgetRow struct {
	Item   string `json:"item"`
	Amount string `json:"amount"`
	Note   string `json:"note"`
}

// RiskRow 是项目风险识别表一行。
type RiskRow struct {
	Type        string `json:"type"`
	Description string `json:"description"`
	Solution    string `json:"solution"`
	Note        string `json:"note"`
}

// DeliverableRow 是项目交付清单一行。
type DeliverableRow struct {
	Name  string `json:"name"`
	Unit  string `json:"unit"`
	Count string `json:"count"`
	Note  string `json:"note"`
}

// ErrNotDocx 表示上传的不是可解析的 .docx。
var ErrNotDocx = errors.New("不是可解析的 .docx 文件")

const maxDocumentXML = 32 << 20

// ParseBytes 解析 docx 字节；文件不是 docx 时返回 ErrNotDocx。
func ParseBytes(data []byte) (*Document, error) {
	blocks, err := docxBlocks(data)
	if err != nil {
		return nil, err
	}
	return interpret(blocks), nil
}

// PlainTextBytes 抽取 docx 正文纯文本：段落逐行输出，表格按行列拼接。
// 用于复核等需要阅读通用 docx 的场景，不复用项目策划的章节解释。
func PlainTextBytes(data []byte) (string, error) {
	blocks, err := docxBlocks(data)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, blk := range blocks {
		if blk.table {
			for _, row := range blk.rows {
				line := strings.TrimSpace(strings.Join(row, " | "))
				if line != "" {
					b.WriteString(line)
					b.WriteString("\n")
				}
			}
			continue
		}
		if t := strings.TrimSpace(blk.text); t != "" {
			b.WriteString(t)
			b.WriteString("\n")
		}
	}
	return b.String(), nil
}

// docxBlocks 读取 word/document.xml 并拆成段落与表格。
func docxBlocks(data []byte) ([]block, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, ErrNotDocx
	}
	var docFile *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			docFile = f
			break
		}
	}
	if docFile == nil {
		return nil, ErrNotDocx
	}
	rc, err := docFile.Open()
	if err != nil {
		return nil, ErrNotDocx
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, maxDocumentXML))
	if err != nil || len(raw) == 0 {
		return nil, ErrNotDocx
	}
	blocks, err := readBlocks(raw)
	if err != nil {
		return nil, ErrNotDocx
	}
	return blocks, nil
}

// block 是正文里的一段文字或一张表。
type block struct {
	table bool
	text  string
	// level 是 Word 大纲级别（0 = 一级标题），-1 表示没有
	level int
	rows  [][]string
}

// readBlocks 把 word/document.xml 拆成按顺序排列的段落与表格。
func readBlocks(raw []byte) ([]block, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = false

	var (
		blocks []block
		para   strings.Builder
		cell   strings.Builder
		cells  []string
		rows   [][]string
		depth  int
		level  int
		inText bool
	)

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p":
				para.Reset()
				level = -1
			case "outlineLvl":
				if v := attr(t, "val"); v != "" {
					if n, err := strconv.Atoi(v); err == nil {
						level = n
					}
				}
			case "tbl":
				depth++
				if depth == 1 {
					rows = nil
				}
			case "tr":
				if depth == 1 {
					cells = nil
				}
			case "tc":
				if depth == 1 {
					cell.Reset()
				}
			case "t":
				inText = true
			case "tab", "br":
				if depth == 0 {
					para.WriteString(" ")
				} else {
					cell.WriteString(" ")
				}
			}
		case xml.CharData:
			if inText {
				para.WriteString(string(t))
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				text := clean(para.String())
				if depth > 0 {
					// 单元格里的多个段落用空格拼成一行
					if text != "" {
						if cell.Len() > 0 {
							cell.WriteString(" ")
						}
						cell.WriteString(text)
					}
				} else if text != "" {
					blocks = append(blocks, block{text: text, level: level})
				}
				para.Reset()
			case "tc":
				if depth == 1 {
					cells = append(cells, clean(cell.String()))
				}
			case "tr":
				if depth == 1 {
					rows = append(rows, append([]string{}, cells...))
				}
			case "tbl":
				if depth > 0 {
					depth--
				}
				if depth == 0 {
					blocks = append(blocks, block{table: true, rows: rows})
				}
			}
		}
	}
	return blocks, nil
}

func attr(t xml.StartElement, name string) string {
	for _, a := range t.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// clean 折叠空白（含全角空格），保留文字。
func clean(s string) string {
	s = strings.ReplaceAll(s, "\u3000", " ")
	s = strings.ReplaceAll(s, "\u00a0", " ")
	return strings.Join(strings.Fields(s), " ")
}

var leadingNumber = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*[.、)）]?`)

// canonical 去掉空格与自动编号前缀，用于章节名比较。
func canonical(text string) string {
	s := strings.ReplaceAll(text, " ", "")
	s = leadingNumber.ReplaceAllString(s, "")
	return strings.Trim(s, "：:")
}

var sectionAliases = map[string]string{
	"项目概述":     "项目概述",
	"项目标识":     "项目标识",
	"引用标准":     "引用标准",
	"技术要求":     "技术要求",
	"运行环境（用户）": "运行环境",
	"运行环境(用户)": "运行环境",
	"运行环境":     "运行环境",
	"硬件环境":     "硬件环境",
	"软件环境":     "软件环境",
	"网络环境":     "网络环境",
	"指标要求":     "指标要求",
	"人员分配":     "人员分配",
	"进度计划":     "进度计划",
	"经费计划":     "经费计划",
	"项目风险识别":   "项目风险识别",
	"项目交付清单":   "项目交付清单",
}

// interpret 按章节把段落与表格归位。
func interpret(blocks []block) *Document {
	doc := &Document{
		Standards: []string{}, Hardware: []EnvRow{}, Software: []EnvRow{}, Network: []EnvRow{},
		Staffing: []StaffRow{}, Schedule: []ScheduleRow{}, Budget: []BudgetRow{},
		Risks: []RiskRow{}, Deliverables: []DeliverableRow{},
	}

	start := bodyStart(blocks)
	readCover(doc, blocks[:start])

	section := ""
	for _, b := range blocks[start:] {
		if b.table {
			switch section {
			case "硬件环境":
				doc.Hardware = append(doc.Hardware, envRows(b.rows)...)
			case "软件环境":
				doc.Software = append(doc.Software, envRows(b.rows)...)
			case "网络环境":
				doc.Network = append(doc.Network, envRows(b.rows)...)
			case "人员分配":
				doc.Staffing = append(doc.Staffing, staffRows(b.rows)...)
			case "进度计划":
				doc.Schedule = append(doc.Schedule, scheduleRows(b.rows)...)
			case "经费计划":
				doc.Budget = append(doc.Budget, budgetRows(b.rows)...)
			case "项目风险识别":
				doc.Risks = append(doc.Risks, riskRows(b.rows)...)
			case "项目交付清单":
				doc.Deliverables = append(doc.Deliverables, deliverableRows(b.rows)...)
			}
			continue
		}

		if v, ok := afterColon(b.text, "项目名称"); ok {
			if !placeholder(v) {
				doc.ProjectName = v
			}
			continue
		}
		if v, ok := afterColon(b.text, "项目代号"); ok {
			if !placeholder(v) {
				doc.ProjectCode = v
			}
			continue
		}

		key := canonical(b.text)
		if name, ok := sectionAliases[key]; ok {
			section = name
			continue
		}
		switch section {
		case "引用标准":
			if strings.HasPrefix(strings.TrimSpace(b.text), "《") && !containsString(doc.Standards, b.text) {
				doc.Standards = append(doc.Standards, b.text)
			}
		case "指标要求":
			if doc.Indicators == "" {
				doc.Indicators = b.text
			} else {
				doc.Indicators += "\n" + b.text
			}
		}
	}
	return doc
}

// bodyStart 跳过封面、修改记录和目录，从正文一级标题开始。
func bodyStart(blocks []block) int {
	for i, b := range blocks {
		if !b.table && b.level == 0 && strings.Contains(b.text, "项目策划") {
			return i
		}
	}
	// 没有大纲级别时，按「项目概述 → 项目标识 → 项目名称」定位正文
	for i := 0; i+2 < len(blocks); i++ {
		if blocks[i].table || blocks[i+1].table || blocks[i+2].table {
			continue
		}
		if canonical(blocks[i].text) == "项目概述" && canonical(blocks[i+1].text) == "项目标识" &&
			strings.HasPrefix(canonical(blocks[i+2].text), "项目名称") {
			return i
		}
	}
	return 0
}

// readCover 从封面表里取标题、版本、编号与编制/审核/批准人。
func readCover(doc *Document, blocks []block) {
	for _, b := range blocks {
		if !b.table {
			continue
		}
		for _, row := range b.rows {
			if len(row) < 2 {
				continue
			}
			switch strings.ReplaceAll(row[0], " ", "") {
			case "标题":
				doc.Title = row[1]
			case "版本":
				doc.Version = row[1]
			case "编号":
				doc.DocNo = row[1]
			case "编制":
				doc.PreparedBy = row[1]
			case "审核":
				doc.ReviewedBy = row[1]
			case "批准":
				doc.ApprovedBy = row[1]
			}
		}
	}
}

// placeholder 判断模板占位值（如 ************系统）。
func placeholder(s string) bool {
	return strings.Contains(s, "***") || s == "XXX" || s == "xxx"
}

func afterColon(text, label string) (string, bool) {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, label) {
		return "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(t, label))
	rest = strings.TrimLeft(rest, "：:")
	return strings.TrimSpace(rest), true
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// tableBody 返回去掉表头与整行为空后的数据行。
func tableBody(rows [][]string) (header []string, body [][]string) {
	if len(rows) == 0 {
		return nil, nil
	}
	header = rows[0]
	for _, row := range rows[1:] {
		if allEmpty(row) {
			continue
		}
		body = append(body, row)
	}
	return header, body
}

func allEmpty(row []string) bool {
	for _, c := range row {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// col 按表头名找列下标；表头认不出时用 fallback。
func col(header []string, fallback int, names ...string) int {
	// 先精确匹配，避免「费用」误命中「费用项」
	for i, h := range header {
		h = canonical(strings.ReplaceAll(h, "（", "("))
		for _, name := range names {
			if h == canonical(strings.ReplaceAll(name, "（", "(")) {
				return i
			}
		}
	}
	// 再按前缀匹配（如「备注（配置）」）
	for i, h := range header {
		h = canonical(strings.ReplaceAll(h, "（", "("))
		for _, name := range names {
			n := canonical(strings.ReplaceAll(name, "（", "("))
			if n != "" && strings.HasPrefix(h, n) {
				return i
			}
		}
	}
	return fallback
}

func get(row []string, i int) string {
	if i < 0 || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i])
}

func envRows(rows [][]string) []EnvRow {
	header, body := tableBody(rows)
	name := col(header, 1, "名称")
	count := col(header, 2, "数量")
	config := col(header, 3, "配置")
	out := make([]EnvRow, 0, len(body))
	for _, row := range body {
		r := EnvRow{Name: get(row, name), Count: get(row, count), Config: get(row, config)}
		if r.Name == "" && r.Config == "" {
			continue
		}
		out = append(out, r)
	}
	return out
}

func staffRows(rows [][]string) []StaffRow {
	header, body := tableBody(rows)
	role := col(header, 1, "岗位")
	count := col(header, 2, "人数")
	days := col(header, 3, "投入天数")
	out := make([]StaffRow, 0, len(body))
	for _, row := range body {
		r := StaffRow{Role: get(row, role), Count: get(row, count), Days: get(row, days)}
		if r.Role == "" {
			continue
		}
		out = append(out, r)
	}
	return out
}

func scheduleRows(rows [][]string) []ScheduleRow {
	header, body := tableBody(rows)
	stage := col(header, 1, "项目阶段", "阶段")
	start := col(header, 2, "开始时间", "开始")
	end := col(header, 3, "结束时间", "结束")
	out := make([]ScheduleRow, 0, len(body))
	for _, row := range body {
		r := ScheduleRow{Stage: get(row, stage), Start: get(row, start), End: get(row, end)}
		if r.Stage == "" {
			continue
		}
		out = append(out, r)
	}
	return out
}

func budgetRows(rows [][]string) []BudgetRow {
	header, body := tableBody(rows)
	item := col(header, 0, "费用项", "费用项目")
	amount := col(header, 1, "费用", "金额")
	note := col(header, 2, "备注")
	out := make([]BudgetRow, 0, len(body))
	for _, row := range body {
		r := BudgetRow{Item: get(row, item), Amount: get(row, amount), Note: get(row, note)}
		if r.Item == "" && r.Amount == "" {
			continue
		}
		out = append(out, r)
	}
	return out
}

func riskRows(rows [][]string) []RiskRow {
	header, body := tableBody(rows)
	riskType := col(header, 1, "风险类型")
	description := col(header, 2, "风险描述")
	solution := col(header, 3, "解决方案", "应对措施")
	note := col(header, 4, "备注")
	out := make([]RiskRow, 0, len(body))
	for _, row := range body {
		r := RiskRow{
			Type:        get(row, riskType),
			Description: get(row, description),
			Solution:    get(row, solution),
			Note:        get(row, note),
		}
		if strings.TrimSpace(r.Description) == "" {
			continue
		}
		out = append(out, r)
	}
	return out
}

func deliverableRows(rows [][]string) []DeliverableRow {
	header, body := tableBody(rows)
	name := col(header, 1, "名称")
	unit := col(header, 2, "单位")
	count := col(header, 3, "数量")
	note := col(header, 4, "备注")
	out := make([]DeliverableRow, 0, len(body))
	for _, row := range body {
		r := DeliverableRow{Name: get(row, name), Unit: get(row, unit), Count: get(row, count), Note: get(row, note)}
		if r.Name == "" {
			continue
		}
		out = append(out, r)
	}
	return out
}

// String 便于日志里快速看解析结果。
func (d *Document) String() string {
	if d == nil {
		return "<nil>"
	}
	return fmt.Sprintf("策划书 %s 阶段 %d 项 经费 %d 项", d.ProjectName, len(d.Schedule), len(d.Budget))
}
