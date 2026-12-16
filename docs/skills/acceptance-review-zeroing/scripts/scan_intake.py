#!/usr/bin/env python3
"""验收意见归零 · 第 1 步：输入验收与意见提取。

按内容识别，不按文件名识别：扫描上传资料里的表格，命中
「验收意见跟踪表 / 问题跟踪表」即认定为意见源；其余可解析
的 docx 视为被验收文档。

用法：
    python scan_intake.py --inputs "inputs" --out "output" \
        [--project "课程考核管理系统"] [--review-name "需求验收"] \
        [--review-type "需求验收"] [--round "第1轮"]

产出：
    <out>/intake.json   核对结果与识别明细
    <out>/ledger.json   台账草稿
    <out>/intake.md     资料核对表（人读）

退出码：0 通过；2 缺必填资料；3 意见源无法解析。
"""

import argparse
import datetime
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from docx import Document

from zeroing_common import (
    cell_hits_keyword,
    detect_opinion_tables,
    detect_revision_table,
    ensure_utf8,
    find_col,
    pick_version_from_table,
    save_json,
    version_from_text,
)

SUPPORTED = {".docx", ".xlsx", ".xlsm", ".pdf", ".md", ".txt"}

COLUMNS = {
    "no": ["意见编号", "问题编号", "序号", "编号", "no"],
    "content": ["意见内容", "验收意见", "审查意见", "问题描述", "整改要求",
                "验收问题", "意见", "问题"],
    "proposer": ["提出人", "提出单位", "验收人", "验收专家", "专家"],
    "category": ["意见类别", "问题类别", "类别", "分类", "类型"],
    "owner": ["责任人", "责任部门", "负责人", "整改人", "责任单位"],
    "status": ["处理状态", "关闭状态", "状态", "进展", "完成情况"],
    "verification": ["验证结论", "验证", "确认结论", "复核结论", "关闭结论"],
    "reply": ["答复", "回复", "整改措施", "处理意见", "处理情况", "纠正措施"],
}


def cell_of(row, idx):
    if idx is None or idx >= len(row):
        return ""
    return str(row[idx] or "").strip()


META_KEYS = [
    ("time", ["验收时间", "会议时间", "时间"]),
    ("place", ["验收地点", "会议地点", "地点"]),
    ("host", ["主持人", "主持"]),
    ("attendees", ["参会人员", "参加人员", "参会人", "出席人员"]),
    ("conclusion", ["验收结论", "会议结论", "结论"]),
]


def extract_review_meta(paragraphs):
    """从纪要段落里取验收时间/地点/主持/参会/结论。"""
    meta = {}
    for line in paragraphs[:80]:
        text = line.strip()
        if not text or len(text) > 120:
            continue
        for key, names in META_KEYS:
            if key in meta:
                continue
            for name in names:
                if text.startswith(name):
                    value = re.sub(r"^%s\s*[：:]\s*" % name, "", text).strip()
                    if value and value != text:
                        meta[key] = value
                    break
    return meta


def scan_docx(path):
    doc = Document(path)
    paragraphs = [p.text.strip() for p in doc.paragraphs]
    text_len = sum(len(p) for p in paragraphs)
    info = {
        "kind": "docx",
        "readable": text_len > 0 or len(doc.tables) > 0,
        "paragraphs": sum(1 for p in paragraphs if p),
        "tables": len(doc.tables),
        "revision_table": None,
        "opinion_tables": [],
        "version": "",
        "version_source": "",
        "review_meta": {},
    }

    revision = detect_revision_table(doc)
    if revision:
        t_idx, header_row, header = revision
        table = doc.tables[t_idx]
        info["revision_table"] = {
            "table": t_idx,
            "header_row": header_row,
            "header": header,
            "rows": max(0, len(table.rows) - header_row - 1),
        }
        value = pick_version_from_table(table, header_row)
        if value:
            info["version"] = value
            info["version_source"] = "修订记录表末行"

    if not info["version"]:
        value = version_from_text("\n".join(paragraphs[:60]))
        if value:
            info["version"] = value
            info["version_source"] = "封面正文"

    if not info["version"]:
        value = version_from_text(os.path.basename(path))
        if value:
            info["version"] = value
            info["version_source"] = "文件名"

    for hit in detect_opinion_tables(doc):
        table = doc.tables[hit["table"]]
        header = hit["header"]
        rows = []
        for row in table.rows[hit["header_row"] + 1:]:
            rows.append([c.text.strip() for c in row.cells])
        info["opinion_tables"].append({
            "table": hit["table"],
            "header_row": hit["header_row"],
            "header": header,
            "rows": rows,
            "score": hit["score"],
        })
    info["review_meta"] = extract_review_meta(paragraphs)
    return info


