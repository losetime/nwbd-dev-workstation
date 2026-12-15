#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
check-structure.py

职责：把项目最终的章节清单（structure-checklist-final.md）与已生成的正式稿逐节比对，
     输出缺节、多节、跳号、层级不符、标题不一致五类差异，替代人工逐条核对。
     清单外的标题若挂在任一清单章节之下，视为按模板 format 指引展开的合法子节，不计为多节。

输入：{项目目录}/structure-checklist-final.md
      {项目目录}/overall-technical-proposal.md（可用 --document 指定其他文件名）
输出：标准输出差异报告；退出码 0 表示结构一致，1 表示存在缺节/多节/跳号/层级不符。

用法：python check-structure.py --project generated-projects/xxx
"""

import argparse
import re
import sys
from pathlib import Path

HEADING_RE = re.compile(r'^(#{2,4})\s+(\d+(?:\.\d+)*)\s+(.*?)\s*$')
CELL_NO_RE = re.compile(r'^(\d+(?:\.\d+)*)$')


def parse_final(checklist_path: Path) -> list[dict]:
    """解析最终清单表格，返回保留章节的编号、层级、标题、状态。"""
    rows = []
    in_table = False
    with open(checklist_path, encoding='utf-8') as f:
        for line in f:
            stripped = line.strip()
            if not stripped.startswith('|'):
                in_table = False
                continue
            cells = [c.strip() for c in stripped.strip('|').split('|')]
            if len(cells) < 5:
                continue
            new_no = cells[1].replace('*', '').strip()
            if not CELL_NO_RE.match(new_no):
                # 表头与分隔行（"新章节号" / "----------"）在此被跳过
                in_table = True
                continue
            in_table = True
            rows.append({
                'no': new_no,
                'level': cells[2].strip(),
                'title': cells[3].strip(),
                'status': cells[4].replace('*', '').strip(),
                'title_replace': cells[5].strip() if len(cells) > 5 else '',
            })
    return rows


def parse_document(doc_path: Path) -> list[dict]:
    """解析正式稿中的编号标题，跳过代码块内内容。"""
    rows = []
    in_fence = False
    with open(doc_path, encoding='utf-8') as f:
        for line in f:
            stripped = line.strip()
            if stripped.startswith('```'):
                in_fence = not in_fence
                continue
            if in_fence:
                continue
            m = HEADING_RE.match(stripped)
            if not m:
                continue
            rows.append({
                'no': m.group(2),
                'level': m.group(1),
                'title': m.group(3).strip(),
            })
    return rows


def parent_of(no: str) -> str:
    return no.rsplit('.', 1)[0] if '.' in no else ''


def normalize_title(text: str) -> str:
    """归一化标题：去占位符方括号、去结尾条件备注、统一全角括号与逗号。"""
    table = str.maketrans({
        '（': '(', '）': ')', '，': ',', '、': ',', '：': ':',
    })
    text = text.translate(table)
    text = re.sub(r'\[([^\]]*)\]', r'\1', text)      # [业务对象] 类占位符按其中的实际称谓计
    text = re.sub(r'\([^()]*\)\s*$', '', text)       # 去结尾条件备注，如 (无对接时整节删除)
    return re.sub(r'\s+', '', text)


def has_listed_ancestor(no: str, listed: set[str]) -> bool:
    """判断某编号是否挂在清单内任一章节之下（允许的定稿展开）。"""
    current = parent_of(no)
    while current:
        if current in listed:
            return True
        current = parent_of(current)
    return False


def check_siblings(numbers: list[str]) -> list[str]:
    """检查同一父节点下的直接子节编号是否从 1 起连续。"""
    groups = {}
    for no in numbers:
        groups.setdefault(parent_of(no), []).append(no)
    problems = []
    for parent, children in groups.items():
        seq = []
        for no in children:
            tail = no.rsplit('.', 1)[-1]
            if tail.isdigit():
                seq.append((int(tail), no))
        if len(seq) < 2:
            continue
        seq.sort()
        expect = 1
        for idx, no in seq:
            if idx != expect:
                label = parent or '顶级'
                problems.append(f'[跳号] {label} 下子节编号不连续，期望 {expect} 实际 {idx}（{no}）')
                break
            expect += 1
    return problems


def main() -> int:
    script_dir = Path(__file__).resolve().parent
    repo_root = script_dir.parents[3]

    parser = argparse.ArgumentParser(
        description='比对最终章节清单与正式稿结构，输出缺节、多节、跳号与标题差异。'
    )
    parser.add_argument('--project', help='项目目录，如 generated-projects/xxx')
    parser.add_argument('--document', default='overall-technical-proposal.md',
                        help='正式稿文件名，默认 overall-technical-proposal.md')
    parser.add_argument('--strict-title', action='store_true',
                        help='标题文字不一致也计为失败（默认仅告警）')
    args = parser.parse_args()

    if not args.project:
        print('错误：缺少 --project 参数（项目目录）。')
        return 1

    p = Path(args.project)
    project_dir = (p if p.is_absolute() else repo_root / p).resolve()
    checklist_path = project_dir / 'structure-checklist-final.md'
    doc_path = project_dir / args.document

    if not checklist_path.exists():
        print(f'错误：找不到最终清单：{checklist_path}')
        return 1
    if not doc_path.exists():
        print(f'错误：找不到正式稿：{doc_path}')
        return 1

    checklist = parse_final(checklist_path)
    document = parse_document(doc_path)
    if not checklist:
        print('错误：最终清单中没有解析到任何章节行。')
        return 1

    expected = {r['no']: r for r in checklist}
    actual = {r['no']: r for r in document}
    listed = set(expected)

    missing = [r for no, r in expected.items() if no not in actual]
    # 定稿时按模板 format 列的指引展开出的子节（挂任清单章节之下）属允许范围，不计为多节
    extra = [
        r for no, r in actual.items()
        if no not in expected and not has_listed_ancestor(no, listed)
    ]
    skip_problems = check_siblings(list(actual.keys()))

    level_diffs = []
    title_diffs = []
    for no, exp in expected.items():
        act = actual.get(no)
        if not act:
            continue
        if exp['level'] and act['level'] and exp['level'] != act['level']:
            level_diffs.append((no, exp['level'], act['level']))
        if exp['title'] and act['title'] and not exp.get('title_replace') \
                and normalize_title(exp['title']) != normalize_title(act['title']):
            title_diffs.append((no, exp['title'], act['title']))

    print(f'最终清单章节数：{len(expected)}')
    print(f'正式稿编号标题数：{len(actual)}')
    print('')

    for r in missing:
        print(f"[缺节] {r['no']} {r['title']}（状态 {r['status']}，正式稿未出现）")
    for r in extra:
        print(f"[多节] {r['no']} {r['title']}（正式稿有，清单外新增且无清单内父节）")
    for msg in skip_problems:
        print(msg)
    for no, exp_level, act_level in level_diffs:
        print(f'[层级不同] {no} 清单={exp_level} 正文={act_level}')
    for no, exp_title, act_title in title_diffs:
        print(f'[标题不同] {no} 清单="{exp_title}" 正文="{act_title}"')

    if not (missing or extra or skip_problems or level_diffs or title_diffs):
        print('结构一致：章节编号、数量与层级均与最终清单匹配。')
        return 0

    print('')
    if missing or extra or skip_problems or level_diffs:
        print(
            f'结论：存在结构差异（缺节 {len(missing)}、多节 {len(extra)}、'
            f'跳号 {len(skip_problems)}、层级不同 {len(level_diffs)}），需修正。'
        )
        return 1
    print(f'结论：仅存在标题文字差异（{len(title_diffs)} 处），编号结构一致。')
    return 1 if args.strict_title else 0


if __name__ == '__main__':
    sys.exit(main())
