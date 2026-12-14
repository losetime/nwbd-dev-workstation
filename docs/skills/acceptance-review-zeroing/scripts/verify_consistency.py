#!/usr/bin/env python3
"""验收意见归零 · 交付前自检：台账、修改版文档、修订记录的相互一致性。

用法：
    python verify_consistency.py ledger.json [--stage final]

检查项：
  1. 编号唯一，每条都有处理方式与关闭状态；
  2. 不采纳项：原因属五类之一，依据非空；
  3. 采纳项：有影响分析，已关闭的必须有实际修改证据；
  4. 未关闭项：必须写明未关闭原因；
  5. 升版文档：新版本号存在、文件存在；
  6. 修订记录：修改版文档最新一行覆盖影响分析里的章节号；
  7. 归零结论与未关闭数一致。

退出码：0 全部通过；1 存在不通过项。
"""

import argparse
import json
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from docx import Document

from zeroing_common import (
    detect_revision_table,
    ensure_utf8,
    find_col,
)

NOT_ADOPT_REASONS = ["资料不足", "表述歧义", "超出范围", "原文已覆盖", "不成立"]
SECTION_NO_RE = re.compile(r"\d+(?:\.\d+)+")


def load(path):
    with open(path, encoding="utf-8") as fh:
        return json.load(fh)


def revision_sections(path):
    """取修订记录表最后一条非空章节内容。"""
    if not path or not os.path.exists(path):
        return None
    doc = Document(path)
    found = detect_revision_table(doc)
    if found is None:
        return None
    table_index, header_row, header = found
    table = doc.tables[table_index]
    col = find_col(header, ["章节", "章节号", "修改章节", "更改章节"])
    if col is None:
        return None
    text = ""
    for row in table.rows[header_row + 1:]:
        cells = [c.text.strip() for c in row.cells]
        if col < len(cells) and cells[col]:
            text = cells[col]
    return text


def section_tokens(section):
    """章节标识：优先取编号，没有编号取标题文字。"""
    if not section:
        return []
    numbers = SECTION_NO_RE.findall(section)
    if numbers:
        return numbers
    return [section.strip()] if section.strip() else []


