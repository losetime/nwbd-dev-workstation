#!/usr/bin/env python3
"""验收意见归零 · 第 3/6 步：生成《验收意见归零报告》。

两版共用同一套结构：
  --stage pending  待确认版：关闭状态全部「未关闭」，结论「未归零：待确认/待实施」
  --stage final    终版：按台账实际结果填写

用法：
    python build_report.py ledger.json "output/报告.docx" --stage pending \
        [--company "某某公司"] [--date 2026-12-13]

台账结构见 references/ledger-schema.md。
"""

import argparse
import datetime
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from docx import Document
from docx.enum.section import WD_ORIENT, WD_SECTION
from docx.enum.table import WD_ALIGN_VERTICAL, WD_TABLE_ALIGNMENT
from docx.enum.text import WD_ALIGN_PARAGRAPH
from docx.oxml import OxmlElement
from docx.oxml.ns import qn
from docx.shared import Cm, Pt

from zeroing_common import ensure_utf8

HEAD_FONT = "黑体"
BODY_FONT = "宋体"
LATIN_FONT = "Times New Roman"
HEADER_FILL = "D9E2F3"


# ------------------------------------------------------------------ 排版工具

def set_run_font(run, name=BODY_FONT, size=10.5, bold=False):
    run.font.name = LATIN_FONT
    run.font.size = Pt(size)
    run.font.bold = bold
    run._element.get_or_add_rPr()
    run._element.rPr.rFonts.set(qn("w:eastAsia"), name)


def add_para(container, text="", size=10.5, bold=False, align=None,
             font=BODY_FONT, space_before=0, space_after=4, line=1.4):
    par = container.add_paragraph()
    if align is not None:
        par.alignment = align
    fmt = par.paragraph_format
    fmt.space_before = Pt(space_before)
    fmt.space_after = Pt(space_after)
    fmt.line_spacing = line
    if text:
        set_run_font(par.add_run(str(text)), font, size, bold)
    return par


def shade(cell, fill):
    tc_pr = cell._tc.get_or_add_tcPr()
    element = OxmlElement("w:shd")
    element.set(qn("w:val"), "clear")
    element.set(qn("w:color"), "auto")
    element.set(qn("w:fill"), fill)
    tc_pr.append(element)


def set_cell(cell, text, size=9, bold=False, align=WD_ALIGN_PARAGRAPH.LEFT, fill=None):
    cell.text = ""
    cell.vertical_alignment = WD_ALIGN_VERTICAL.CENTER
    par = cell.paragraphs[0]
    par.alignment = align
    par.paragraph_format.space_before = Pt(1)
    par.paragraph_format.space_after = Pt(1)
    par.paragraph_format.line_spacing = 1.15
    set_run_font(par.add_run("" if text is None else str(text)), BODY_FONT, size, bold)
    if fill:
        shade(cell, fill)


def add_table(doc, rows, cols, widths=None, size=9):
    table = doc.add_table(rows=rows, cols=cols)
    table.style = "Table Grid"
    table.alignment = WD_TABLE_ALIGNMENT.CENTER
    table.autofit = False
    if widths:
        tbl_pr = table._tbl.tblPr
        layout = OxmlElement("w:tblLayout")
        layout.set(qn("w:type"), "fixed")
        tbl_pr.append(layout)
        for idx, width in enumerate(widths):
            if idx < len(table.columns):
                table.columns[idx].width = Cm(width)
        for row in table.rows:
            for idx, width in enumerate(widths):
                if idx < len(row.cells):
                    row.cells[idx].width = Cm(width)
    return table


def add_heading(doc, text, level=1):
    par = doc.add_paragraph()
    fmt = par.paragraph_format
    fmt.space_before = Pt(10 if level == 1 else 6)
    fmt.space_after = Pt(4)
    set_run_font(par.add_run(text), HEAD_FONT, 15 if level == 1 else 12, True)


