#!/usr/bin/env python3
"""生成《需求评审意见归零报告》docx。

用法：
    python3 build_report.py /tmp/review_zeroing.json "output/xxx-需求评审意见归零报告.docx"

输入 JSON 结构（字段缺省时按空值处理）：
{
  "project_name": "课程考核管理系统",
  "report_version": "V1.0",
  "date": "2026-12-12",
  "company": "陕西诺维北斗信息科技股份有限公司",
  "review": {
    "time": "", "place": "", "host": "", "attendees": "",
    "object": "", "conclusion": ""
  },
  "summary": {
    "total": 0, "closed": 0, "open": 0,
    "categories": [{"name": "必须修改", "count": 0}],
    "dispositions": [{"name": "采纳修改", "count": 0}]
  },
  "items": [{
    "no": "R-01", "proposer": "", "category": "", "content": "",
    "disposition": "", "location": "", "change": "",
    "verification": "", "owner": "", "status": "未关闭", "open_reason": ""
  }],
  "open_items": [{"no": "R-01", "reason": "", "owner": "", "next": ""}],
  "conclusion": "",
  "attachments": ["评审意见清单.docx"]
}
"""

import json
import os
import sys

from docx import Document
from docx.enum.section import WD_ORIENT, WD_SECTION
from docx.enum.table import WD_TABLE_ALIGNMENT, WD_ALIGN_VERTICAL
from docx.enum.text import WD_ALIGN_PARAGRAPH
from docx.oxml import OxmlElement
from docx.oxml.ns import qn
from docx.shared import Cm, Pt

HEAD_FONT = "黑体"
BODY_FONT = "宋体"
LATIN_FONT = "Times New Roman"
HEADER_FILL = "D9E2F3"


def set_run_font(run, name=BODY_FONT, size=10.5, bold=False):
    run.font.name = LATIN_FONT
    run.font.size = Pt(size)
    run.font.bold = bold
    run._element.rPr.rFonts.set(qn("w:eastAsia"), name)


def add_para(doc_or_cell, text="", size=10.5, bold=False, align=None, font=BODY_FONT,
             space_before=0, space_after=4, line=1.4):
    p = doc_or_cell.add_paragraph()
    if align is not None:
        p.alignment = align
    pf = p.paragraph_format
    pf.space_before = Pt(space_before)
    pf.space_after = Pt(space_after)
    pf.line_spacing = line
    if text:
        r = p.add_run(str(text))
        set_run_font(r, font, size, bold)
    return p


def shade(cell, fill):
    tc_pr = cell._tc.get_or_add_tcPr()
    shd = OxmlElement("w:shd")
    shd.set(qn("w:val"), "clear")
    shd.set(qn("w:color"), "auto")
    shd.set(qn("w:fill"), fill)
    tc_pr.append(shd)


def set_cell(cell, text, size=9, bold=False, align=WD_ALIGN_PARAGRAPH.LEFT, fill=None):
    cell.text = ""
    cell.vertical_alignment = WD_ALIGN_VERTICAL.CENTER
    p = cell.paragraphs[0]
    p.alignment = align
    p.paragraph_format.space_before = Pt(1)
    p.paragraph_format.space_after = Pt(1)
    p.paragraph_format.line_spacing = 1.15
    r = p.add_run("" if text is None else str(text))
    set_run_font(r, BODY_FONT, size, bold)
    if fill:
        shade(cell, fill)


def add_table(doc, rows, cols, widths=None, style="Table Grid"):
    table = doc.add_table(rows=rows, cols=cols)
    table.style = style
    table.alignment = WD_TABLE_ALIGNMENT.CENTER
    table.autofit = False
    if widths:
        for row in table.rows:
            for idx, width in enumerate(widths):
                row.cells[idx].width = Cm(width)
    return table


def add_heading(doc, text, level=1):
    p = doc.add_paragraph()
    pf = p.paragraph_format
    pf.space_before = Pt(10 if level == 1 else 6)
    pf.space_after = Pt(4)
    r = p.add_run(text)
    set_run_font(r, HEAD_FONT, 15 if level == 1 else 12, True)
    return p


def add_page_number(section):
    footer = section.footer
    p = footer.paragraphs[0]
    p.alignment = WD_ALIGN_PARAGRAPH.CENTER
    run = p.add_run()
    set_run_font(run, BODY_FONT, 9)
    for instr in ("PAGE",):
        fld_begin = OxmlElement("w:fldChar")
        fld_begin.set(qn("w:fldCharType"), "begin")
        instr_text = OxmlElement("w:instrText")
        instr_text.set(qn("xml:space"), "preserve")
        instr_text.text = instr
        fld_end = OxmlElement("w:fldChar")
        fld_end.set(qn("w:fldCharType"), "end")
        run._r.append(fld_begin)
        run._r.append(instr_text)
        run._r.append(fld_end)