def scan_xlsx(path):
    from openpyxl import load_workbook

    workbook = load_workbook(path, read_only=True, data_only=True)
    info = {
        "kind": "xlsx",
        "readable": True,
        "paragraphs": 0,
        "tables": 0,
        "revision_table": None,
        "opinion_tables": [],
        "version": "",
        "version_source": "",
        "sheets": [],
    }
    for sheet in workbook.worksheets:
        rows = []
        for row in sheet.iter_rows(values_only=True):
            rows.append([("" if v is None else str(v)).strip() for v in row])
            if len(rows) >= 400:
                break
        info["sheets"].append({"name": sheet.title, "rows": len(rows)})
        info["tables"] += 1
        best = pick_header(rows)
        if best:
            header_row, header = best
            info["opinion_tables"].append({
                "table": len(info["opinion_tables"]),
                "sheet": sheet.title,
                "header_row": header_row,
                "header": header,
                "rows": rows[header_row + 1:],
                "score": 0,
            })
    workbook.close()
    return info


def pick_header(rows, max_scan=40):
    """在表格前 max_scan 行里挑最像意见表的表头（单元格级短词匹配）。"""
    best = None
    for idx, row in enumerate(rows[:max_scan]):
        if not any((c or "").strip() for c in row):
            continue
        has_content = cell_hits_keyword(row, COLUMNS["content"])
        has_number = cell_hits_keyword(row, ["序号", "编号", "No", "NO"])
        extra = sum(1 for k in ["提出人", "责任人", "状态", "答复", "整改措施", "验证"]
                    if cell_hits_keyword(row, [k]))
        if has_content and (has_number or extra >= 1):
            score = extra + (2 if has_number else 0)
            if best is None or score > best[0]:
                best = (score, idx, row)
    if best is None:
        return None
    return best[1], best[2]


def scan_pdf(path):
    info = {
        "kind": "pdf",
        "readable": False,
        "paragraphs": 0,
        "tables": 0,
        "revision_table": None,
        "opinion_tables": [],
        "version": "",
        "version_source": "",
    }
    try:
        import pdfplumber

        with pdfplumber.open(path) as pdf:
            texts = []
            for page in pdf.pages[:30]:
                texts.append(page.extract_text() or "")
                for table in page.extract_tables() or []:
                    rows = [[("" if c is None else str(c)).strip() for c in row]
                            for row in table]
                    best = pick_header(rows)
                    if best:
                        header_row, header = best
                        info["opinion_tables"].append({
                            "table": len(info["opinion_tables"]),
                            "header_row": header_row,
                            "header": header,
                            "rows": rows[header_row + 1:],
                            "score": 0,
                        })
            text = "\n".join(texts)
            info["paragraphs"] = len(text.strip())
            info["readable"] = len(text.strip()) >= 50
            info["version"] = version_from_text(text[:2000])
            if info["version"]:
                info["version_source"] = "正文"
            info["review_meta"] = extract_review_meta(text.splitlines())
    except Exception as exc:  # PDF 解析失败不阻断，转为提示
        info["error"] = "%s: %s" % (type(exc).__name__, exc)
    return info


def scan_text(path):
    info = {
        "kind": "text",
        "readable": True,
        "paragraphs": 0,
        "tables": 0,
        "revision_table": None,
        "opinion_tables": [],
        "version": "",
        "version_source": "",
    }
    with open(path, encoding="utf-8", errors="ignore") as fh:
        lines = fh.read().splitlines()
    info["paragraphs"] = sum(1 for line in lines if line.strip())
    table_rows, current = [], []
    for line in lines:
        if line.strip().startswith("|"):
            cells = [c.strip() for c in line.strip().strip("|").split("|")]
            if all(re.match(r"^:?-{2,}:?$", c) for c in cells if c):
                continue
            current.append(cells)
        elif current:
            table_rows.append(current)
            current = []
    if current:
        table_rows.append(current)
    for rows in table_rows:
        best = pick_header(rows)
        if best:
            header_row, header = best
            info["opinion_tables"].append({
                "table": len(info["opinion_tables"]),
                "header_row": header_row,
                "header": header,
                "rows": rows[header_row + 1:],
                "score": 0,
            })
    info["tables"] = len(table_rows)
    info["version"] = version_from_text(os.path.basename(path))
    if info["version"]:
        info["version_source"] = "文件名"
    return info


