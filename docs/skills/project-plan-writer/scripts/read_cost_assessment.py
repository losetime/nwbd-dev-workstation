# -*- coding: utf-8 -*-
"""读取《项目成本评估表》xlsx 的「总表-一、实施成本」1~11 项。

输出 11 个费用项金额与备注，供项目策划书第 7 章「经费计划」直接使用。
不依赖上传文件名；按工作簿内容和表头识别「总表」。缺少必需字段时返回 ok=false，
由 preflight 转 NEEDS_INPUT 要求项目负责人重新上传正确模板。
"""
from __future__ import annotations

import argparse
import json
import re
import sys
import unicodedata
from pathlib import Path

INPUTS = Path("/workspace/inputs")

# 项目策划任务书经费计划的 11 个固定费用项（顺序固定）
FEE_ITEMS = [
    "硬件费用",
    "直接人工",
    "软件采购服务",
    "差旅费",
    "会议费（会场）",
    "专家咨询费",
    "实施费用（驻场）",
    "检测测试费",
    "外协费",
    "智能体费用",
    "其他直接支出",
]

# 归一化后的成本评估表费用项名 → 策划书经费计划费用项名
_ALIASES = {
    "硬件费用": "硬件费用",
    "直接人工": "直接人工",
    "软件采购服务": "软件采购服务",
    "差旅费": "差旅费",
    "会议费": "会议费（会场）",
    "专家咨询费": "专家咨询费",
    "实施费用": "实施费用（驻场）",
    "检测测试费": "检测测试费",
    "外协费": "外协费",
    "智能体费用": "智能体费用",
    "其他直接支出": "其他直接支出",
}


def normalize_text(value) -> str:
    text = unicodedata.normalize("NFKC", str(value or ""))
    text = re.sub(r"\s+", "", text)
    return text


def normalize_item(value) -> str:
    text = normalize_text(value)
    text = re.sub(r"^\d+[-—–.、:：]", "", text)
    text = re.sub(r"\([^)]*\)", "", text)
    return text


def parse_amount(value):
    """返回 (amount, error)。空值按 0，文本数值按 float，无法识别返回错误。"""
    if value is None:
        return 0.0, ""
    if isinstance(value, bool):
        return 0.0, f"金额 {value!r} 不是数字"
    if isinstance(value, (int, float)):
        return float(value), ""
    text = unicodedata.normalize("NFKC", str(value)).strip()
    text = text.replace(",", "").replace("¥", "").replace("￥", "").replace("元", "").strip()
    if text in {"", "-", "—", "/"}:
        return 0.0, ""
    try:
        return float(text), ""
    except ValueError:
        return 0.0, f"金额 {value!r} 无法解析"


def find_cost_sheet(workbook):
    """优先选择「总表」；否则找包含 实施成本 + 费用项 的工作表。"""
    candidates = list(workbook.worksheets)
    for ws in candidates:
        if normalize_text(ws.title) == "总表":
            return ws
    for ws in candidates:
        rows = list(ws.iter_rows(min_row=1, max_row=min(ws.max_row or 1, 80), values_only=True))
        text = " ".join(normalize_text(v) for row in rows for v in row if v is not None)
        if "实施成本" in text and "费用项" in text:
            return ws
    return None