def add_page_number(section):
    par = section.footer.paragraphs[0]
    par.alignment = WD_ALIGN_PARAGRAPH.CENTER
    run = par.add_run()
    set_run_font(run, BODY_FONT, 9)
    begin = OxmlElement("w:fldChar")
    begin.set(qn("w:fldCharType"), "begin")
    instr = OxmlElement("w:instrText")
    instr.set(qn("xml:space"), "preserve")
    instr.text = "PAGE"
    end = OxmlElement("w:fldChar")
    end.set(qn("w:fldCharType"), "end")
    run._r.append(begin)
    run._r.append(instr)
    run._r.append(end)


def style_doc(doc):
    normal = doc.styles["Normal"]
    normal.font.name = LATIN_FONT
    normal.font.size = Pt(10.5)
    normal._element.get_or_add_rPr()
    normal._element.rPr.rFonts.set(qn("w:eastAsia"), BODY_FONT)


# ------------------------------------------------------------------ 各章节

def cover(doc, data, stage):
    title = "验收意见归零报告"
    version = report_version(data, stage)
    for _ in range(4):
        add_para(doc, "", size=12, space_after=0)
    add_para(doc, title, size=26, bold=True, align=WD_ALIGN_PARAGRAPH.CENTER,
             font=HEAD_FONT, space_after=14)
    add_para(doc, data["review"].get("name", ""), size=16, bold=True,
             align=WD_ALIGN_PARAGRAPH.CENTER, font=HEAD_FONT, space_after=10)
    add_para(doc, data["review"].get("project", ""), size=18, bold=True,
             align=WD_ALIGN_PARAGRAPH.CENTER, font=HEAD_FONT, space_after=30)
    if stage == "pending":
        add_para(doc, "（待确认版）", size=14, bold=True,
                 align=WD_ALIGN_PARAGRAPH.CENTER, space_after=6)
    add_para(doc, "报告版本：%s" % version, size=12, align=WD_ALIGN_PARAGRAPH.CENTER)
    add_para(doc, "编制日期：%s" % data["report"].get("date", ""), size=12,
             align=WD_ALIGN_PARAGRAPH.CENTER)
    for _ in range(5):
        add_para(doc, "", size=12, space_after=0)
    add_para(doc, data["review"].get("company", ""), size=14, bold=True,
             align=WD_ALIGN_PARAGRAPH.CENTER, font=HEAD_FONT)
    doc.add_page_break()


def report_version(data, stage):
    if stage == "pending":
        return data["report"].get("pending_version", "V0.1")
    return data["report"].get("final_version", "V1.0")


