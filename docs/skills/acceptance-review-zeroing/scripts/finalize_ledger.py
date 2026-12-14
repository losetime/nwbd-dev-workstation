#!/usr/bin/env python3
"""验收意见归零 · 第 6 步：执行结果回填台账并计算关闭状态。

读取台账、各文档的 .edits.json 与 .revision.json，按判据自动判定
每条意见是否关闭，避免手工改 JSON 出错。

用法：
    python finalize_ledger.py ledger.json \
        --changed "D1=/abs/output/xx-V1.3.docx" \
        --date 2026-12-13 [--confirmed] [--conclusion "..."]

关闭判据：
  采纳：方案已确认 + 全部修改已应用（无 skipped）+ 文档已升版
        + 修订记录已回填 + 影响分析非空
  不采纳：方案已确认 + 原因属五类之一 + 依据非空

回填后写入 ledger.json（原地），并输出统计。
"""

import argparse
import datetime
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from zeroing_common import ensure_utf8, load_json, save_json

NOT_ADOPT_REASONS = ["资料不足", "表述歧义", "超出范围", "原文已覆盖", "不成立"]


def parse_changed(values):
    """解析 D1=/path 或 D1=V1.3=/path。"""
    result = {}
    for value in values or []:
        parts = value.split("=")
        if len(parts) < 2:
            raise SystemExit("--changed 格式应为 D1=/path 或 D1=V1.3=/path")
        doc_id = parts[0].strip()
        if len(parts) >= 3:
            version, path = parts[1].strip(), "=".join(parts[2:]).strip()
        else:
            version, path = "", "=".join(parts[1:]).strip()
        result[doc_id] = {"version": version, "path": os.path.abspath(path)}
    return result


def collect_edits(changed):
    """按文档收集 edits 日志：{doc_id: {"applied": [...], "skipped": [...]}}。"""
    logs = {}
    for doc_id, info in changed.items():
        log = load_json(info["path"] + ".edits.json", None)
        logs[doc_id] = log or {"applied": [], "skipped": []}
    return logs


def item_edits(item_no, logs):
    applied, skipped = [], []
    for doc_id, log in logs.items():
        for record in log.get("applied") or []:
            if record.get("item") == item_no:
                applied.append(record)
        for record in log.get("skipped") or []:
            if record.get("item") == item_no:
                skipped.append(record)
    return applied, skipped


def main():
    ensure_utf8()
    parser = argparse.ArgumentParser()
    parser.add_argument("ledger")
    parser.add_argument("--changed", action="append", default=[],
                        help="D1=V1.3=/abs/path，可多次")
    parser.add_argument("--date", default="")
    parser.add_argument("--confirmed", action="store_true",
                        help="整改方案已经用户确认")
    parser.add_argument("--conclusion", default="")
    parser.add_argument("--manual", action="append", default=[],
                        help="R-03=人工实施说明，用于无法脚本修改但已人工完成的意见")
    args = parser.parse_args()

    manual = {}
    for value in args.manual:
        if "=" not in value:
            raise SystemExit("--manual 格式应为 R-03=人工实施说明")
        key, text = value.split("=", 1)
        manual[key.strip()] = text.strip()

    data = load_json(args.ledger)
    if data is None:
        raise SystemExit("台账不存在：%s" % args.ledger)
    date = args.date or datetime.date.today().isoformat()
    changed = parse_changed(args.changed)
    logs = collect_edits(changed)

    confirm = data.setdefault("confirmation", {})
    if args.confirmed:
        confirm["confirmed"] = True
        if not confirm.get("date"):
            confirm["date"] = date

    docs = {doc.get("id"): doc for doc in data.get("target_docs") or []}
    for doc_id, doc in docs.items():
        if doc_id in changed:
            info = changed[doc_id]
            doc["changed"] = True
            doc["new_path"] = info["path"]
            doc["new_version"] = info["version"] or doc.get("new_version", "")
            revision = load_json(info["path"] + ".revision.json", None)
            doc["revision_done"] = revision is not None
            doc["result"] = ("已升版 %s 并回填修订记录" % doc["new_version"]
                             if revision else "已升版但修订记录待补录")
        elif doc.get("need_change", True):
            doc["changed"] = False
            doc.setdefault("result", "未发生实际修改，未升版")

    items = data.get("items") or []
    for item in items:
        number = item.get("no", "")
        disposition = item.get("disposition", "")
        impacts = item.get("impacts") or []
        reasons = []

        if not confirm.get("confirmed"):
            reasons.append("整改方案未确认")

        if disposition == "采纳":
            if not impacts:
                reasons.append("缺少影响分析")
            applied, skipped = item_edits(number, logs)
            if skipped:
                reasons.append("修改未应用：" + "；".join(
                    str(r.get("detail", "")) for r in skipped[:3]))
            doc_ids = {impact.get("doc_id") for impact in impacts}
            for doc_id in doc_ids:
                doc = docs.get(doc_id)
                if doc is None:
                    reasons.append("影响分析指向不存在的文档")
                elif not doc.get("changed"):
                    reasons.append("文档 %s 未修改" % doc.get("name"))
                elif not doc.get("revision_done"):
                    reasons.append("文档 %s 修订记录未回填" % doc.get("name"))
            if impacts and not applied and not skipped and number not in manual:
                reasons.append("未找到对应修改记录")
            evidence = []
            if number in manual:
                evidence.append(manual[number])
            for record in applied:
                evidence.append(record.get("section") or record.get("detail", ""))
            if evidence:
                item["evidence"] = "；".join(dict.fromkeys(evidence))
        elif disposition == "不采纳":
            reason_text = item.get("not_adopt_reason", "")
            if not any(key in reason_text for key in NOT_ADOPT_REASONS):
                reasons.append("不采纳原因未按五类写明")
            if not item.get("basis", "").strip():
                reasons.append("不采纳缺少可核对依据")
        else:
            reasons.append("处理方式未判定")

        if reasons:
            item["status"] = "未关闭"
            item["open_reason"] = "；".join(dict.fromkeys(reasons))
            item["verification"] = item.get("verification") or "待验证"
        else:
            item["status"] = "已关闭"
            item["open_reason"] = ""
            if disposition == "采纳":
                item["verification"] = ("自查通过（%s）；方案确认（%s）"
                                        % (date, confirm.get("date", date)))
            else:
                item["verification"] = "澄清理由经认可（%s）" % confirm.get("date", date)
        item["confirmed"] = bool(confirm.get("confirmed"))

    open_items = [item for item in items if item.get("status") != "已关闭"]
    if args.conclusion:
        data["conclusion"] = args.conclusion
    elif open_items:
        data["conclusion"] = ("未归零：共 %d 条意见，已关闭 %d 条、未关闭 %d 条，"
                              "剩余项：%s。"
                              % (len(items), len(items) - len(open_items),
                                 len(open_items),
                                 "、".join(i.get("no", "") for i in open_items)))
    else:
        data["conclusion"] = "已归零：全部 %d 条意见均已关闭。" % len(items)
    data["report"]["date"] = date

    save_json(args.ledger, data)
    print("回填完成：意见 %d 条，已关闭 %d 条，未关闭 %d 条。"
          % (len(items), len(items) - len(open_items), len(open_items)))
    if open_items:
        print("未关闭：" + "、".join(i.get("no", "") for i in open_items))


if __name__ == "__main__":
    main()
