#!/usr/bin/env python3
"""平台模式交付前检查：章节编号连续、进度日期可追溯、无 Mermaid/占位符。

用法：
    python3 check_platform.py --doc 方案.md [--brief inputs/02-项目背景.md]
"""

import argparse
import json
import os
import re
import sys

HEAD = re.compile(r"^##\s+(\d+)\s+", re.M)
DATE = re.compile(r"\b20\d{2}-\d{2}-\d{2}\b")
PLACEHOLDERS = re.compile(r"TODO|待补充|待填|xxx|XXX")
MERMAID = re.compile(r"```mermaid")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--doc", required=True)
    parser.add_argument("--brief", default="")
    args = parser.parse_args()

    text = open(args.doc, encoding="utf-8").read()
    errors = []
    warnings = []

    numbers = [int(m.group(1)) for m in HEAD.finditer(text)]
    if not numbers:
        errors.append("没有找到 ## 一级章节")
    else:
        expected = list(range(1, max(numbers) + 1))
        missing = [n for n in expected if n not in numbers]
        dup = sorted({n for n in numbers if numbers.count(n) > 1})
        if missing:
            errors.append("一级章节编号缺失：" + "、".join(map(str, missing)))
        if dup:
            errors.append("一级章节编号重复：" + "、".join(map(str, dup)))

    if MERMAID.search(text):
        errors.append("仍有 Mermaid 代码块，平台模式要求 Graphviz")
    if PLACEHOLDERS.search(text):
        errors.append("仍有 TODO/待补充/待填/xxx 占位内容")

    # 第 9 章内的日期必须在项目背景里出现
    m = re.search(r"^##\s+9\s+.*?(?=^##\s+\d+\s+|\Z)", text, re.S | re.M)
    if m and args.brief and os.path.exists(args.brief):
        brief = open(args.brief, encoding="utf-8").read()
        dates = sorted(set(DATE.findall(m.group(0))))
        for d in dates:
            if d not in brief:
                errors.append(f"第 9 章日期 {d} 未在项目背景中找到")
    elif m and args.brief:
        warnings.append(f"项目背景不存在：{args.brief}，跳过日期核对")

    # 接口数量提示（人工核对）
    counts = re.findall(r"(\d+)\s*类外部接口", text)
    if counts:
        warnings.append("外部接口数量表述：" + "、".join(sorted(set(counts))) + "，请核对全文一致")

    report = {"errors": errors, "warnings": warnings}
    print(json.dumps(report, ensure_ascii=False, indent=1))
    if errors:
        sys.exit(1)


if __name__ == "__main__":
    main()