def revision(doc, data, stage):
    add_heading(doc, "修订记录")
    table = add_table(doc, 2, 4, widths=[2.2, 3.0, 5.6, 3.4])
    for idx, head in enumerate(["版本", "日期", "修订说明", "编制人"]):
        set_cell(table.rows[0].cells[idx], head, bold=True,
                 align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
    note = "首次编制（待确认版）" if stage == "pending" else "按确认结果回填实际修改"
    values = [report_version(data, stage), data["report"].get("date", ""), note, ""]
    for idx, value in enumerate(values):
        set_cell(table.rows[1].cells[idx], value, align=WD_ALIGN_PARAGRAPH.CENTER)
    confirm = data.get("confirmation") or {}
    if confirm.get("confirmed") and confirm.get("date"):
        row = table.add_row()
        for idx, value in enumerate(["—", confirm["date"],
                                     "整改方案经确认", confirm.get("name", "")]):
            set_cell(row.cells[idx], value, align=WD_ALIGN_PARAGRAPH.CENTER)
    add_para(doc, "", size=6)


def overview(doc, data):
    add_heading(doc, "一、验收概况")
    review = data["review"]
    rows = [
        ("验收时间", review.get("time", ""), "验收地点", review.get("place", "")),
        ("主持人", review.get("host", ""), "验收类型", review.get("type", "")),
        ("验收对象", review.get("object", ""), "验收轮次", review.get("round", "")),
        ("参会人员", review.get("attendees", ""), "验收结论", review.get("conclusion", "")),
        ("文档基线", review.get("baseline", ""), "项目名称", review.get("project", "")),
    ]
    table = add_table(doc, len(rows), 4, widths=[2.2, 5.5, 2.2, 5.5])
    for r_idx, row in enumerate(rows):
        for c_idx, value in enumerate(row):
            is_head = c_idx % 2 == 0
            set_cell(table.rows[r_idx].cells[c_idx], value or "待确认",
                     bold=is_head, fill=HEADER_FILL if is_head else None,
                     align=WD_ALIGN_PARAGRAPH.CENTER if is_head else WD_ALIGN_PARAGRAPH.LEFT)


def stats_of(data, stage):
    items = data.get("items") or []
    adopt = [i for i in items if i.get("disposition") == "采纳"]
    reject = [i for i in items if i.get("disposition") == "不采纳"]
    if stage == "pending":
        closed = 0
    else:
        closed = sum(1 for i in items if i.get("status") == "已关闭")
    return {
        "total": len(items),
        "adopt": len(adopt),
        "reject": len(reject),
        "closed": closed,
        "open": len(items) - closed,
        "adopt_closed": sum(1 for i in adopt if i.get("status") == "已关闭") if stage == "final" else 0,
        "reject_closed": sum(1 for i in reject if i.get("status") == "已关闭") if stage == "final" else 0,
    }


def summary(doc, data, stage):
    add_heading(doc, "二、意见汇总")
    stats = stats_of(data, stage)
    add_para(doc, "本次验收共形成意见 %d 条，其中采纳 %d 条、不采纳 %d 条。"
                  % (stats["total"], stats["adopt"], stats["reject"]), size=10.5)
    if stage == "pending":
        add_para(doc, "本版为待确认版，整改方案尚未实施，全部意见暂列「未关闭」。",
                 size=10.5)
    else:
        add_para(doc, "截至本报告编制，已关闭 %d 条、未关闭 %d 条；"
                      "采纳项已归零 %d 条，不采纳项已获确认 %d 条。"
                 % (stats["closed"], stats["open"], stats["adopt_closed"],
                    stats["reject_closed"]), size=10.5)

    categories = {}
    for item in data.get("items") or []:
        key = item.get("category") or "未分类"
        categories[key] = categories.get(key, 0) + 1
    if categories:
        add_para(doc, "按意见类别统计：", size=10.5, bold=True, space_before=4)
        table = add_table(doc, len(categories) + 1, 2, widths=[9.0, 4.0])
        set_cell(table.rows[0].cells[0], "意见类别", bold=True,
                 align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
        set_cell(table.rows[0].cells[1], "数量", bold=True,
                 align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
        for idx, (name, count) in enumerate(sorted(categories.items(),
                                                   key=lambda x: -x[1]), 1):
            set_cell(table.rows[idx].cells[0], name)
            set_cell(table.rows[idx].cells[1], count, align=WD_ALIGN_PARAGRAPH.CENTER)

    impacts = {}
    for item in data.get("items") or []:
        for impact in item.get("impacts") or []:
            key = impact.get("change_type") or "未分类"
            impacts[key] = impacts.get(key, 0) + 1
    if impacts and stage == "final":
        add_para(doc, "按整改类型统计：", size=10.5, bold=True, space_before=6)
        table = add_table(doc, len(impacts) + 1, 2, widths=[9.0, 4.0])
        set_cell(table.rows[0].cells[0], "整改类型", bold=True,
                 align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
        set_cell(table.rows[0].cells[1], "数量", bold=True,
                 align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
        for idx, (name, count) in enumerate(sorted(impacts.items(),
                                                   key=lambda x: -x[1]), 1):
            set_cell(table.rows[idx].cells[0], name)
            set_cell(table.rows[idx].cells[1], count, align=WD_ALIGN_PARAGRAPH.CENTER)


def brief_result(item, stage):
    """归零表「处理结果」列。"""
    if item.get("disposition") == "不采纳":
        reason = item.get("not_adopt_reason") or "未填写"
        basis = item.get("basis") or "未填写"
        return "不采纳：%s；依据：%s" % (reason, basis)
    impacts = item.get("impacts") or []
    if not impacts:
        return "待定位"
    parts = []
    for impact in impacts:
        section = impact.get("new_section") or impact.get("orig_section") or "待定位"
        parts.append("%s（%s）" % (section, impact.get("change_type") or "整改"))
    return "；".join(parts)


def landscape_section(doc):
    section = doc.add_section(WD_SECTION.NEW_PAGE)
    section.orientation = WD_ORIENT.LANDSCAPE
    section.page_width, section.page_height = section.page_height, section.page_width
    section.different_first_page_header_footer = False
    for attr in ("top_margin", "bottom_margin"):
        setattr(section, attr, Cm(1.8))
    for attr in ("left_margin", "right_margin"):
        setattr(section, attr, Cm(1.6))
    return section


def zeroing_table(doc, data, stage):
    add_heading(doc, "三、意见归零表")
    items = data.get("items") or []
    heads = ["序号", "意见编号", "提出人", "类别", "意见内容",
             "处理方式", "处理结果", "验证结论", "责任人", "关闭状态"]
    widths = [1.0, 1.7, 1.8, 1.7, 6.0, 1.8, 6.0, 3.0, 1.4, 1.8]
    table = add_table(doc, len(items) + 1, len(heads), widths=widths)
    for idx, head in enumerate(heads):
        set_cell(table.rows[0].cells[idx], head, size=8.5, bold=True,
                 align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
    for idx, item in enumerate(items, 1):
        status = "未关闭" if stage == "pending" else (item.get("status") or "未关闭")
        values = [
            idx,
            item.get("no", ""),
            item.get("proposer") or "未注明",
            item.get("category") or "未分类",
            item.get("content", ""),
            item.get("disposition") or "待判定",
            brief_result(item, stage),
            item.get("verification") or "待验证",
            item.get("owner") or "待确认",
            status,
        ]
        for c_idx, value in enumerate(values):
            align = (WD_ALIGN_PARAGRAPH.CENTER
                     if c_idx in (0, 1, 5, 8, 9) else WD_ALIGN_PARAGRAPH.LEFT)
            set_cell(table.rows[idx].cells[c_idx], value, size=8.5, align=align)
    add_para(doc, "注：采纳项须影响分析明确、修改完成、越界校验通过、修订记录已补并经确认方可关闭；"
                  "不采纳项须理由具体、依据可核对并经确认方认可方可关闭。",
             size=8.5, space_before=4)


def impact_table(doc, data):
    add_heading(doc, "四、整改影响分析表")
    rows = []
    for item in data.get("items") or []:
        if item.get("disposition") != "采纳":
            continue
        impacts = item.get("impacts") or []
        if not impacts:
            rows.append([item.get("no", ""), "待定位", "—", "—", "待定位", "", ""])
            continue
        for impact in impacts:
            doc_name = doc_name_of(data, impact.get("doc_id"))
            rows.append([
                item.get("no", ""),
                doc_name,
                impact.get("orig_section") or "待定位",
                impact.get("new_section") or impact.get("orig_section") or "待定位",
                impact.get("change_type") or "整改",
                impact.get("issue") or "",
                impact.get("action") or "",
            ])
    if not rows:
        add_para(doc, "本次验收无采纳项，无需整改影响分析。", size=10.5)
        return
    heads = ["意见编号", "受影响文档", "原章节", "修改后章节", "整改类型",
             "现状问题", "整改内容"]
    widths = [1.5, 4.0, 4.2, 4.2, 2.1, 5.3, 5.2]
    table = add_table(doc, len(rows) + 1, len(heads), widths=widths)
    for idx, head in enumerate(heads):
        set_cell(table.rows[0].cells[idx], head, size=8.5, bold=True,
                 align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
    for r_idx, row in enumerate(rows, 1):
        for c_idx, value in enumerate(row):
            align = (WD_ALIGN_PARAGRAPH.CENTER
                     if c_idx in (0, 4) else WD_ALIGN_PARAGRAPH.LEFT)
            set_cell(table.rows[r_idx].cells[c_idx], value, size=8.5, align=align)
    add_para(doc, "注：影响分析仅覆盖已上传文档；超出范围的潜在影响已在「整改内容」中注明，未作推定。",
             size=8.5, space_before=4)


def doc_name_of(data, doc_id):
    for doc in data.get("target_docs") or []:
        if doc.get("id") == doc_id:
            return doc.get("name", "")
    return doc_id or "待定位"


def version_table(doc, data, stage):
    add_heading(doc, "五、文档版本对照表")
    docs = data.get("target_docs") or []
    if not docs:
        add_para(doc, "无被验收文档。", size=10.5)
        return
    planned = set()
    for item in data.get("items") or []:
        if item.get("disposition") != "采纳":
            continue
        for impact in item.get("impacts") or []:
            planned.add(impact.get("doc_id"))
    heads = ["序号", "文档名称", "原版本", "新版本", "是否修改", "处理结果"]
    widths = [1.2, 4.8, 2.0, 2.0, 1.8, 3.6]
    table = add_table(doc, len(docs) + 1, len(heads), widths=widths)
    for idx, head in enumerate(heads):
        set_cell(table.rows[0].cells[idx], head, bold=True,
                 align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
    for r_idx, doc_info in enumerate(docs, 1):
        changed = bool(doc_info.get("changed"))
        in_plan = doc_info.get("id") in planned
        if stage == "pending":
            flag = "计划" if in_plan else "否"
            result = "整改方案确认后升版" if in_plan else "本次不涉及修改"
            new_version = "待定" if in_plan else "—"
        else:
            flag = "是" if changed else "否"
            new_version = doc_info.get("new_version") or ("—" if not changed else "待定")
            result = doc_info.get("result") or ("已升版并回填修订记录" if changed
                                                else "未发生实际修改，未升版")
        values = [r_idx, doc_info.get("name", ""), doc_info.get("version") or "未识别",
                  new_version, flag, result]
        for c_idx, value in enumerate(values):
            align = (WD_ALIGN_PARAGRAPH.CENTER
                     if c_idx in (0, 2, 3, 4) else WD_ALIGN_PARAGRAPH.LEFT)
            set_cell(table.rows[r_idx].cells[c_idx], value, align=align)


def open_items(doc, data, stage):
    add_heading(doc, "六、未关闭项及后续安排")
    items = data.get("items") or []
    rows = []
    for item in items:
        if stage == "pending":
            rows.append({
                "no": item.get("no", ""),
                "reason": "待确认版：整改方案未确认、未实施",
                "owner": item.get("owner") or "待确认",
                "next": "确认整改方案后实施" if item.get("disposition") == "采纳"
                        else "确认不采纳理由",
            })
        elif (item.get("status") or "未关闭") != "已关闭":
            rows.append({
                "no": item.get("no", ""),
                "reason": item.get("open_reason") or "未填写未关闭原因",
                "owner": item.get("owner") or "待确认",
                "next": item.get("next") or "补充依据或实施整改",
            })
    if not rows:
        add_para(doc, "无未关闭项。", size=10.5)
        return
    table = add_table(doc, len(rows) + 1, 4, widths=[2.2, 6.2, 2.2, 4.8])
    for idx, head in enumerate(["意见编号", "未关闭原因", "责任人", "下一步安排"]):
        set_cell(table.rows[0].cells[idx], head, bold=True,
                 align=WD_ALIGN_PARAGRAPH.CENTER, fill=HEADER_FILL)
    for r_idx, row in enumerate(rows, 1):
        set_cell(table.rows[r_idx].cells[0], row["no"], align=WD_ALIGN_PARAGRAPH.CENTER)
        set_cell(table.rows[r_idx].cells[1], row["reason"])
        set_cell(table.rows[r_idx].cells[2], row["owner"], align=WD_ALIGN_PARAGRAPH.CENTER)
        set_cell(table.rows[r_idx].cells[3], row["next"])


def conclusion(doc, data, stage):
    add_heading(doc, "七、归零结论")
    stats = stats_of(data, stage)
    if stage == "pending":
        text = ("未归零：共 %d 条意见，整改方案待确认、待实施；"
                "本版报告仅作为整改依据，不构成归零结论。" % stats["total"])
    else:
        text = data.get("conclusion") or ""
        if not text:
            if stats["open"] == 0:
                text = "已归零：全部 %d 条意见均已关闭。" % stats["total"]
            else:
                text = ("未归零：共 %d 条意见，已关闭 %d 条、未关闭 %d 条，"
                        "剩余项见第六章。" % (stats["total"], stats["closed"],
                                              stats["open"]))
    add_para(doc, text, size=10.5, line=1.5)
    add_para(doc, "", size=8)
    for role in ("编制人", "审核人", "确认人"):
        add_para(doc, "%s：＿＿＿＿＿＿　　日期：＿＿＿＿年＿＿月＿＿日" % role,
                 size=10.5, space_before=10)


def attachments(doc, data):
    add_heading(doc, "八、附件清单")
    rows = data.get("attachments") or []
    if not rows:
        add_para(doc, "无。", size=10.5)
        return
    for idx, name in enumerate(rows, 1):
        add_para(doc, "%d. %s" % (idx, name), size=10.5)


# ------------------------------------------------------------------ 主流程

def build(data, out, stage):
    doc = Document()
    style_doc(doc)
    first = doc.sections[0]
    first.page_width = Cm(21.0)
    first.page_height = Cm(29.7)
    first.top_margin = Cm(2.54)
    first.bottom_margin = Cm(2.54)
    first.left_margin = Cm(3.0)
    first.right_margin = Cm(2.6)
    add_page_number(first)
    first.different_first_page_header_footer = True

    cover(doc, data, stage)
    revision(doc, data, stage)
    overview(doc, data)
    summary(doc, data, stage)

    landscape_section(doc)
    zeroing_table(doc, data, stage)
    doc.add_page_break()
    impact_table(doc, data)

    end = doc.add_section(WD_SECTION.NEW_PAGE)
    end.orientation = WD_ORIENT.PORTRAIT
    end.page_width, end.page_height = Cm(21.0), Cm(29.7)
    end.different_first_page_header_footer = False
    end.top_margin = Cm(2.54)
    end.bottom_margin = Cm(2.54)
    end.left_margin = Cm(3.0)
    end.right_margin = Cm(2.6)

    version_table(doc, data, stage)
    open_items(doc, data, stage)
    conclusion(doc, data, stage)
    attachments(doc, data)

    parent = os.path.dirname(os.path.abspath(out))
    if parent:
        os.makedirs(parent, exist_ok=True)
    doc.save(out)


def main():
    ensure_utf8()
    parser = argparse.ArgumentParser()
    parser.add_argument("ledger")
    parser.add_argument("output")
    parser.add_argument("--stage", choices=["pending", "final"], default="pending")
    parser.add_argument("--company", default="")
    parser.add_argument("--date", default="")
    args = parser.parse_args()

    with open(args.ledger, encoding="utf-8") as fh:
        data = json.load(fh)
    data.setdefault("review", {})
    data.setdefault("report", {})
    data.setdefault("items", [])
    data.setdefault("target_docs", [])
    if args.company:
        data["review"]["company"] = args.company
    if args.date:
        data["report"]["date"] = args.date
    data["report"].setdefault("date", datetime.date.today().isoformat())

    build(data, args.output, args.stage)
    print("saved %s" % args.output)


if __name__ == "__main__":
    main()
