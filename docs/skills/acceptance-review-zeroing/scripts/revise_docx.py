#!/usr/bin/env python3
"""验收意见归零 · 第 4 步：按台账对文档做定点修改。

约束：
  1. 只改白名单章节（edits 里的 section / anchor），改完做越界比对，
     白名单外出现任何变化即回退，不写输出文件；
  2. 原文件只读，输出必须是另一个文件；
  3. 未改成功的条目不静默丢弃，写入日志由调用方标「未关闭」；
  4. 支持断点续跑：同一输入哈希 + 输出已存在即跳过。

edits.json 是数组，支持：

  {"op":"replace_text","find":"原文","replace":"新文","all":false,"section":"3.2.5 在线考试"}
  {"op":"replace_paragraph","anchor":"3.2.5 在线考试","text":"新的整段"}
  {"op":"insert_after","anchor":"3.2.5 在线考试","text":"新增段落\\n第二段"}
  {"op":"append_section","anchor":"3.2.5 在线考试","title":"3.2.6 异常处理",
   "body":["第一段","第二段"]}
  {"op":"set_cell","table":3,"row":2,"col":1,"text":"新值"}
  {"op":"append_table_row","table":3,"cells":["A","B","C"]}
  {"op":"add_column","table":3,"header":"接口标识","values":["接口标识","V1","V2"]}

每条可带 "item":"R-03"，日志按意见编号回溯。

用法：
    python revise_docx.py --input a.docx --output b.docx --edits edits.json \
        [--state output/.state.json] [--dry-run]

退出码：0 全部成功；3 越界（未写文件）；4 有跳过条目（已写文件）；
        5 无法识别的版本/参数；2 输出与输入相同。
"""

import argparse
import copy
import hashlib
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from docx import Document
from docx.oxml import OxmlElement
from docx.oxml.ns import qn
from docx.text.paragraph import Paragraph

from zeroing_common import (
    ensure_utf8,
    heading_level,
    is_toc_paragraph,
    iter_block_items,
    load_json,
    save_json,
    section_snapshot,
    set_paragraph_text,
)


def sha256(path):
    digest = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(65536), b""):
            digest.update(chunk)
    return digest.hexdigest()


def iter_paragraphs_scoped(doc):
    """按正文顺序产出 (段落, 所在章节标题)。

    章节在遍历中顺推得到，避免用 id(元素) 做键——
    lxml 代理对象的 id 不稳定。
    """
    cur = "（文档开头）"
    for block in iter_block_items(doc):
        if isinstance(block, Paragraph):
            if is_toc_paragraph(block):
                continue
            if heading_level(block) > 0:
                cur = block.text.strip() or "（无标题）"
            yield block, cur
        else:
            for row in block.rows:
                for cell in row.cells:
                    for par in cell.paragraphs:
                        yield par, cur


def find_paragraph(doc, anchor):
    if not anchor:
        return None
    for par in doc.paragraphs:
        if is_toc_paragraph(par):
            continue
        if anchor in par.text:
            return par
    return None


def replace_text_in(par, find, replace, replace_all):
    text = par.text
    if find not in text:
        return 0, 0
    hits = text.count(find)
    count = hits if replace_all else 1
    new_text = text.replace(find, replace) if replace_all else text.replace(find, replace, 1)
    set_paragraph_text(par, new_text)
    return count, hits


def clone_element(src_par, text):
    """复制段落格式，返回未挂载的新 <w:p> 元素。"""
    element = copy.deepcopy(src_par._p)
    par = Paragraph(element, src_par._parent)
    for run in list(par.runs)[1:]:
        run._r.getparent().remove(run._r)
    if par.runs:
        par.runs[0].text = text
    else:
        par.add_run(text)
    return element


def insert_elements(doc, ref_par, elements):
    body = doc.element.body
    if ref_par is not None:
        for element in elements:
            ref_par._p.addprevious(element)
        return
    sect_pr = body.find(qn("w:sectPr"))
    for element in elements:
        if sect_pr is not None:
            sect_pr.addprevious(element)
        else:
            body.append(element)


def section_end_ref(doc, anchor_par, level):
    """锚点章节的结尾：下一个同级或更高级标题。"""
    seen_anchor = False
    for par in doc.paragraphs:
        if par._p is anchor_par._p:
            seen_anchor = True
            continue
        if not seen_anchor:
            continue
        lvl = heading_level(par)
        if 0 < lvl <= level:
            return par
    return None