def style_doc(doc):
    normal = doc.styles["Normal"]
    normal.font.name = LATIN_FONT
    normal.font.size = Pt(10.5)
    normal._element.rPr.rFonts.set(qn("w:eastAsia"), BODY_FONT)


def cover(doc, data):
    for _ in range(4):
        add_para(doc, "", size=12, space_after=0)
    add_para(doc, data.get("report_title", "需求评审意见归零报告"), size=26, bold=True, align=WD_ALIGN_PARAGRAPH.CENTER, font=HEAD_FONT, space_after=18)
    add_para(doc, data.get("project_name", ""), size=18, bold=True, align=WD_ALIGN_PARAGRAPH.CENTER, font=HEAD_FONT, space_after=40)
    add_para(doc, f"报告版本：{data.get('report_version', 'V1.0')}", size=12, align=WD_ALIGN_PARAGRAPH.CENTER)
    add_para(doc, f"编制日期：{data.get('date', '')}", size=12, align=WD_ALIGN_PARAGRAPH.CENTER)
    for _ in range(6):
        add_para(doc, "", size=12, space_after=0)
    add_para(doc, data.get("company", ""), size=14, bold=True, align=WD_ALIGN_PARAGRAPH.CENTER, font=HEAD_FONT)
    doc.add_page_break()