def check(data, stage):
    problems, notes = [], []
    items = data.get("items") or []
    docs = {d.get("id"): d for d in data.get("target_docs") or []}

    seen = {}
    for item in items:
        number = item.get("no", "")
        if not number:
            problems.append("存在无编号意见")
        if number in seen:
            problems.append("意见编号重复：%s" % number)
        seen[number] = True

        disposition = item.get("disposition", "")
        status = item.get("status", "")
        if disposition not in ("采纳", "不采纳"):
            problems.append("%s：处理方式未判定（%s）" % (number, disposition or "空"))
        if status not in ("已关闭", "未关闭"):
            problems.append("%s：关闭状态非法（%s）" % (number, status or "空"))

        if disposition == "不采纳":
            reason = item.get("not_adopt_reason", "")
            if not any(key in reason for key in NOT_ADOPT_REASONS):
                problems.append("%s：不采纳原因未按五类写明（%s）" % (number, reason or "空"))
            if not item.get("basis", "").strip():
                problems.append("%s：不采纳缺少可核对依据" % number)
        elif disposition == "采纳":
            impacts = item.get("impacts") or []
            if not impacts:
                problems.append("%s：采纳但无影响分析" % number)
            for impact in impacts:
                doc = docs.get(impact.get("doc_id"))
                if doc is None:
                    problems.append("%s：影响分析指向不存在的文档 %s"
                                    % (number, impact.get("doc_id")))
                    continue
                if status == "已关闭" and stage == "final":
                    if not doc.get("changed"):
                        problems.append("%s：已关闭但文档 %s 未升版"
                                        % (number, doc.get("name")))
                    if not impact.get("new_section"):
                        problems.append("%s：已关闭但缺少修改后章节" % number)

        if status == "未关闭" and not item.get("open_reason", "").strip():
            if stage == "final":
                problems.append("%s：未关闭但未写原因" % number)

    for doc in docs.values():
        if not doc.get("changed"):
            continue
        new_path = doc.get("new_path", "")
        if not doc.get("new_version"):
            problems.append("文档 %s：已修改但无新版本号" % doc.get("name"))
        if not new_path or not os.path.exists(new_path):
            problems.append("文档 %s：修改版文件不存在（%s）"
                            % (doc.get("name"), new_path or "空"))

    if stage == "final":
        for doc_id, doc in docs.items():
            if not doc.get("changed"):
                continue
            text = revision_sections(doc.get("new_path", ""))
            if text is None:
                problems.append("文档 %s：未找到修订记录表" % doc.get("name"))
                continue
            log_path = (doc.get("new_path") or "") + ".edits.json"
            edit_log = load(log_path) if os.path.exists(log_path) else None
            for item in items:
                if item.get("status") != "已关闭" or item.get("disposition") != "采纳":
                    continue
                impacts = [i for i in (item.get("impacts") or [])
                           if i.get("doc_id") == doc_id]
                if not impacts:
                    continue
                if edit_log is not None:
                    applied = [r for r in edit_log.get("applied") or []
                               if r.get("item") == item.get("no")]
                    if applied:
                        records = [str(r.get("section") or "") for r in applied]
                        for impact in impacts:
                            tokens = section_tokens(impact.get("new_section")
                                                    or impact.get("orig_section"))
                            if tokens and not any(t in s for s in records for t in tokens):
                                problems.append("%s：修改日志的章节与影响分析不一致（文档 %s）"
                                                % (item.get("no"), doc.get("name")))
                    elif "人工" not in (item.get("evidence") or ""):
                        problems.append("%s：修改日志中无该意见的应用记录（文档 %s）"
                                        % (item.get("no"), doc.get("name")))
                for impact in impacts:
                    tokens = section_tokens(impact.get("new_section")
                                            or impact.get("orig_section"))
                    if tokens and not any(t in text for t in tokens):
                        problems.append("%s：修订记录未覆盖章节 %s（文档 %s）"
                                        % (item.get("no"), impact.get("new_section"),
                                           doc.get("name")))

        open_count = sum(1 for item in items if item.get("status") != "已关闭")
        conclusion = data.get("conclusion", "")
        if open_count == 0 and "已归零" not in conclusion:
            problems.append("结论与状态不一致：无未关闭项但结论未写「已归零」")
        if open_count > 0 and "已归零" in conclusion:
            problems.append("结论与状态不一致：存在 %d 条未关闭项却写「已归零」" % open_count)
        notes.append("未关闭项：%d 条" % open_count)

    notes.append("意见合计：%d 条" % len(items))
    notes.append("采纳：%d 条；不采纳：%d 条"
                 % (sum(1 for i in items if i.get("disposition") == "采纳"),
                    sum(1 for i in items if i.get("disposition") == "不采纳")))
    return problems, notes


def main():
    ensure_utf8()
    parser = argparse.ArgumentParser()
    parser.add_argument("ledger")
    parser.add_argument("--stage", choices=["pending", "final"], default="final")
    parser.add_argument("--out", default="")
    args = parser.parse_args()

    data = load(args.ledger)
    problems, notes = check(data, args.stage)

    result = {"stage": args.stage, "passed": not problems,
              "problems": problems, "notes": notes}
    out = args.out or os.path.join(os.path.dirname(os.path.abspath(args.ledger)),
                                   "verify.json")
    with open(out, "w", encoding="utf-8") as fh:
        json.dump(result, fh, ensure_ascii=False, indent=2)

    for note in notes:
        print(note)
    if problems:
        print("自检未通过 %d 项：" % len(problems), file=sys.stderr)
        for problem in problems:
            print("  - %s" % problem, file=sys.stderr)
        sys.exit(1)
    print("自检通过。")


if __name__ == "__main__":
    main()