def body_template(doc, anchor_par, level):
    """锚点章节内的正文段落，用作新正文的格式模板。"""
    seen_anchor = False
    for par in doc.paragraphs:
        if par._p is anchor_par._p:
            seen_anchor = True
            continue
        if not seen_anchor:
            continue
        lvl = heading_level(par)
        if 0 < lvl <= level:
            return None
        if par.text.strip():
            return par
    return None


def apply_edit(doc, edit):
    op = edit.get("op", "")

    if op == "replace_text":
        find = edit.get("find", "")
        if not find:
            return False, "find 为空"
        scope = edit.get("section", "")
        total, max_hits = 0, 0
        for par, section in iter_paragraphs_scoped(doc):
            if scope and scope not in section:
                continue
            count, hits = replace_text_in(par, find, edit.get("replace", ""),
                                          bool(edit.get("all")))
            total += count
            max_hits = max(max_hits, hits)
            if count and not edit.get("all"):
                break
        if total == 0:
            return False, "未找到待替换文字"
        detail = "替换 %d 处" % total
        if not edit.get("all") and max_hits > 1:
            detail += "（该段命中 %d 处，只替换首处）" % max_hits
        return True, detail

    if op == "replace_paragraph":
        par = find_paragraph(doc, edit.get("anchor", ""))
        if par is None:
            return False, "未找到锚点段落"
        if heading_level(par) > 0:
            return False, "锚点是标题，禁止整段替换"
        set_paragraph_text(par, edit.get("text", ""))
        return True, "整段替换"

    if op == "insert_after":
        par = find_paragraph(doc, edit.get("anchor", ""))
        if par is None:
            return False, "未找到锚点段落"
        current = par
        for line in str(edit.get("text", "")).split("\n"):
            element = clone_element(current, line)
            current._p.addnext(element)
            current = Paragraph(element, current._parent)
        return True, "插入 %d 段" % len(str(edit.get("text", "")).split("\n"))

    if op == "append_section":
        par = find_paragraph(doc, edit.get("anchor", ""))
        if par is None:
            return False, "未找到锚点段落"
        level = heading_level(par)
        if level == 0:
            return False, "锚点不是标题，无法确定章节层级"
        title = str(edit.get("title", "")).strip()
        if not title:
            return False, "title 为空"
        body = edit.get("body") or []
        if isinstance(body, str):
            body = body.split("\n")
        ref = section_end_ref(doc, par, level)
        template = body_template(doc, par, level)
        scratch = None
        if template is None:
            scratch = doc.add_paragraph("")
            scratch.style = doc.styles["Normal"]
            template = scratch
        elements = [clone_element(par, title)]
        for line in body:
            elements.append(clone_element(template, str(line)))
        insert_elements(doc, ref, elements)
        if scratch is not None:
            scratch._p.getparent().remove(scratch._p)
        return True, "新增章节「%s」，%d 段" % (title, len(body))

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
            set_paragraph_text(cell.paragraphs[0],
                               str(cells[i]) if i < len(cells) else "")
        return True, "追加表格行 %d" % len(cells)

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
        set_paragraph_text(table.rows[r].cells[c].paragraphs[0],
                           str(edit.get("text", "")))
        return True, "修改单元格"

    if op == "add_column":
        tables = doc.tables
        idx = int(edit.get("table", -1))
        if idx < 0 or idx >= len(tables):
            return False, "表格序号越界"
        table = tables[idx]
        values = edit.get("values") or []
        if isinstance(values, str):
            values = [values]
        tbl = table._tbl
        grid = tbl.find(qn("w:tblGrid"))
        if grid is None:
            return False, "表格无 tblGrid"
        grid_cols = grid.findall(qn("w:gridCol"))
        if not grid_cols:
            return False, "表格无 gridCol"
        # 列定义：复制最后一列的宽度
        grid.append(copy.deepcopy(grid_cols[-1]))
        # 每行末尾追加一个单元格（复制末格属性，清空内容后填值）
        filled = 0
        for ri, tr in enumerate(tbl.findall(qn("w:tr"))):
            tcs = tr.findall(qn("w:tc"))
            if not tcs:
                continue
            new_tc = copy.deepcopy(tcs[-1])
            for p in new_tc.findall(qn("w:p")):
                new_tc.remove(p)
            p = OxmlElement("w:p")
            r = OxmlElement("w:r")
            t = OxmlElement("w:t")
            t.set(qn("xml:space"), "preserve")
            t.text = str(values[ri]) if ri < len(values) else ""
            r.append(t)
            p.append(r)
            new_tc.append(p)
            tr.append(new_tc)
            filled += 1
        return True, "追加列，填充 %d 行" % filled

    return False, "未知操作 %s" % op