def extract_items(tables, source_name):
    """把命中的表格行转成台账条目。"""
    items = []
    for table in tables:
        header = table["header"]
        cols = {key: find_col(header, keys) for key, keys in COLUMNS.items()}
        if cols["content"] is None:
            continue
        for row in table["rows"]:
            content = cell_of(row, cols["content"])
            if not content or content in ("意见内容", "问题描述"):
                continue
            source_no = cell_of(row, cols["no"])
            items.append({
                "no": source_no,
                "source_no": source_no,
                "proposer": cell_of(row, cols["proposer"]),
                "category": cell_of(row, cols["category"]),
                "content": content,
                "disposition": "",
                "not_adopt_reason": "",
                "basis": "",
                "impacts": [],
                "evidence": "",
                "verification": cell_of(row, cols["verification"]),
                "raw_status": cell_of(row, cols["status"]),
                "raw_reply": cell_of(row, cols["reply"]),
                "owner": cell_of(row, cols["owner"]),
                "status": "未关闭",
                "open_reason": "",
                "confirmed": False,
                "source_file": source_name,
                "source_table": table["table"],
            })
    return dedupe(items)


def dedupe(items):
    """同号同内容合并并记重复次数；同号不同内容标记编号冲突。"""
    merged, index = [], {}
    for item in items:
        key = (item["no"], item["content"])
        if item["no"] and key in index:
            target = index[key]
            target["duplicates"] = target.get("duplicates", 1) + 1
            continue
        index[key] = item
        merged.append(item)

    conflicts = {}
    for item in merged:
        if item["no"]:
            conflicts.setdefault(item["no"], []).append(item)
    for number, group in conflicts.items():
        if len({g["content"] for g in group}) > 1:
            for g in group:
                g["conflict"] = "编号冲突"

    for idx, item in enumerate(merged, 1):
        if not item["no"]:
            item["no"] = "R-%02d" % idx
            item["platform_no"] = True
    return merged


def build_checklist(task, files, opinion_sources, targets, blocked_reason):
    checklist = []

    def add(item, ok, usage, impact):
        checklist.append({"item": item, "status": "具备" if ok else "缺失",
                          "usage": usage, "impact": impact})

    add("验收意见源（跟踪表/问题表）", bool(opinion_sources),
        "逐条判定与归零", "无意见源则无法开展归零")
    add("被验收文档（.docx）", bool(targets),
        "影响分析定位与定点修改", "无被验收文档则无法做影响分析")
    with_revision = [t for t in targets if t.get("revision_table")]
    add("被验收文档的修订记录表", len(with_revision) == len(targets) and bool(targets),
        "取权威版本号、回填修订记录", "缺表无法升版，按规则阻断")
    add("被验收文档版本号", all(t.get("version") for t in targets) and bool(targets),
        "版本递增依据", "缺版本号需人工指定新版本")
    add("整改依据文档（基线/接口/上位规范）", False,
        "扩大影响分析可核对范围", "仅能在已上传文档内做影响分析")
    add("验收记录或会议纪要", any(f.get("review_meta") for f in files),
        "填充验收概况", "概况栏填「待确认」")
    add("编制人姓名", False, "修订记录与报告签署", "修订人写「待填」")

    if blocked_reason:
        checklist.append({"item": "开工条件", "status": "未满足",
                          "usage": "—", "impact": blocked_reason})
    return checklist


