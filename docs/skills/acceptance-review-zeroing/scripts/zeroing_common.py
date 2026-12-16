#!/usr/bin/env python3
"""验收意见归零 · 公共工具。

被 scan_intake.py / revise_docx.py / revision_record.py /
verify_consistency.py 复用，不单独执行。
"""

import json
import os
import re
import sys

from docx.oxml.ns import qn
from docx.table import Table
from docx.text.paragraph import Paragraph


# ---------------------------------------------------------------- 基础 I/O

def ensure_utf8():
    for stream in (sys.stdout, sys.stderr):
        try:
            stream.reconfigure(encoding="utf-8")
        except Exception:
            pass


def load_json(path, default=None):
    if not os.path.exists(path):
        return default
    with open(path, encoding="utf-8") as fh:
        return json.load(fh)


def save_json(path, data):
    parent = os.path.dirname(os.path.abspath(path))
    if parent:
        os.makedirs(parent, exist_ok=True)
    with open(path, "w", encoding="utf-8") as fh:
        json.dump(data, fh, ensure_ascii=False, indent=2)


# ---------------------------------------------------------------- 文本匹配

def norm(text):
    """去空白并转小写，用于表头/关键词匹配。"""
    return re.sub(r"\s+", "", str(text or "")).lower()


def find_col(header_cells, keys):
    """按关键词优先级找列索引。

    先在整行里找完全相等的列，再找包含关系的列；
    外层循环走 keys，保证「意见内容」优先于「意见」。
    """
    cells = [str(c or "").strip() for c in header_cells]
    norms = [norm(c) for c in cells]
    for key in keys:
        target = norm(key)
        for idx, cell in enumerate(norms):
            if cell and cell == target:
                return idx
    for key in keys:
        target = norm(key)
        if not target:
            continue
        for idx, cell in enumerate(norms):
            if cell and target in cell:
                return idx
    return None


def header_hits(header_cells, keys):
    """命中几个关键词（去重后计数）。"""
    text = " ".join(norm(c) for c in header_cells)
    hits = 0
    for key in keys:
        if norm(key) and norm(key) in text:
            hits += 1
    return hits


# ---------------------------------------------------------------- docx 结构

def iter_block_items(doc):
    """按正文顺序产出 Paragraph / Table。"""
    body = doc.element.body
    for child in body.iterchildren():
        if child.tag == qn("w:p"):
            yield Paragraph(child, doc)
        elif child.tag == qn("w:tbl"):
            yield Table(child, doc)


# 编号标题兜底：很多军用/工程文档用 Normal 样式 + 手动编号（如「3.2.9 性能需求」），
# 既无 Heading 样式也无大纲级别。匹配「编号 + 空格 + 标题」，按编号段数定级别。
NUM_HEADING_RE = re.compile(r"^(\d+(?:\.\d+){0,4})\s+(\S.*)$")


def heading_level(par):
    """识别标题级别：样式名 Heading N / 标题 N → 段落大纲级别 → 编号标题兜底。"""
    name = (par.style.name or "").strip()
    match = re.match(r"(?i)^(?:heading|标题)\s*([1-9])$", name)
    if match:
        return int(match.group(1))
    p_pr = par._p.pPr
    if p_pr is not None:
        lvl = p_pr.find(qn("w:outlineLvl"))
        if lvl is not None:
            try:
                return int(lvl.get(qn("w:val"))) + 1
            except (TypeError, ValueError):
                pass
    text = (par.text or "").strip()
    if not text or "\t" in text:  # 排除目录条目
        return 0
    m = NUM_HEADING_RE.match(text)
    if m and len(text) <= 40 and not re.search(r"[。，；,.]\s*$", text):
        depth = m.group(1).count(".") + 1
        if depth <= 4:
            return depth
    return 0