def whitelist_of(edits):
    allowed = []
    for edit in edits:
        for key in ("section", "anchor", "title"):
            value = str(edit.get(key, "") or "").strip()
            if value:
                allowed.append(value)
    return allowed


def allowed_key(key, whitelist):
    if key in ("（文档开头）", "（无标题）"):
        return any(w in ("（文档开头）", "（无标题）") or w in key for w in whitelist)
    for word in whitelist:
        if word and (word in key or key in word):
            return True
    return False


def diff_sections(before, after, whitelist):
    violations = []
    for key, text in after.items():
        if key not in before:
            if not allowed_key(key, whitelist):
                violations.append({"section": key, "type": "新增章节未在确认范围"})
        elif before[key] != text and not allowed_key(key, whitelist):
            violations.append({"section": key, "type": "内容变化超出确认范围"})
    for key in before:
        if key not in after and not allowed_key(key, whitelist):
            violations.append({"section": key, "type": "章节缺失"})
    return violations


def main():
    ensure_utf8()
    parser = argparse.ArgumentParser()
    parser.add_argument("--input", required=True)
    parser.add_argument("--output", required=True)
    parser.add_argument("--edits", required=True)
    parser.add_argument("--state", default="")
    parser.add_argument("--dry-run", action="store_true")
    args = parser.parse_args()

    if os.path.abspath(args.input) == os.path.abspath(args.output):
        print("输出不能覆盖原文档，请另指定输出路径。", file=sys.stderr)
        sys.exit(2)
    if not os.path.exists(args.input):
        print("输入文件不存在：%s" % args.input, file=sys.stderr)
        sys.exit(5)

    with open(args.edits, encoding="utf-8") as fh:
        edits = json.load(fh)
    if not isinstance(edits, list):
        print("edits.json 必须是数组", file=sys.stderr)
        sys.exit(5)

    source_hash = sha256(args.input)
    state = load_json(args.state, {"done": []}) if args.state else {"done": []}
    for record in state.get("done", []):
        if record.get("input") == os.path.abspath(args.input) \
                and record.get("input_hash") == source_hash \
                and os.path.exists(args.output):
            print("已处理过（输入哈希一致），跳过：%s" % args.output)
            sys.exit(0)

    doc = Document(args.input)
    before = section_snapshot(doc)

    applied, skipped = [], []
    for idx, edit in enumerate(edits, 1):
        try:
            ok, detail = apply_edit(doc, edit)
        except Exception as exc:
            ok, detail = False, "%s: %s" % (type(exc).__name__, exc)
        record = {"index": idx, "op": edit.get("op", ""),
                  "item": edit.get("item", ""), "detail": detail,
                  "section": edit.get("section") or edit.get("anchor") or edit.get("title", "")}
        (applied if ok else skipped).append(record)

    after = section_snapshot(doc)
    whitelist = whitelist_of(edits)
    violations = diff_sections(before, after, whitelist)

    log = {
        "input": os.path.abspath(args.input),
        "output": os.path.abspath(args.output),
        "applied": applied,
        "skipped": skipped,
        "violations": violations,
    }

    if violations:
        log_path = args.output + ".edits.json"
        save_json(log_path, log)
        print("越界修改 %d 处，未写出文件：" % len(violations), file=sys.stderr)
        for item in violations:
            print("  - %s：%s" % (item["section"], item["type"]), file=sys.stderr)
        sys.exit(3)

    if args.dry_run:
        print("试运行：可应用 %d 条，跳过 %d 条，无越界。" % (len(applied), len(skipped)))
        sys.exit(0)

    parent = os.path.dirname(os.path.abspath(args.output))
    if parent:
        os.makedirs(parent, exist_ok=True)
    doc.save(args.output)
    save_json(args.output + ".edits.json", log)

    if args.state:
        state.setdefault("done", []).append({
            "input": os.path.abspath(args.input),
            "input_hash": source_hash,
            "output": os.path.abspath(args.output),
            "output_hash": sha256(args.output),
        })
        save_json(args.state, state)

    print(json.dumps({"output": args.output, "applied": len(applied),
                      "skipped": len(skipped), "violations": 0},
                     ensure_ascii=False))
    if skipped:
        print("有 %d 条修改未应用，请查看 %s.edits.json" % (len(skipped), args.output),
              file=sys.stderr)
        sys.exit(4)


if __name__ == "__main__":
    main()