def revision(doc, data):
    add_heading(doc, "修订记录")
    table = add_table(doc, 2, 4, widths=[2.2, 3.0, 4.0, 5.0])
    heads = ["版本", "日期", "修订说明", "编制人"]
    for i, h in enumerate(heads):
        set_cell(table.rows[0].cells[i], h, bold=True, align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
    values = [data.get("report_version", "V1.0"), data.get("date", ""), "首次编制", ""]
    for i, v in enumerate(values):
        set_cell(table.rows[1].cells[i], v, align=WD_ALIGN_PARAGRAPH.CENTER)
    add_para(doc, "", size=6)


def overview(doc, data):
    add_heading(doc, "一、评审概况")
    review = data.get("review") or {}
    rows = [
        ("评审时间", review.get("time", ""), "评审地点", review.get("place", "")),
        ("主持人", review.get("host", ""), "评审对象", review.get("object", "")),
        ("参会人员", review.get("attendees", ""), "评审结论", review.get("conclusion", "")),
    ]
    table = add_table(doc, len(rows), 4, widths=[2.6, 5.4, 2.6, 5.4])
    for r_idx, row in enumerate(rows):
        for c_idx, value in enumerate(row):
            is_head = c_idx % 2 == 0
            set_cell(table.rows[r_idx].cells[c_idx], value, bold=is_head,
                     fill=HEADER_FILL if is_head else None,
                     align=WD_ALIGN_PARAGRAPH.CENTER if is_head else WD_ALIGN_PARAGRAPH.LEFT)


def summary(doc, data):
    add_heading(doc, "二、意见汇总")
    s = data.get("summary") or {}
    total = s.get("total", len(data.get("items") or []))
    closed = s.get("closed", 0)
    open_count = s.get("open", max(0, total - closed))
    add_para(doc, f"本次评审共形成意见 {total} 条，已关闭 {closed} 条，未关闭 {open_count} 条。", size=10.5)

    categories = s.get("categories") or []
    dispositions = s.get("dispositions") or []
    if categories:
        add_para(doc, "按意见类别统计：", size=10.5, bold=True, space_before=4)
        table = add_table(doc, len(categories) + 1, 2, widths=[8.0, 4.0])
        set_cell(table.rows[0].cells[0], "意见类别", bold=True, align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
        set_cell(table.rows[0].cells[1], "数量", bold=True, align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
        for i, item in enumerate(categories, 1):
            set_cell(table.rows[i].cells[0], item.get("name", ""))
            set_cell(table.rows[i].cells[1], item.get("count", 0), align=WD_ALIGN_PARAGRAPH.CENTER)
    if dispositions:
        add_para(doc, "按处理方式统计：", size=10.5, bold=True, space_before=6)
        table = add_table(doc, len(dispositions) + 1, 2, widths=[8.0, 4.0])
        set_cell(table.rows[0].cells[0], "处理方式", bold=True, align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
        set_cell(table.rows[0].cells[1], "数量", bold=True, align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
        for i, item in enumerate(dispositions, 1):
            set_cell(table.rows[i].cells[0], item.get("name", ""))
            set_cell(table.rows[i].cells[1], item.get("count", 0), align=WD_ALIGN_PARAGRAPH.CENTER)


def landscape_items(doc, data):
    section = doc.add_section(WD_SECTION.NEW_PAGE)
    section.orientation = WD_ORIENT.LANDSCAPE
    section.page_width, section.page_height = section.page_height, section.page_width
    section.different_first_page_header_footer = False
    for attr in ("top_margin", "bottom_margin"):
        setattr(section, attr, Cm(1.8))
    for attr in ("left_margin", "right_margin"):
        setattr(section, attr, Cm(1.8))

    add_heading(doc, "三、意见归零表")
    items = data.get("items") or []
    heads = ["序号", "意见编号", "提出人", "类别", "意见内容", "处理方式", "修改位置", "修改说明", "验证结论", "责任人", "关闭状态"]
    widths = [1.0, 1.6, 1.5, 1.5, 4.6, 1.8, 2.4, 3.4, 3.0, 1.5, 1.6]
    table = add_table(doc, len(items) + 1, len(heads), widths=widths)
    for i, h in enumerate(heads):
        set_cell(table.rows[0].cells[i], h, size=8.5, bold=True, align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
    for idx, item in enumerate(items, 1):
        values = [
            idx,
            item.get("no", ""),
            item.get("proposer", ""),
            item.get("category", ""),
            item.get("content", ""),
            item.get("disposition", ""),
            item.get("location", ""),
            item.get("change", ""),
            item.get("verification", ""),
            item.get("owner", ""),
            item.get("status", ""),
        ]
        for c_idx, value in enumerate(values):
            align = WD_ALIGN_PARAGRAPH.CENTER if c_idx in (0, 1, 3, 5, 9, 10) else WD_ALIGN_PARAGRAPH.LEFT
            set_cell(table.rows[idx].cells[c_idx], value, size=8.5, align=align)
    add_para(doc, "注：关闭状态只有在处理方式明确、修改位置或依据可核对、验证结论通过时才为「已关闭」；否则为「未关闭」。", size=8.5, space_before=4)


def open_items(doc, data):
    add_heading(doc, "四、未关闭项及后续安排")
    rows = data.get("open_items") or []
    if not rows:
        add_para(doc, "无未关闭项。", size=10.5)
        return
    table = add_table(doc, len(rows) + 1, 4, widths=[2.2, 4.0, 2.4, 5.0])
    for i, h in enumerate(["意见编号", "未关闭原因", "责任人", "下一步安排"]):
        set_cell(table.rows[0].cells[i], h, bold=True, align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
    for idx, item in enumerate(rows, 1):
        set_cell(table.rows[idx].cells[0], item.get("no", ""), align=WD_ALIGN_PARAGRAPH.CENTER)
        set_cell(table.rows[idx].cells[1], item.get("reason", ""))
        set_cell(table.rows[idx].cells[2], item.get("owner", ""), align=WD_ALIGN_PARAGRAPH.CENTER)
        set_cell(table.rows[idx].cells[3], item.get("next", ""))


def conclusion(doc, data):
    add_heading(doc, "五、归零结论")
    add_para(doc, data.get("conclusion", "未归零：评审意见尚未全部关闭。"), size=10.5, line=1.5)
    add_para(doc, "", size=8)
    add_para(doc, "编制人：＿＿＿＿＿＿　　日期：＿＿＿＿年＿＿月＿＿日", size=10.5, space_before=12)
    add_para(doc, "审核人：＿＿＿＿＿＿　　日期：＿＿＿＿年＿＿月＿＿日", size=10.5, space_before=6)
    add_para(doc, "确认人：＿＿＿＿＿＿　　日期：＿＿＿＿年＿＿月＿＿日", size=10.5, space_before=6)


def attachments(doc, data):
    add_heading(doc, "六、附件清单")
    rows = data.get("attachments") or []
    if not rows:
        add_para(doc, "无。", size=10.5)
        return
    for i, name in enumerate(rows, 1):
        add_para(doc, f"{i}. {name}", size=10.5)


def main():
    if len(sys.argv) < 3:
        print(__doc__)
        sys.exit(1)
    data = json.load(open(sys.argv[1], encoding="utf-8"))
    out = sys.argv[2]
    parent = os.path.dirname(out)
    if parent:
        os.makedirs(parent, exist_ok=True)

    doc = Document()
    style_doc(doc)
    section = doc.sections[0]
    section.page_width = Cm(21.0)
    section.page_height = Cm(29.7)
    section.top_margin = Cm(2.54)
    section.bottom_margin = Cm(2.54)
    section.left_margin = Cm(3.0)
    section.right_margin = Cm(2.6)
    add_page_number(section)
    section.different_first_page_header_footer = True

    cover(doc, data)
    revision(doc, data)
    overview(doc, data)
    summary(doc, data)
    landscape_items(doc, data)

    end = doc.add_section(WD_SECTION.NEW_PAGE)
    end.orientation = WD_ORIENT.PORTRAIT
    end.page_width, end.page_height = Cm(21.0), Cm(29.7)
    end.different_first_page_header_footer = False
    end.top_margin = Cm(2.54)
    end.bottom_margin = Cm(2.54)
    end.left_margin = Cm(3.0)
    end.right_margin = Cm(2.6)

    open_items(doc, data)
    conclusion(doc, data)
    attachments(doc, data)

    doc.save(out)
    print(f"saved {out}")


if __name__ == "__main__":
    main()