def is_toc_paragraph(par):
    """目录条目：TOC 样式，或带制表符并以页码结尾。"""
    style = (par.style.name or "").strip().lower()
    if style.startswith("toc"):
        return True
    text = par.text or ""
    return "\t" in text and re.search(r"\t\s*\d+\s*$", text) is not None


def section_snapshot(doc):
    """把正文按「最近一级标题」聚合成 {章节键: 文本}。

    用于修改前后的越界比对；章节键取标题原文，
    同名标题按出现次序追加 #2、#3。
    """
    snapshot = {}
    seen = {}
    cur = "（文档开头）"
    snapshot[cur] = ""

    def make_key(text):
        base = (text or "").strip() or "（无标题）"
        seen[base] = seen.get(base, 0) + 1
        return base if seen[base] == 1 else "%s#%d" % (base, seen[base])

    for block in iter_block_items(doc):
        if isinstance(block, Paragraph):
            if heading_level(block) > 0:
                cur = make_key(block.text)
                snapshot[cur] = block.text + "\n"
                continue
            snapshot[cur] = snapshot.get(cur, "") + block.text + "\n"
        else:
            rows = []
            for row in block.rows:
                rows.append("\t".join(c.text.strip() for c in row.cells))
            snapshot[cur] = snapshot.get(cur, "") + "\n".join(rows) + "\n"
    return snapshot


def set_paragraph_text(par, text):
    """保留首个 run 的格式，替换整段文字。"""
    if par.runs:
        par.runs[0].text = text
        for run in par.runs[1:]:
            run.text = ""
    else:
        par.add_run(text)


# ---------------------------------------------------------------- 表格识别

REVISION_KEYS = ["版本", "修订", "更改", "修改", "日期", "章节", "修订人",
                 "修改人", "更改人", "依据", "内容"]
REVISION_STRONG = ["版本", "修订", "更改", "修改依据", "修订人", "更改人"]

OPINION_NUMBER_KEYS = ["意见编号", "问题编号", "序号", "编号", "no", "id"]
OPINION_CONTENT_KEYS = ["意见内容", "验收意见", "问题描述", "审查意见",
                        "整改要求", "验收问题", "意见", "问题"]
OPINION_EXTRA_KEYS = ["提出人", "提出单位", "验收人", "责任人", "责任部门",
                      "状态", "答复", "整改措施", "验证"]


def cell_hits_keyword(cells, keywords, max_len=12):
    """逐单元格判断是否有「短表头词」命中关键词。

    只用短单元格（<=max_len）匹配，避免长数据句子里偶然出现「问题/答复」
    等字样被误判为表头（如「问题清单答复 Q-01」）。
    """
    for cell in cells:
        text = (cell or "").strip()
        if not text or len(text) > max_len:
            continue
        for kw in keywords:
            if kw in text:
                return True
    return False


def detect_revision_table(doc, max_scan_rows=40):
    """返回 (表索引, 表头行索引, 表头单元格) 或 None。

    同一张表可能有跨行合并的表头，取命中最高的一行。
    """
    best = None
    for t_idx, table in enumerate(doc.tables):
        for r_idx in range(min(max_scan_rows, len(table.rows))):
            cells = [c.text.strip() for c in table.rows[r_idx].cells]
            joined = " ".join(cells)
            if "版本" not in joined:
                continue
            strong = sum(1 for k in REVISION_STRONG if k in joined)
            total = header_hits(cells, REVISION_KEYS)
            if strong >= 1 and total >= 3:
                score = total + strong
                if best is None or score > best[0]:
                    best = (score, t_idx, r_idx, cells)
    if best is None:
        return None
    return best[1], best[2], best[3]


