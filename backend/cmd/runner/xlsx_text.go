package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
)

// xlsxMaxChars 复核文本上限，避免超长表格撑爆复核上下文。
const xlsxMaxChars = 20000

type xlsxTextRun struct {
	T string `xml:"t"`
}

type xlsxSharedString struct {
	T string        `xml:"t"`
	R []xlsxTextRun `xml:"r"`
}

type xlsxSharedStrings struct {
	SI []xlsxSharedString `xml:"si"`
}

type xlsxInline struct {
	T string        `xml:"t"`
	R []xlsxTextRun `xml:"r"`
}

type xlsxCell struct {
	R  string     `xml:"r,attr"` // 单元格引用，如 B3，用于列对齐
	T  string     `xml:"t,attr"` // s / inlineStr / str / b / n
	V  string     `xml:"v"`
	IS xlsxInline `xml:"is"`
}

type xlsxRow struct {
	Cells []xlsxCell `xml:"c"`
}

type xlsxSheet struct {
	SheetData struct {
		Rows []xlsxRow `xml:"row"`
	} `xml:"sheetData"`
}

// xlsxToText 把 xlsx 主交付物解析成给复核者阅读的纯文本。
//
// 只取第一个工作表的单元格文本（sharedStrings / inlineStr / 数值原样），
// 忽略样式、公式、合并单元格与日期序列号换算——复核只需要能读懂表格内容。
// 解析失败返回 error，由调用方按「无法解析」返工，绝不把二进制乱码交给复核者。
func xlsxToText(payload []byte) (string, error) {
	reader, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return "", fmt.Errorf("不是有效的 xlsx 文件: %w", err)
	}

	shared, err := readSharedStrings(reader)
	if err != nil {
		return "", err
	}
	sheetName, err := firstWorksheet(reader)
	if err != nil {
		return "", err
	}
	sheetFile, err := reader.Open(sheetName)
	if err != nil {
		return "", fmt.Errorf("打开工作表失败: %w", err)
	}
	defer sheetFile.Close()

	var sheet xlsxSheet
	if err := xml.NewDecoder(sheetFile).Decode(&sheet); err != nil {
		return "", fmt.Errorf("解析工作表失败: %w", err)
	}

	var b strings.Builder
	for _, row := range sheet.SheetData.Rows {
		values := map[int]string{}
		maxCol := -1
		for _, cell := range row.Cells {
			col := columnIndexOf(cell.R)
			if col < 0 {
				col = maxCol + 1 // 缺 r 属性时按出现顺序
			}
			text := cellText(cell, shared)
			if text == "" {
				continue
			}
			values[col] = text
			if col > maxCol {
				maxCol = col
			}
		}
		if maxCol < 0 {
			continue // 空行
		}
		cols := make([]string, 0, maxCol+1)
		for i := 0; i <= maxCol; i++ {
			cols = append(cols, values[i])
		}
		line := strings.TrimRight(strings.Join(cols, " | "), " |")
		if strings.TrimSpace(line) == "" {
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
		if b.Len() >= xlsxMaxChars*2 {
			break // 先粗截，避免超大表格把内存也撑爆
		}
	}
	if b.Len() == 0 {
		return "", fmt.Errorf("工作表没有可读内容")
	}
	// 按字符（rune）收口，避免切在多字节字符中间产生乱码
	if runes := []rune(b.String()); len(runes) > xlsxMaxChars {
		return string(runes[:xlsxMaxChars]) + "\n……（表格过长，已截断）\n", nil
	}
	return b.String(), nil
}

// readSharedStrings 读共享字符串表；文件不存在时返回空表（允许全 inlineStr 的写法）。
func readSharedStrings(reader *zip.Reader) ([]string, error) {
	f, err := reader.Open("xl/sharedStrings.xml")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("打开共享字符串表失败: %w", err)
	}
	defer f.Close()

	var table xlsxSharedStrings
	if err := xml.NewDecoder(f).Decode(&table); err != nil {
		return nil, fmt.Errorf("解析共享字符串表失败: %w", err)
	}
	out := make([]string, 0, len(table.SI))
	for _, si := range table.SI {
		if si.T != "" {
			out = append(out, si.T)
			continue
		}
		parts := make([]string, 0, len(si.R))
		for _, r := range si.R {
			parts = append(parts, r.T)
		}
		out = append(out, strings.Join(parts, ""))
	}
	return out, nil
}

// firstWorksheet 取排序后的第一个工作表（sheet1.xml），复核只需读主表。
func firstWorksheet(reader *zip.Reader) (string, error) {
	var sheets []string
	for _, f := range reader.File {
		name := f.Name
		if !strings.HasPrefix(name, "xl/worksheets/") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		if strings.Contains(name, "_rels/") {
			continue
		}
		sheets = append(sheets, name)
	}
	if len(sheets) == 0 {
		return "", fmt.Errorf("xlsx 里没有工作表")
	}
	sort.Strings(sheets)
	return sheets[0], nil
}

// columnIndexOf 把单元格引用（B3 / aa7）转成 0 起的列号；没有字母时返回 -1。
func columnIndexOf(ref string) int {
	col := 0
	seen := false
	for _, r := range ref {
		switch {
		case r >= 'A' && r <= 'Z':
			col = col*26 + int(r-'A'+1)
			seen = true
		case r >= 'a' && r <= 'z':
			col = col*26 + int(r-'a'+1)
			seen = true
		default:
			if seen {
				return col - 1
			}
			return -1
		}
	}
	if !seen {
		return -1
	}
	return col - 1
}

// cellText 按单元格类型取文本：共享字符串、内联字符串、其余（数值/公式结果/布尔）原样。
func cellText(cell xlsxCell, shared []string) string {
	switch cell.T {
	case "s":
		idx, err := strconv.Atoi(strings.TrimSpace(cell.V))
		if err != nil || idx < 0 || idx >= len(shared) {
			return ""
		}
		return shared[idx]
	case "inlineStr":
		if cell.IS.T != "" {
			return cell.IS.T
		}
		parts := make([]string, 0, len(cell.IS.R))
		for _, r := range cell.IS.R {
			parts = append(parts, r.T)
		}
		return strings.Join(parts, "")
	default:
		return strings.TrimSpace(cell.V)
	}
}