def render_markdown(intake):
    lines = ["# 资料核对表", ""]
    task = intake["task"]
    lines.append("| 项 | 值 |")
    lines.append("|---|---|")
    lines.append("| 项目名称 | %s |" % (task.get("project") or "待确认"))
    lines.append("| 验收名称 | %s |" % (task.get("review_name") or "待确认"))
    lines.append("| 验收类型 | %s |" % (task.get("review_type") or "待推断"))
    lines.append("| 验收轮次 | %s |" % (task.get("round") or "待确认"))
    lines.append("")
    lines.append("## 一、资料核对")
    lines.append("")
    lines.append("| 资料项 | 状态 | 用途 | 缺失影响 |")
    lines.append("|---|---|---|---|")
    for row in intake["checklist"]:
        lines.append("| %s | %s | %s | %s |" % (
            row["item"], row["status"], row["usage"], row["impact"]))
    lines.append("")
    lines.append("## 二、识别到的意见源")
    lines.append("")
    if intake["opinion_sources"]:
        lines.append("| 文件 | 表格 | 表头行 | 意见条数 |")
        lines.append("|---|---|---|---|")
        for src in intake["opinion_sources"]:
            lines.append("| %s | 第%d张表 | 第%d行 | %d |" % (
                src["file"], src["table"] + 1, src["header_row"] + 1,
                src["items"]))
    else:
        lines.append("未识别到验收意见跟踪表或问题跟踪报表。")
    lines.append("")
    lines.append("## 三、识别到的被验收文档")
    lines.append("")
    if intake["target_docs"]:
        lines.append("| 编号 | 文件 | 版本 | 版本来源 | 修订记录表 |")
        lines.append("|---|---|---|---|---|")
        for doc in intake["target_docs"]:
            rev = doc.get("revision_table")
            rev_text = "第%d张表" % (rev["table"] + 1) if rev else "未找到"
            lines.append("| %s | %s | %s | %s | %s |" % (
                doc["id"], doc["name"], doc["version"] or "未识别",
                doc["version_source"] or "—", rev_text))
    else:
        lines.append("未识别到被验收文档。")
    lines.append("")
    if intake["warnings"]:
        lines.append("## 四、提示")
        lines.append("")
        for warn in intake["warnings"]:
            lines.append("- %s" % warn)
        lines.append("")
    if intake["blocked"]:
        lines.append("## 五、阻断")
        lines.append("")
        lines.append("**%s**" % intake["block_reason"])
        lines.append("")
    return "\n".join(lines)


