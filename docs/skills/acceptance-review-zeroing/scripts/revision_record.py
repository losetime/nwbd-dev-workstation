#!/usr/bin/env python3
"""验收意见归零 · 第 5 步：回填文档内修订记录表。

只处理文档内的修订记录表（版本/日期/章节/修订人/修改依据及内容）。
定位不到表格即退出码 2，由调用方把对应意见标「未关闭」，绝不往
其它表格里写。

用法：
    python revision_record.py --file "output/xx-V1.3.docx" --version V1.3 \
        --date 2026-12-13 --sections "3.2.5 在线考试、4.1 成绩管理" \
        --editor "待填" --basis "根据《需求验收意见》修改" [--dry-run]

退出码：0 成功；2 未找到修订记录表或已存在同版本行；5 参数错误。
"""

import argparse
import copy
import json
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from docx import Document
from docx.oxml import OxmlElement
from docx.oxml.ns import qn
from docx.table import _Row

from zeroing_common import (
    bump_version,
    detect_revision_table,
    ensure_utf8,
    find_col,
    heading_level,
    set_paragraph_text,
)

REVISION_COLUMNS = {
    "version": ["版本号", "版本", "版次"],
    "date": ["日期", "修订日期", "更改日期"],
    "section": ["章节", "章节号", "修改章节", "更改章节"],
    "editor": ["修订人", "修改人", "更改人", "编制人"],
    "basis": ["修改依据及内容", "修改依据", "更改依据", "修订内容",
              "依据", "内容"],
}


def blank_row(row):
    for cell in row.cells:
        for par in list(cell.paragraphs)[1:]:
            par._p.getparent().remove(par._p)
        if cell.paragraphs:
            set_paragraph_text(cell.paragraphs[0], "")


def enable_update_fields(doc):
    """让 Word 打开时提示更新目录/页码。"""
    settings = doc.settings.element
    if settings.find(qn("w:updateFields")) is not None:
        return
    element = OxmlElement("w:updateFields")
    element.set(qn("w:val"), "true")
    settings.append(element)


def sync_version(doc, old, new, revision_table_index=None):
    """把封面区与页眉页脚的旧版本号同步为新版本号。

    处理范围：第一个标题之前的段落、修订记录表之前的封面表格单元格、
    页眉页脚。正文与修订记录历史行不动（revision_table_index 之后的表格跳过）。
    """
    changed = []

    def swap_in(par):
        text = par.text
        if old and re.search(r"(?<![\d.])" + re.escape(old) + r"(?![\d.])", text):
            set_paragraph_text(par, re.sub(r"(?<![\d.])" + re.escape(old) + r"(?![\d.])",
                                           new, text))
            changed.append(text.strip()[:40])

    for par in doc.paragraphs:
        if heading_level(par) > 0:
            break
        swap_in(par)
    # 封面区表格：只处理修订记录表之前的表格，避免改写修订记录历史版本行
    for ti, table in enumerate(doc.tables):
        if revision_table_index is not None and ti >= revision_table_index:
            break
        for row in table.rows:
            for cell in row.cells:
                for par in cell.paragraphs:
                    swap_in(par)
    for section in doc.sections:
        for part in (section.header, section.footer,
                     section.first_page_header, section.first_page_footer):
            for par in part.paragraphs:
                swap_in(par)
    return changed


def detect_header_row(table, header_row):
    header = [c.text.strip() for c in table.rows[header_row].cells]
    return {key: find_col(header, keys) for key, keys in REVISION_COLUMNS.items()}, header


def last_version(table, header_row):
    header = [c.text.strip() for c in table.rows[header_row].cells]
    col = find_col(header, REVISION_COLUMNS["version"])
    if col is None:
        return ""
    for row in reversed(table.rows[header_row + 1:]):
        cells = [c.text.strip() for c in row.cells]
        if col < len(cells) and cells[col]:
            return cells[col]
    return ""


def main():
    ensure_utf8()
    parser = argparse.ArgumentParser()
    parser.add_argument("--file", required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--date", required=True)
    parser.add_argument("--sections", required=True)
    parser.add_argument("--editor", default="待填")
    parser.add_argument("--basis", required=True)
    parser.add_argument("--old-version", default="",
                        help="传入旧版本号时，同步封面与页眉页脚的版本号")
    parser.add_argument("--dry-run", action="store_true")
    args = parser.parse_args()

    if not os.path.exists(args.file):
        print("文件不存在：%s" % args.file, file=sys.stderr)
        sys.exit(5)

    doc = Document(args.file)
    found = detect_revision_table(doc)
    if found is None:
        print("未找到修订记录表，请人工补录。", file=sys.stderr)
        sys.exit(2)

    table_index, header_row, _ = found
    table = doc.tables[table_index]
    cols, header = detect_header_row(table, header_row)
    missing = [name for name, idx in cols.items() if idx is None]
    if "version" in missing or "section" in missing or "basis" in missing:
        print("修订记录表缺少必要列（版本/章节/修订依据），表头：%s" % "、".join(header),
              file=sys.stderr)
        sys.exit(2)

    if args.version.strip().lower() == "auto":
        if not args.old_version:
            print("--version auto 需要同时指定 --old-version", file=sys.stderr)
            sys.exit(5)
        try:
            args.version, kind = bump_version(args.old_version)
        except ValueError as exc:
            print(str(exc), file=sys.stderr)
            sys.exit(5)
        print("版本递增：%s → %s（%s）" % (args.old_version, args.version, kind))

    current = last_version(table, header_row)
    if current == args.version:
        print("修订记录中已存在版本 %s，未重复追加。" % args.version, file=sys.stderr)
        sys.exit(2)

    if not table.rows:
        print("修订记录表没有可复制的行。", file=sys.stderr)
        sys.exit(2)

    values = {
        "version": args.version,
        "date": args.date,
        "section": args.sections,
        "editor": args.editor,
        "basis": args.basis,
    }

    if args.dry_run:
        print("试运行：表 %d，表头行 %d，列映射 %s，现有版本 %s → 新版本 %s"
              % (table_index, header_row + 1, cols, current or "无", args.version))
        return

    new_tr = copy.deepcopy(table.rows[-1]._tr)
    table._tbl.append(new_tr)
    row = _Row(new_tr, table)
    blank_row(row)
    for key, value in values.items():
        col = cols.get(key)
        if col is None or col >= len(row.cells):
            continue
        set_paragraph_text(row.cells[col].paragraphs[0], value)

    enable_update_fields(doc)
    synced = []
    if args.old_version and args.old_version != args.version:
        synced = sync_version(doc, args.old_version, args.version,
                              revision_table_index=table_index)
    doc.save(args.file)
    with open(args.file + ".revision.json", "w", encoding="utf-8") as fh:
        json.dump({"file": os.path.abspath(args.file), "version": args.version,
                   "date": args.date, "sections": args.sections,
                   "editor": args.editor, "basis": args.basis,
                   "table": table_index, "header_row": header_row,
                   "version_synced": synced},
                  fh, ensure_ascii=False, indent=2)
    print("已追加修订记录：版本 %s，章节 %s" % (args.version, args.sections))
    if synced:
        print("已同步版本号：%d 处（封面/页眉页脚）" % len(synced))


if __name__ == "__main__":
    main()
