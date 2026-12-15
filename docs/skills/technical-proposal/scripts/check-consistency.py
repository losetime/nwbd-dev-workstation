#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
check-consistency.py

职责：校验各版本三件套之间的结构一致性，防止版本漂移与内容丢失。检查项：
     1. 每个版本目录必须齐备 design-guide.md / filling-guide.md / template.md
     2. 每个 filling-guide.md 必须声明引用 _shared/writing-rules.md
     3. filling-guide.md 不得重复抄写 _shared 的共用纪律章节
     4. template.md 末尾自查清单必须 A~H 八个维度齐备
     5. filling-guide.md 末尾自查清单引用声明的条数须与 template.md 实际条数一致
     6. template.md 编号标题注释覆盖率必须非 0（标题下一行块注释，兼容旧版同行注释；format-contract.md 第 1 条）
     7. design-guide.md 必须含三层结构关键段（设计步骤/自检清单，format-contract.md 第 5 条）

输入：references 目录下的版本子目录
输出：标准输出问题报告；退出码 0 表示全部通过，1 表示存在问题。

用法：python check-consistency.py [--references <references 目录>]
"""

import argparse
import re
import sys
from pathlib import Path

REQUIRED_FILES = ('design-guide.md', 'filling-guide.md', 'template.md')
EXCLUDE_TOKENS = (' - 副本', '- 副本', '- sample', '- pre-fix', ' - 10', '- 1013', '- 1026', '- 2026')

LOCAL_FILLING_FILE = 'filling-guide.md'
LOCAL_TEMPLATE_FILE = 'template.md'

SHARED_REF_MARK = 'references/_shared/writing-rules.md'
SHARED_SECTION_HEAD = '## 共用写作纪律'

# 共用纪律的特征短语：出现在版本 filling-guide 中即视为重复抄写
SHARED_SIGNATURES = (
    '文档双重身份',
    '全局编写原则',
    '子节独立 5 元组',
    '子节编写强制规则',
    '全局防幻觉总则',
)

CHECKLIST_HEAD = '模板末尾自查清单引用'
DIMENSION_RE = re.compile(r'^([A-H])\.\s')
ITEM_RE = re.compile(r'^- ([A-H])\d')
DECLARED_COUNT_RE = re.compile(r'A~H\s*共\s*(\d+)\s*条')
# 编号标题（只匹配有章节号的标题，不匹配文档元信息/封面标题）
HEADING_RE = re.compile(r'^#{2,4}\s+\d+(?:\.\d+)*\s')
# 标题下一行块注释（新版）
NEXT_LINE_COMMENT_RE = re.compile(r'^\s*<!--\s*(.+?)\s*-->\s*$')
# 同行注释（旧版，兼容迁移过渡期）
INLINE_COMMENT_RE = re.compile(r'^#{2,4}\s+\d+(?:\.\d+)*\s.*<!--')
# design-guide 三层结构关键段标志（format-contract.md 第 5 条）
DESIGN_GUIDE_MARKERS = ('设计步骤', '自检清单')


def list_versions(references_dir: Path) -> list[Path]:
    """列出通过排除规则、且至少含一件套文件的目录（三件套缺失由检查项报告）。"""
    versions = []
    for p in sorted(references_dir.iterdir()):
        if not p.is_dir() or p.name.startswith(('_', '.')):
            continue
        if any(tok in p.name for tok in EXCLUDE_TOKENS):
            continue
        if not any((p / f).is_file() for f in REQUIRED_FILES):
            continue
        versions.append(p)
    return versions


def read_lines(path: Path) -> list[str]:
    with open(path, encoding='utf-8') as f:
        return f.read().splitlines()


def count_checklist_items(template_lines: list[str]) -> tuple[int, set[str]]:
    """统计模板末尾自查清单的条目数与维度字母集合。"""
    total = 0
    dims = set()
    for line in template_lines:
        stripped = line.strip()
        m_item = ITEM_RE.match(stripped)
        if m_item:
            total += 1
            dims.add(m_item.group(1))
            continue
        m_dim = DIMENSION_RE.match(stripped)
        if m_dim:
            dims.add(m_dim.group(1))
    return total, dims


def check_version(version_dir: Path) -> list[str]:
    """检查单个版本目录，返回问题列表。"""
    problems = []
    name = version_dir.name

    for fname in REQUIRED_FILES:
        if not (version_dir / fname).is_file():
            problems.append(f'[{name}] 缺少文件 {fname}')

    filling_path = version_dir / LOCAL_FILLING_FILE
    template_path = version_dir / LOCAL_TEMPLATE_FILE
    if not filling_path.is_file() or not template_path.is_file():
        return problems

    filling_lines = read_lines(filling_path)
    template_lines = read_lines(template_path)

    # 检查 2：共用纪律引用声明
    if not any(SHARED_SECTION_HEAD in line for line in filling_lines):
        problems.append(f'[{name}] filling-guide.md 未声明 "{SHARED_SECTION_HEAD}" 引用段')
    if not any(SHARED_REF_MARK in line for line in filling_lines):
        problems.append(f'[{name}] filling-guide.md 未引用 {SHARED_REF_MARK}')

    # 检查 3：不得以章节标题形式重复抄写共用纪律（引用声明句中的短语枚举不算抄写）
    for sig in SHARED_SIGNATURES:
        hits = [
            i + 1 for i, line in enumerate(filling_lines)
            if sig in line and line.lstrip().startswith('#')
        ]
        if hits:
            problems.append(
                f'[{name}] filling-guide.md 第 {hits[0]} 行以标题形式重复抄写共用纪律 "{sig}"，'
                f'应只保留在 _shared/writing-rules.md'
            )

    # 检查 4：模板自查清单 A~H 维度齐备
    total, dims = count_checklist_items(template_lines)
    expected_dims = set('ABCDEFGH')
    missing_dims = sorted(expected_dims - dims)
    if missing_dims:
        problems.append(
            f'[{name}] template.md 自查清单缺维度 {"".join(missing_dims)}'
            f'（实际维度 {"".join(sorted(dims))}）'
        )

    # 检查 5：引用声明条数与模板实际条数一致
    declared = None
    for line in filling_lines:
        m = DECLARED_COUNT_RE.search(line)
        if m:
            declared = int(m.group(1))
            break
    if declared is None:
        problems.append(f'[{name}] filling-guide.md 末尾缺少"{CHECKLIST_HEAD}"声明段或未标注条数')
    elif declared != total:
        problems.append(
            f'[{name}] filling-guide.md 声明 {declared} 条，'
            f'template.md 实际 {total} 条，条数不一致'
        )

    # 检查 6：template.md 编号标题注释覆盖率非 0（format-contract.md 第 1 条）
    # 新版：标题下一行块注释；旧版兼容：标题行末尾同行注释
    annotated = 0
    for idx, line in enumerate(template_lines):
        stripped = line.strip()
        # 旧版同行注释
        if INLINE_COMMENT_RE.match(stripped):
            annotated += 1
            continue
        # 新版下一行块注释
        if HEADING_RE.match(stripped) and idx + 1 < len(template_lines):
            if NEXT_LINE_COMMENT_RE.match(template_lines[idx + 1].strip()):
                annotated += 1
    if annotated == 0:
        problems.append(
            f'[{name}] template.md 编号标题注释数为 0，违反 format-contract.md 第 1 条'
            f'（脚本无法提取章节清单）'
        )

    # 检查 7：design-guide.md 三层结构关键段存在性（format-contract.md 第 5 条）
    design_path = version_dir / 'design-guide.md'
    if design_path.is_file():
        design_text = '\n'.join(read_lines(design_path))
        missing_markers = [mk for mk in DESIGN_GUIDE_MARKERS if mk not in design_text]
        if missing_markers:
            problems.append(
                f'[{name}] design-guide.md 缺少三层结构关键段标志：{"、".join(missing_markers)}'
            )

    return problems


def main() -> int:
    script_dir = Path(__file__).resolve().parent
    default_refs = script_dir.parent / 'references'

    parser = argparse.ArgumentParser(
        description='校验各版本三件套结构与共用纪律引用的一致性。'
    )
    parser.add_argument('--references', default=str(default_refs),
                        help='references 目录，默认技能内 references/')
    args = parser.parse_args()

    references_dir = Path(args.references).resolve()
    if not references_dir.is_dir():
        print(f'错误：找不到 references 目录：{references_dir}')
        return 1

    shared_dir = references_dir / '_shared'
    shared_file = shared_dir / 'writing-rules.md'
    if not shared_file.is_file():
        print(f'错误：找不到共用纪律文件：{shared_file}')
        return 1

    versions = list_versions(references_dir)
    if not versions:
        print('错误：未发现任何含三件套的版本目录。')
        return 1

    all_problems = []
    print(f'待检查版本：{len(versions)} 个')
    for version_dir in versions:
        problems = check_version(version_dir)
        if problems:
            all_problems.extend(problems)
        else:
            print(f'  [通过] {version_dir.name}')
    print('')

    if all_problems:
        for p in all_problems:
            print(f'[问题] {p}')
        print('')
        print(f'结论：发现 {len(all_problems)} 处一致性问题，需修正。')
        return 1

    print('结论：各版本三件套齐备、共用纪律引用正确、自查清单完整。')
    return 0


if __name__ == '__main__':
    sys.exit(main())