def main():
    ensure_utf8()
    parser = argparse.ArgumentParser()
    parser.add_argument("--inputs", required=True, help="资料目录或单个文件")
    parser.add_argument("--out", default="output")
    parser.add_argument("--project", default="")
    parser.add_argument("--review-name", default="")
    parser.add_argument("--review-type", default="")
    parser.add_argument("--round", default="")
    args = parser.parse_args()

    paths = []
    if os.path.isdir(args.inputs):
        for name in sorted(os.listdir(args.inputs)):
            full = os.path.join(args.inputs, name)
            if os.path.isfile(full) and os.path.splitext(name)[1].lower() in SUPPORTED:
                paths.append(full)
    else:
        paths = [args.inputs]

    files, warnings = [], []
    for path in paths:
        ext = os.path.splitext(path)[1].lower()
        try:
            if ext == ".docx":
                info = scan_docx(path)
            elif ext in (".xlsx", ".xlsm"):
                info = scan_xlsx(path)
            elif ext == ".pdf":
                info = scan_pdf(path)
            else:
                info = scan_text(path)
        except Exception as exc:
            info = {"kind": ext.lstrip("."), "readable": False,
                    "paragraphs": 0, "tables": 0, "revision_table": None,
                    "opinion_tables": [], "version": "",
                    "version_source": "", "error": "%s: %s" % (type(exc).__name__, exc)}
        info["name"] = os.path.basename(path)
        info["path"] = os.path.abspath(path)
        files.append(info)
        if not info.get("readable"):
            warnings.append("《%s》无法解析出文字，若是扫描件请提供可复制文字的版本。" % info["name"])
        if "答复" in os.path.splitext(info["name"])[0]:
            warnings.append("《%s》文件名含「答复」，按内容判断是否需重新归零。" % info["name"])

    # 带修订记录表的 docx 是被整改验收文档；它正文里可能本来就有「专家意见」等表格，
    # 不能因此把整份目标文档误判为意见源，也不能把它内部表格抽成外部验收意见。
    target_docx = [
        f for f in files
        if f["kind"] == "docx" and f["readable"] and f.get("revision_table")
    ]
    target_paths = {f["path"] for f in target_docx}
    opinion_files = [
        f for f in files
        if f["opinion_tables"] and f["path"] not in target_paths
    ]
    docx_candidates = [
        f for f in files
        if f["kind"] == "docx" and f["readable"]
        and (not f["opinion_tables"] or f["path"] in target_paths)
    ]
    with_revision = [f for f in docx_candidates if f.get("revision_table")]
    target_files = with_revision if with_revision else docx_candidates
    if with_revision and len(docx_candidates) > len(with_revision):
        ignored = "\u3001".join(f["name"] for f in docx_candidates if not f.get("revision_table"))
        warnings.append("\u4ee5\u4e0b docx \u6ca1\u6709\u4fee\u8ba2\u8bb0\u5f55\u8868\uff0c\u6309\u53c2\u8003\u6587\u4ef6\u5904\u7406\uff1a" + ignored + "\u3002")


    opinion_sources, draft_items = [], []
    for doc in opinion_files:
        count = 0
        for table in doc["opinion_tables"]:
            items = extract_items([table], doc["name"])
            count += len(items)
            draft_items.extend(items)
            opinion_sources.append({
                "file": doc["name"],
                "table": table["table"],
                "header_row": table["header_row"],
                "header": table["header"],
                "items": len(items),
            })
        if count == 0:
            warnings.append("《%s》命中了意见表结构但没读到有效行，请核对表头与内容列。" % doc["name"])

    targets = []
    for idx, doc in enumerate(target_files, 1):
        targets.append({
            "id": "D%d" % idx,
            "name": doc["name"],
            "path": doc["path"],
            "version": doc["version"],
            "version_source": doc["version_source"],
            "revision_table": doc["revision_table"],
            "new_version": "",
            "need_change": True,
            "new_path": "",
            "changed": False,
        })

    blocked, reason = False, ""
    if not opinion_sources:
        blocked, reason = True, "未识别到验收意见跟踪表或问题跟踪报表。请上传含意见清单/跟踪表的文件（会议纪要中带跟踪表亦可）。"
    elif not targets:
        blocked, reason = True, "未识别到被验收文档。请上传需要整改的 .docx 文档。"
    else:
        missing = [t["name"] for t in targets if not t["revision_table"]]
        if missing:
            blocked, reason = True, "以下文档未找到修订记录表，无法确定权威版本、无法回填修订记录：%s。" % "、".join(missing)
        else:
            nover = [t["name"] for t in targets if not t["version"]]
            if nover:
                warnings.append("以下文档未识别出版本号，需人工指定新版本：%s。" % "、".join(nover))

    if len(opinion_sources) > 1:
        warnings.append("识别到 %d 处意见表，请确认是否属于同一次验收。" % len(opinion_sources))

    intake = {
        "generated": datetime.datetime.now().strftime("%Y-%m-%d %H:%M:%S"),
        "task": {
            "project": args.project,
            "review_name": args.review_name,
            "review_type": args.review_type,
            "round": args.round,
        },
        "files": [{k: v for k, v in f.items() if k != "opinion_tables"} for f in files],
        "opinion_sources": opinion_sources,
        "target_docs": targets,
        "checklist": [],
        "blocked": blocked,
        "block_reason": reason,
        "warnings": warnings,
    }
    intake["checklist"] = build_checklist(intake["task"], files, opinion_sources, targets, reason)

    meta = {}
    for item in files:
        for key, value in (item.get("review_meta") or {}).items():
            if value:
                meta.setdefault(key, value)

    ledger = {
        "schema_version": "1.0",
        "review": {
            "project": args.project,
            "name": args.review_name,
            "type": args.review_type,
            "round": args.round,
            "time": meta.get("time", ""),
            "place": meta.get("place", ""),
            "host": meta.get("host", ""),
            "attendees": meta.get("attendees", ""),
            "object": "、".join(t["name"] for t in targets),
            "baseline": "、".join("%s %s" % (t["name"], t["version"]) for t in targets),
            "conclusion": meta.get("conclusion", ""),
            "company": "",
        },
        "target_docs": targets,
        "items": draft_items,
        "confirmation": {"confirmed": False, "date": "", "note": ""},
        "report": {
            "pending_version": "V0.1",
            "final_version": "V1.0",
            "date": datetime.date.today().isoformat(),
        },
        "attachments": [f["name"] for f in files],
    }

    os.makedirs(args.out, exist_ok=True)
    save_json(os.path.join(args.out, "intake.json"), intake)
    save_json(os.path.join(args.out, "ledger.json"), ledger)
    with open(os.path.join(args.out, "intake.md"), "w", encoding="utf-8") as fh:
        fh.write(render_markdown(intake))

    print("意见条目：%d 条；被验收文档：%d 份" % (len(draft_items), len(targets)))
    if blocked:
        print("阻断：%s" % reason, file=sys.stderr)
        sys.exit(2)
    if not draft_items:
        print("意见表未读到有效行，请核对表头。", file=sys.stderr)
        sys.exit(3)
    print("核对表：%s" % os.path.join(args.out, "intake.md"))


if __name__ == "__main__":
    main()
