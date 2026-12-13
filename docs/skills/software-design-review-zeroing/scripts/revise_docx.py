#!/usr/bin/env python3
"""按评审意见对软件设计说明做定点修改，保留原文档格式。

用法：
    python3 revise_docx.py --input design.docx --output revised.docx --edits edits.json

edits.json 是数组，支持以下操作（按顺序执行）：

1. 替换正文里的文字（只替换第一处；all=true 替换全部）：
   {"op": "replace_text", "find": "原文", "replace": "新文", "all": false}

2. 整段替换：找到包含 anchor 的段落，把整段文字换成 text：
   {"op": "replace_paragraph", "anchor": "3.2.5 在线考试", "text": "新的整段内容"}

3. 在包含 anchor 的段落后插入新段落（可多段，用 \\n 分隔）：
   {"op": "insert_after", "anchor": "3.2.5 在线考试", "text": "新增内容"}

4. 表格追加一行（table 为文档中表格序号，从 0 开始）：
   {"op": "append_table_row", "table": 12, "cells": ["A", "B", "C"]}

5. 修改表格单元格（table/row/col 从 0 开始）：
   {"op": "set_cell", "table": 12, "row": 3, "col": 2, "text": "新内容"}

输出：修订后的 docx；同时把执行结果写到 <output>.edits.json，包含 applied / skipped 明细。
"""

import argparse
import copy
import json
import os
import re
import sys

from docx import Document

MAX_REPORT = 200


def is_toc_paragraph(par):
    """目录条目：样式为 TOC*，或正文里带制表符且以页码结尾。"""
    style = (par.style.name or "").strip().lower()
    if style.startswith("toc"):
        return True
    text = par.text or ""
    return "\t" in text and re.search(r"\t\s*\d+\s*$", text) is not None


def set_paragraph_text(par, text):
    """保留第一个 run 的格式，替换整段文字。"""
    if par.runs:
        par.runs[0].text = text
        for run in par.runs[1:]:
            run.text = ""
    else:
        par.add_run(text)


def replace_text(par, find, replace, replace_all=False):
    text = par.text
    if find not in text:
        return 0
    count = text.count(find) if replace_all else 1
    new_text = text.replace(find, replace) if replace_all else text.replace(find, replace, 1)
    set_paragraph_text(par, new_text)
    return count


def find_paragraph(doc, anchor):
    for par in doc.paragraphs:
        if is_toc_paragraph(par):
            continue
        if anchor and anchor in par.text:
            return par
    return None


def insert_paragraph_after(par, text):
    """复制锚点段落格式，插入新段落。"""
    new_p = copy.deepcopy(par._p)
    par._p.addnext(new_p)
    from docx.text.paragraph import Paragraph

    inserted = Paragraph(new_p, par._parent)
    for run in list(inserted.runs):
        run.text = ""
    set_paragraph_text(inserted, text)
    return inserted


def iter_paragraphs(doc):
    for par in doc.paragraphs:
        if is_toc_paragraph(par):
            continue
        yield par
    for table in doc.tables:
        for row in table.rows:
            for cell in row.cells:
                for par in cell.paragraphs:
                    yield par


def apply_edit(doc, edit):
    op = edit.get("op", "")
    if op == "replace_text":
        find = edit.get("find", "")
        replace = edit.get("replace", "")
        if not find:
            return False, "find 为空"
        total = 0
        for par in iter_paragraphs(doc):
            total += replace_text(par, find, replace, bool(edit.get("all")))
            if total and not edit.get("all"):
                break
        return (total > 0), f"替换 {total} 处"

    if op == "replace_paragraph":
        par = find_paragraph(doc, edit.get("anchor", ""))
        if par is None:
            return False, "未找到锚点段落"
        set_paragraph_text(par, edit.get("text", ""))
        return True, "整段替换"

    if op == "insert_after":
        par = find_paragraph(doc, edit.get("anchor", ""))
        if par is None:
            return False, "未找到锚点段落"
        anchor_par = par
        for line in str(edit.get("text", "")).split("\n"):
            anchor_par = insert_paragraph_after(anchor_par, line)
        return True, "插入段落"

    if op == "append_table_row":
        tables = doc.tables
        idx = int(edit.get("table", -1))
        if idx < 0 or idx >= len(tables):
            return False, "表格序号越界"
        table = tables[idx]
        if not table.rows:
            return False, "表格没有可复制的行"
        new_tr = copy.deepcopy(table.rows[-1]._tr)
        table._tbl.append(new_tr)
        from docx.table import _Row

        row = _Row(new_tr, table)
        cells = edit.get("cells") or []
        for i, cell in enumerate(row.cells):
            value = cells[i] if i < len(cells) else ""
            set_paragraph_text(cell.paragraphs[0], str(value))
        return True, "追加表格行"

    if op == "set_cell":
        tables = doc.tables
        idx = int(edit.get("table", -1))
        if idx < 0 or idx >= len(tables):
            return False, "表格序号越界"
        table = tables[idx]
        r = int(edit.get("row", -1))
        c = int(edit.get("col", -1))
        if r < 0 or r >= len(table.rows) or c < 0 or c >= len(table.columns):
            return False, "单元格越界"
        set_paragraph_text(table.rows[r].cells[c].paragraphs[0], str(edit.get("text", "")))
        return True, "修改单元格"

    return False, f"未知操作 {op}"


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--input", required=True)
    parser.add_argument("--output", required=True)
    parser.add_argument("--edits", required=True)
    args = parser.parse_args()

    doc = Document(args.input)
    edits = json.load(open(args.edits, encoding="utf-8"))
    if not isinstance(edits, list):
        raise SystemExit("edits.json 必须是数组")

    applied, skipped = [], []
    for idx, edit in enumerate(edits, 1):
        try:
            ok, detail = apply_edit(doc, edit)
        except Exception as exc:  # 单条失败不影响其它修改
            ok, detail = False, f"{type(exc).__name__}: {exc}"
        record = {"index": idx, "op": edit.get("op", ""), "detail": detail}
        if ok:
            applied.append(record)
        else:
            skipped.append(record)

    out_dir = os.path.dirname(args.output)
    if out_dir:
        os.makedirs(out_dir, exist_ok=True)
    doc.save(args.output)
    log_path = args.output + ".edits.json"
    json.dump({"applied": applied, "skipped": skipped}, open(log_path, "w", encoding="utf-8"),
              ensure_ascii=False, indent=1)
    print(json.dumps({"output": args.output, "applied": len(applied), "skipped": len(skipped),
                      "log": log_path}, ensure_ascii=False))
    if skipped:
        print("有未应用的修改，请查看 " + log_path, file=sys.stderr)


if __name__ == "__main__":
    main()