def detect_opinion_tables(doc, max_scan_rows=40):
    """返回 [{table, header_row, header, score}]，按命中强度排序。

    扫描前 max_scan_rows 行（会议纪要类大表的跟踪表表头常嵌在中部），
    用单元格级短词匹配判定表头行，避免长数据句误判。
    """
    found = []
    for t_idx, table in enumerate(doc.tables):
        best = None
        for r_idx in range(min(max_scan_rows, len(table.rows))):
            cells = [c.text.strip() for c in table.rows[r_idx].cells]
            has_number = cell_hits_keyword(cells, ["序号", "编号", "No", "NO"])
            has_content = cell_hits_keyword(cells, OPINION_CONTENT_KEYS)
            if not has_content:
                continue
            extra = sum(1 for k in OPINION_EXTRA_KEYS
                        if cell_hits_keyword(cells, [k]))
            if not (has_number or extra >= 1):
                continue
            score = extra + (2 if has_number else 0) + 2
            if best is None or score > best["score"]:
                best = {"table": t_idx, "header_row": r_idx,
                        "header": cells, "score": score}
        if best:
            found.append(best)
    found.sort(key=lambda x: x["score"], reverse=True)
    return found


# ---------------------------------------------------------------- 版本号

SEMVER_RE = re.compile(r"^[Vv]?(\d+)\.(\d+)$")
MAJOR_RE = re.compile(r"^[Vv]?(\d+)$")
LETTER_RE = re.compile(r"^([A-Za-z]{1,2})\s*版$|^([A-Za-z]{1,2})$")
DATE_RE = re.compile(r"^(\d{4})[-./年](\d{1,2})[-./月](\d{1,2})日?$")
DATE_REV_RE = re.compile(r"^(.*?)[-_ ]?修订\s*(\d+)$")


def bump_version(text):
    """按约定递增版本号，返回 (新版本, 类型)。无法识别时抛 ValueError。"""
    raw = str(text or "").strip()
    if not raw:
        raise ValueError("版本号为空，无法递增")

    match = DATE_REV_RE.match(raw)
    if match:
        return "%s-修订%d" % (match.group(1), int(match.group(2)) + 1), "日期型"

    if DATE_RE.match(raw):
        return "%s-修订1" % raw, "日期型"

    match = SEMVER_RE.match(raw)
    if match:
        return "V%s.%d" % (match.group(1), int(match.group(2)) + 1), "语义版本"

    match = LETTER_RE.match(raw)
    if match:
        letters = (match.group(1) or match.group(2)).upper()
        return _next_letters(letters) + "版", "字母版"

    match = MAJOR_RE.match(raw)
    if match:
        return "%s.1" % match.group(1), "语义版本"

    raise ValueError("无法识别的版本号「%s」，请人工指定新版本" % raw)


def _next_letters(letters):
    """A→B、Z→AA、AZ→BA。"""
    chars = list(letters)
    idx = len(chars) - 1
    while idx >= 0:
        if chars[idx] != "Z":
            chars[idx] = chr(ord(chars[idx]) + 1)
            return "".join(chars)
        chars[idx] = "A"
        idx -= 1
    return "A" + "".join(chars)


def pick_version_from_table(table, header_row):
    """从修订记录表取最后一条非空版本号（权威来源）。"""
    header = [c.text.strip() for c in table.rows[header_row].cells]
    col = find_col(header, ["版本", "版本号", "版次"])
    if col is None:
        return ""
    value = ""
    for row in table.rows[header_row + 1:]:
        cells = [c.text.strip() for c in row.cells]
        if col < len(cells) and cells[col]:
            value = cells[col]
    return value


def version_from_text(text, allow_filename=True):
    """从封面文字或文件名兜底提取版本号。"""
    patterns = [
        r"版\s*本\s*[号：:\s]*([Vv]?\d+(?:\.\d+)?|[A-Za-z]{1,2}\s*版)",
        r"版\s*次\s*[：:\s]*([Vv]?\d+(?:\.\d+)?|[A-Za-z]{1,2}\s*版)",
        r"\b([Vv]\d+(?:\.\d+)?)\b",
        r"([A-Za-z]{1,2}\s*版)",
    ]
    for pattern in patterns:
        match = re.search(pattern, text or "")
        if match:
            return match.group(1).replace(" ", "")
    return ""
