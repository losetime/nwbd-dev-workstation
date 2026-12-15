#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
resequence-chapters.py

职责：读取人工审改后的 structure-checklist-confirmed.md，
     跳过划掉的章节，合并标注"合并"的章节，给剩余有效章节按连续编号重排。
     
输入：structure-checklist-confirmed.md（人工审改后的清单，格式同 raw.md）
输出：structure-checklist-final.md（已重编号的最终清单，是 AI 填充正文的唯一依据）

规则：
  - 顶级 ## 章节：跳过的不占位，剩余按 1, 2, 3... 连续编号
  - ### 子章节：在每个顶级章节内连续编号 5.1, 5.2, 5.3...
  - #### 以此类推
  - "合并"标记：两行合并后用"X.X+X.X"格式显示
  - "新增"标记（人审意见里含"新增"）：自动分配新章节号（不区分 NEW-）

本脚本不处理内容填充，只处理"跳过/合并/新增"后的章节重编号。
"""

import re
import sys
from pathlib import Path


def parse_confirmed(confirmed_path: Path) -> list[dict]:
    """解析人工审改后的清单表格。"""
    rows = []
    with open(confirmed_path, encoding='utf-8') as f:
        content = f.read()

    # 找表格：以表头行 `| 原章节号` 为起点，逐行解析到表格结束
    lines = content.split('\n')
    in_table = False
    for line in lines:
        stripped = line.strip()

        if stripped.startswith('| 原章节号'):
            in_table = True
            continue

        if not in_table:
            continue

        # 表格结束：空行或非表格行
        if not stripped.startswith('|'):
            in_table = False
            continue

        # 跳过分隔行 |------|------
        if set(stripped.replace('|', '').replace('-', '').replace(':', '').strip()) == set():
            continue

        cells = [c.strip() for c in stripped.split('|')]
        # split('|') 首尾会产生空串，去掉它们
        if cells and cells[0] == '':
            cells = cells[1:]
        if cells and cells[-1] == '':
            cells = cells[:-1]

        # 清单表有 9 列（raw.md）或 10 列（final.md），至少要 9 列
        if len(cells) < 9:
            continue

        # 层级列形如 ##、###、####
        level_str = cells[1]
        level = len(level_str) if level_str.startswith('#') else 3

        row = {
            'orig_no': cells[0],
            'level': level,
            'title': cells[2],
            'status_raw': cells[3],
            'title_replace': cells[4],
            'source': cells[5],
            'degrade': cells[6],
            'format': cells[7],
            'human_opinion': cells[8] if len(cells) > 8 else '',
            'final_opinion': cells[9] if len(cells) > 9 else '',
        }
        rows.append(row)

    return rows


def apply_human_ops(rows: list[dict]) -> list[dict]:
    """应用人工审改的操作：跳过、合并、新增。"""
    result = []
    skip_set = set()  # 记录要跳过的行索引
    merge_map = {}    # 记录要合并的行索引 -> 合并到哪一行

    for idx, row in enumerate(rows):
        opinion = (row.get('human_opinion') or row.get('final_opinion') or '').lower()
        if '跳过' in opinion or 'skip' in opinion:
            skip_set.add(idx)
            continue
        if '合并' in opinion:
            # 找目标行（通常是上一行或者某个明确的章节号）
            result.append({**row, '_merge_next': True})
            continue
        # 新增行（人工在中间加的）
        if '新增' in opinion or row['orig_no'] == '-':
            result.append({**row, '_is_new': True})
            continue
        result.append(row)

    # 合并处理：把标注了"合并"的下一行的标题并入当前行
    merged_result = []
    i = 0
    while i < len(result):
        row = result[i]
        if row.get('_merge_next') and i + 1 < len(result):
            next_row = result[i + 1]
            # 合并标题和章节号
            row['title'] = f"{row['title']} 与 {next_row['title']}（合并）"
            row['orig_no'] = f"{row['orig_no']}+{next_row['orig_no']}"
            merged_result.append(row)
            i += 2
            continue
        merged_result.append(row)
        i += 1

    return merged_result


def renumber(rows: list[dict]) -> list[dict]:
    """按连续编号重排章节号（方式 B：跳过时不占位，保持连续，且保留嵌套层级）。

    规则：
      - ## 顶级章节按 1,2,3... 连续编号
      - ### 子章节在所属顶级章内按 N.M 连续编号
      - #### 子子节在所属子章节内按 N.M.K 连续编号
      - 行顺序必须是文档原始顺序（parse_confirmed 已保证）
    """
    top_counter = 0
    sub_counter = 0
    subsub_counter = 0

    for row in rows:
        level = row.get('level', 3)
        if level == 2:
            top_counter += 1
            sub_counter = 0
            subsub_counter = 0
            row['new_no'] = str(top_counter)
        elif level == 3:
            sub_counter += 1
            subsub_counter = 0
            row['new_no'] = f"{top_counter}.{sub_counter}"
        else:
            subsub_counter += 1
            row['new_no'] = f"{top_counter}.{sub_counter}.{subsub_counter}"
        row['new_full'] = f"{'#' * level} {row['new_no']} {row['title']}"

    return rows


def write_final(rows: list[dict], output_path: Path) -> None:
    """写最终清单。"""
    lines = [
        '# 章节填充清单（最终清单）',
        '',
        '> 本清单由 resequence-chapters.py 从人工审改后的 confirmed.md 自动生成，',
        '> 按方式 B（跳过时不占位、保持连续编号）重排。',
        '> AI 填充正文时**只执行此清单**，清单外的章节一律不写。',
        '',
        '| 原章节号 | **新章节号** | 层级 | 标题 | 状态 | title-replace | source | degrade | format | 人审意见 |',
        '|----------|-------------|------|------|------|---------------|--------|---------|--------|----------|',
    ]
    for row in rows:
        lines.append(
            f"| {row.get('orig_no', '-')} "
            f"| **{row.get('new_no', '-')}** "
            f"| {'#' * row.get('level', 3)} "
            f"| {row['title']} "
            f"| {row.get('status_raw', '')} "
            f"| {row.get('title_replace', '')} "
            f"| {row.get('source', '')} "
            f"| {row.get('degrade', '')} "
            f"| {row.get('format', '')} "
            f"| {row.get('human_opinion', '') or row.get('final_opinion', '')} |"
        )

    lines.append('')
    lines.append('---')
    lines.append('')
    lines.append('## AI 填充规则')
    lines.append('')
    lines.append('1. 本清单是 AI 填充正文的唯一依据，清单外的章节一律不写。')
    lines.append('2. 章节号（"新章节号"列）用于正式稿和 16.1/16.2 追溯表。')
    lines.append('3. REQUIRED 章节不得跳过；CONDITION 章节是否保留取决于合同条件。')
    lines.append('4. degrade 列写明了"无合同指标时"的降级写法，遇到 REQUIRED 章节但资料中无直接素材时，**必须**按 degrade 列写，不得跳过。')
    lines.append('5. title-replace 列写明了标题替换规则，正式稿中章节标题须按合同实际交付物名称替换。')
    lines.append('')

    output_path.parent.mkdir(parents=True, exist_ok=True)
    with open(output_path, 'w', encoding='utf-8') as f:
        f.write('\n'.join(lines))


def main():
    import argparse

    script_dir = Path(__file__).resolve().parent
    skill_dir = script_dir.parent
    repo_root = skill_dir.parent.parent.parent

    parser = argparse.ArgumentParser(
        description='对项目目录下人工审改后的章节清单重编号，输出 structure-checklist-final.md。'
    )
    parser.add_argument('--project', help='项目目录，如 generated-projects/xxx')
    args = parser.parse_args()

    if not args.project:
        print('错误：缺少 --project 参数（清单所在项目目录）。')
        sys.exit(1)

    p = Path(args.project)
    project_dir = (p if p.is_absolute() else repo_root / p).resolve()
    if not project_dir.is_dir():
        print(f'错误：项目目录不存在：{project_dir}')
        sys.exit(1)

    confirmed_path = project_dir / 'structure-checklist-confirmed.md'
    if not confirmed_path.exists():
        print(f'错误：找不到 {confirmed_path}，请确认人工审改后的清单已放在项目目录。')
        sys.exit(1)

    print(f'读取人工审改清单：{confirmed_path}')

    rows = parse_confirmed(confirmed_path)
    print(f'解析到 {len(rows)} 行审改内容')

    rows = apply_human_ops(rows)
    print(f'应用人工操作后剩余 {len(rows)} 行有效章节')

    rows = renumber(rows)
    print(f'重编号完成')

    output_path = project_dir / 'structure-checklist-final.md'
    write_final(rows, output_path)
    print(f'最终清单已输出：{output_path}')


if __name__ == '__main__':
    main()
