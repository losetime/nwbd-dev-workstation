#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
template-structure-extract.py

职责：从 template.md 中提取所有章节标题及其机器可读注释标记，
     输出一张绝对正确的章节填充清单表。
     
输入：references/{版本名}/template.md（带 <!-- --> 注释标记的版本）
输出：{项目目录}/structure-checklist-raw.md（脚本原始清单，供人工审改）

用法：python template-structure-extract.py --version <版本目录名> --project <项目目录>
两个参数均必填，脚本不做任何默认猜测。

脚本只提取不判断，输出的 REQUIRED / CONDITION / format / source / degrade / title-replace
 全部来自 template.md 里的注释标记，不涉及任何主观判断。
"""

import re
import sys
from pathlib import Path


HEADING_RE = re.compile(r'^(#{2,4})\s+(\d+(?:\.\d+)*\s+.+?)\s*$')
INLINE_COMMENT_RE = re.compile(r'^(#{2,4})\s+(.+?)\s+<!--\s*(.+?)\s*-->\s*$')
NEXT_LINE_COMMENT_RE = re.compile(r'^\s*<!--\s*(.+?)\s*-->\s*$')


def parse_template(template_path: Path) -> tuple[list[dict], int]:
    """从 template.md 解析所有编号章节标题。

    支持两种注释格式：
      新版：标题行下一行的独立块注释 <!-- ... -->（下一行块注释，首选）
      旧版：标题行末尾的同行注释   <!-- ... -->（兼容，annotate-general 仍需要读旧版）
    两种格式解析出来的机器可读字段完全一致。
    无注释的标题照常收录但字段为空，由人工审改阶段补齐判定。
    返回（章节列表，无注释标题数）。
    """
    sections = []
    uncommented = 0
    # 先一次性读入所有行（需要按行号+1 读取下一行）
    lines = template_path.read_text(encoding="utf-8").splitlines()
    in_fence = False
    for line_idx, raw in enumerate(lines):
        stripped = raw.rstrip()
        if stripped.strip().startswith('```'):
            in_fence = not in_fence
            continue
        if in_fence:
            continue

        commented = False
        comment_raw = ''
        hashes = ''
        title_text = ''

        # 先尝试旧版：同行注释
        m_inline = INLINE_COMMENT_RE.match(stripped)
        if m_inline:
            hashes = m_inline.group(1)
            title_text = m_inline.group(2).strip()
            comment_raw = m_inline.group(3).strip()
            commented = True
        else:
            # 再尝试新版：纯标题 + 下一行块注释
            m_heading = HEADING_RE.match(stripped)
            if m_heading:
                hashes = m_heading.group(1)
                title_text = m_heading.group(2).strip()
                # 读下一行
                if line_idx + 1 < len(lines):
                    next_stripped = lines[line_idx + 1].rstrip()
                    # 下一行如果是代码围栏，跳过注释读取
                    if not next_stripped.strip().startswith('```'):
                        m_next = NEXT_LINE_COMMENT_RE.match(next_stripped)
                        if m_next:
                            comment_raw = m_next.group(1).strip()
                            commented = True

        if not hashes:
            continue

        line_num = line_idx + 1
        level = len(hashes)  # 2=顶级 3=子节 4=子子节

        # 提取机器可读字段
        fields = {}
        for part in comment_raw.split('|'):
            part = part.strip()
            if not part:
                continue
            if '=' in part:
                key, val = part.split('=', 1)
                fields[key.strip()] = val.strip()
            else:
                # 没有 = 的字段（如 REQUIRED / CONDITION / B类通用章节）
                fields[part] = True

        if not commented:
            uncommented += 1

        # 从标题文本里提取章节号
        section_no = ''
        no_match = re.match(r'^(\d+(?:\.\d+)*)\s*', title_text)
        if no_match:
            section_no = no_match.group(1)

        # 提取标题（去掉章节号后的剩余文字）
        title_clean = re.sub(r'^\d+(?:\.\d+)*\s*', '', title_text).strip()

        sections.append({
            'line': line_num,
            'level': level,
            'section_no': section_no,
            'title_clean': title_clean,
            'title_full': title_text,
            'fields': fields,
            'commented': commented,
        })

    return sections, uncommented


def build_checklist(sections: list[dict], output_path: Path) -> None:
    """把解析结果写成 Markdown 表格清单。"""
    lines = [
        '# 章节填充清单（脚本原始清单）',
        '',
        '> **注意**：本清单由 template-structure-extract.py 自动生成，绝对正确。',
        '> 请在此基础上人工审改，保存为 `structure-checklist-confirmed.md`，',
        '> 然后跑 `resequence-chapters.py` 得到重编号后的最终清单。',
        '',
        '| 原章节号 | 层级 | 标题 | 状态 | title-replace | source | degrade | format | 人审意见 |',
        '|----------|------|------|------|---------------|--------|---------|--------|----------|',
    ]

    for sec in sections:
        fields = sec['fields']
        if not sec['commented']:
            # 无注释的标题：判定权交给人工审改，不擅自默认 REQUIRED
            status_cell = '**待人工判定**'
            tr = src = deg = fmt = ''
        else:
            status = 'CONDITION' if fields.get('CONDITION') else 'REQUIRED'
            # 去掉 REQUIRED / CONDITION 本身，剩下的按 key 取值
            tr = fields.get('title-replace', '')
            src = fields.get('source', '')
            deg = fields.get('degrade', '')
            fmt = fields.get('format', '')
            cond = fields.get('condition', '')

            # 如果是 CONDITION，把 condition 拼进状态列
            if status == 'CONDITION' and cond:
                status_cell = f'**CONDITION**（{cond}）'
            else:
                status_cell = f'**{status}**'

        row = (
            f"| {sec['section_no'] or '-'} "
            f"| {'#' * sec['level']} "
            f"| {sec['title_clean']} "
            f"| {status_cell} "
            f"| {tr} "
            f"| {src} "
            f"| {deg} "
            f"| {fmt} "
            f"| （人工填写） |"
        )
        lines.append(row)

    lines.append('')
    lines.append('---')
    lines.append('')
    lines.append('## 人审说明')
    lines.append('')
    lines.append('人工审改时，可以在"人审意见"列填写以下操作：')
    lines.append('')
    lines.append('| 操作 | 在"人审意见"列填写示例 | 效果 |')
    lines.append('|------|-----------------------|------|')
    lines.append('| 跳过该章节 | `跳过：合同无显式通用质量特性指标` | resequence-chapters.py 过滤掉该行 |')
    lines.append('| 合并到下一行 | `合并到 5.8` | resequence-chapters.py 把本行与下一行合并（章节号显示为 X+Y） |')
    lines.append('| 新增章节 | 原章节号列填 `-`，人审意见列写 `新增：国产化适配与迁移` | resequence-chapters.py 自动分配新章节号 |')
    lines.append('| 修改降级策略 | `降级：按清单里的"可靠性≥99.9%"提取，不按GJB450A定性` | resequence-chapters.py 不处理降级内容，只处理编号；内容由人工在正文填充时控制 |')
    lines.append('')
    lines.append('**重要**：REQUIRED 章节一律保留，不得跳过。如需跳过，必须在"人审意见"列写明充分理由。')
    lines.append('')

    output_path.parent.mkdir(parents=True, exist_ok=True)
    with open(output_path, 'w', encoding='utf-8') as f:
        f.write('\n'.join(lines))


REQUIRED_FILES = ('design-guide.md', 'filling-guide.md', 'template.md')
EXCLUDE_TOKENS = (' - 副本', '- 副本', '- sample', '- pre-fix', ' - 10', '- 1013', '- 1026', '- 2026')


def list_versions(references_dir: Path) -> list[str]:
    """返回 references 下所有合规版本目录名（一级子目录、三件套齐全、非归档非备份）。"""
    versions = []
    for p in sorted(references_dir.iterdir()):
        if not p.is_dir() or p.name.startswith(('_', '.')):
            continue
        if any(tok in p.name for tok in EXCLUDE_TOKENS):
            continue
        if all((p / f).is_file() for f in REQUIRED_FILES):
            versions.append(p.name)
    return versions


def resolve_project(project_arg: str, repo_root: Path) -> Path:
    """相对路径按仓库根解析，绝对路径原样使用。"""
    p = Path(project_arg)
    return (p if p.is_absolute() else repo_root / p).resolve()


def main():
    import argparse

    script_dir = Path(__file__).resolve().parent
    skill_dir = script_dir.parent
    repo_root = skill_dir.parent.parent.parent
    references_dir = skill_dir / 'references'

    parser = argparse.ArgumentParser(
        description='从指定版本三件套的 template.md 提取章节清单，输出到项目目录。'
    )
    parser.add_argument('--version', help='三件套版本目录名（references 下的一级子目录）')
    parser.add_argument('--project', help='项目目录，如 generated-projects/xxx')
    args = parser.parse_args()

    versions = list_versions(references_dir)
    if not versions:
        print(f'错误：{references_dir} 下找不到合规版本目录（须同时含 design-guide.md、filling-guide.md、template.md）。')
        sys.exit(1)

    if not args.version:
        print('错误：缺少 --version 参数。可选版本如下：')
        for v in versions:
            print(f'  - {v}')
        sys.exit(1)

    if args.version not in versions:
        print(f'错误：版本 "{args.version}" 不可用。可选版本如下：')
        for v in versions:
            print(f'  - {v}')
        sys.exit(1)

    if not args.project:
        print('错误：缺少 --project 参数（项目目录，清单将输出到该目录）。')
        sys.exit(1)

    template_path = references_dir / args.version / 'template.md'
    project_dir = resolve_project(args.project, repo_root)
    if not project_dir.is_dir():
        print(f'错误：项目目录不存在：{project_dir}')
        sys.exit(1)

    print(f'解析 template.md：{template_path}')

    sections, uncommented = parse_template(template_path)
    if not sections:
        print('错误：template.md 中未提取到任何编号章节标题，请检查模板格式。')
        sys.exit(1)

    commented_count = len(sections) - uncommented
    if commented_count:
        # 模板已有机器可读注释：只输出注释标题（注释即为骨架判定），无注释的多为项目动态子节
        sections = [s for s in sections if s['commented']]
        uncommented = 0
        print(f'提取到 {len(sections)} 个带机器可读注释的章节标题')
    else:
        # 模板整体无注释：退回全量标题提取，状态交由人工审改判定
        print(f'模板无机器可读注释，退回全量提取：共 {len(sections)} 个编号章节标题')

    output_path = project_dir / 'structure-checklist-raw.md'
    build_checklist(sections, output_path)
    print(f'原始清单已输出：{output_path}')
    print(f'共 {len(sections)} 行。')
    if uncommented:
        print(
            f'注意：{uncommented} 个标题无同行 <!-- --> 注释，状态列标为"待人工判定"，'
            f'须在人工审改阶段逐条补齐 REQUIRED / CONDITION 与 source / format。'
        )


if __name__ == '__main__':
    main()