def extract_from_path(path: Path) -> dict:
    result = {
        "ok": False,
        "file": path.name,
        "sheet": "",
        "items": [],
        "total": 0.0,
        "missing": [],
        "errors": [],
    }
    try:
        import openpyxl
    except Exception as err:  # noqa: BLE001
        result["errors"].append(f"缺少 openpyxl：{err}")
        return result
    try:
        wb = openpyxl.load_workbook(str(path), data_only=True, read_only=True)
    except Exception as err:  # noqa: BLE001
        result["errors"].append(f"无法读取 xlsx：{err}")
        return result
    try:
        ws = find_cost_sheet(wb)
        if ws is None:
            result["errors"].append("未找到「总表」或包含「实施成本/费用项」的工作表")
            return result
        result["sheet"] = ws.title
        rows = [list(row) for row in ws.iter_rows(values_only=True)]

        # 识别「费用项 / 费用 / 备注」所在列，兼容少量列偏移
        label_col, amount_col, note_col = 0, 1, 3
        header_idx = -1
        for ri, row in enumerate(rows[:30]):
            labels = [normalize_text(v) for v in row]
            if "费用项" in labels:
                header_idx = ri
                label_col = labels.index("费用项")
                for ci, text in enumerate(labels):
                    if ci > label_col and text == "费用" and amount_col == 1:
                        amount_col = ci
                    if text == "备注":
                        note_col = ci
                break

        # 优先只在「一、实施成本」区段中提取，避免命中其他章节同名项
        start = header_idx + 1 if header_idx >= 0 else 0
        end = len(rows)
        found_section = False
        for ri in range(start, len(rows)):
            row = rows[ri]
            label = normalize_text(row[label_col] if label_col < len(row) else "")
            if "实施成本" in label:
                found_section = True
                start = ri + 1
                continue
            if found_section and ("其他费用" in label or label.startswith("二、")):
                end = ri
                break
        if not found_section:
            start = header_idx + 1 if header_idx >= 0 else 0

        found: dict[str, tuple[float, str, str]] = {}
        for row in rows[start:end]:
            raw_label = row[label_col] if label_col < len(row) else ""
            base = normalize_item(raw_label)
            target = _ALIASES.get(base)
            if not target or target in found:
                continue
            raw_amount = row[amount_col] if amount_col < len(row) else None
            amount, err = parse_amount(raw_amount)
            if err:
                result["errors"].append(f"{target}：{err}")
            note = ""
            if note_col < len(row) and row[note_col] is not None:
                candidate = str(row[note_col]).strip()
                if candidate and not re.fullmatch(r'-?\d+(?:\.\d+)?', candidate):
                    note = candidate
            found[target] = (round(amount, 2), note, str(raw_label).strip())

        total = 0.0
        missing = []
        for idx, name in enumerate(FEE_ITEMS, start=1):
            if name not in found:
                missing.append(name)
                continue
            amount, note, source = found[name]
            total += amount
            result["items"].append(
                {
                    "index": idx,
                    "name": name,
                    "source_name": source,
                    "amount": round(amount, 2),
                    "note": note,
                }
            )
        result["missing"] = missing
        result["total"] = round(total, 2)
        result["ok"] = not missing and not result["errors"]
        return result
    finally:
        try:
            wb.close()
        except Exception:  # noqa: BLE001
            pass


def discover_xlsx(inputs: Path) -> list[Path]:
    if not inputs.exists():
        return []
    return sorted(
        p for p in inputs.glob("*")
        if p.is_file() and p.suffix.lower() == ".xlsx" and not p.name.startswith("~$")
    )


def extract_best(inputs: Path) -> dict:
    files = discover_xlsx(inputs)
    if not files:
        return {
            "ok": False,
            "file": "",
            "sheet": "",
            "items": [],
            "total": 0.0,
            "missing": [name for name in FEE_ITEMS],
            "errors": ["未上传项目成本评估表（.xlsx）"],
        }
    first_error = None
    for path in files:
        result = extract_from_path(path)
        if result.get("ok"):
            return result
        if first_error is None:
            first_error = result
    return first_error or {
        "ok": False,
        "file": "",
        "sheet": "",
        "items": [],
        "total": 0.0,
        "missing": FEE_ITEMS[:],
        "errors": ["没有可用的项目成本评估表"],
    }


def error_summary(result: dict) -> str:
    parts = []
    missing = result.get("missing") or []
    if missing:
        parts.append("缺少费用项：" + "、".join(missing))
    errors = result.get("errors") or []
    if errors:
        parts.extend(errors[:3])
    return "；".join(parts) or "格式无法识别"


def main() -> None:
    ap = argparse.ArgumentParser(description="读取项目成本评估表并输出 11 项经费计划")
    ap.add_argument("--inputs", default=str(INPUTS), help="输入目录（默认 /workspace/inputs）")
    ap.add_argument("--file", default="", help="指定成本评估表 xlsx 路径")
    ap.add_argument("--output", default="", help="把解析结果写入 JSON 文件")
    args = ap.parse_args()

    if args.file:
        result = extract_from_path(Path(args.file))
    else:
        result = extract_best(Path(args.inputs))

    payload = json.dumps(result, ensure_ascii=False, indent=2)
    if args.output:
        Path(args.output).write_text(payload + "\n", encoding="utf-8")
    print(payload)
    if not result.get("ok"):
        print(f"NEEDS_INPUT: 项目成本评估表不可用：{error_summary(result)}；请上传标准《项目成本评估表》.xlsx 后继续。", file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
