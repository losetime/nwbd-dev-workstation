# -*- coding: utf-8 -*-
"""
项目策划任务书 · 模板填充脚本

两种模式：
  --scan <docx>           扫描模板结构，打印段落/表格清单
  --fill  <docx> --config <json>  按配置填充内容

核心数据结构：
  tables[i] 映射见 validate.py EXPECTED_TABLE_HEADERS 注释

沙箱约定：配置统一用 config.json（镜像里没有 PyYAML）；正文项目名称/代号会写到
「项目标识」下，平台从正文读这两个字段，而不是封面。
"""
import argparse, sys, os, re, copy, json, datetime
from docx import Document
from docx.oxml.ns import qn
from docx.oxml import OxmlElement
from docx.text.paragraph import Paragraph

NS = '{http://schemas.openxmlformats.org/wordprocessingml/2006/main}'


# ============================================================
# 工具函数
# ============================================================
def clear_paragraph(p_el):
    for child in list(p_el):
        if child.tag in (qn('w:r'), qn('w:hyperlink'), qn('w:fldSimple')):
            p_el.remove(child)


def set_cell_text(cell, text, center=True):
    """清空单元格，写入单段落纯文本"""
    for p in list(cell._tc.findall(qn('w:p'))):
        cell._tc.remove(p)
    p = OxmlElement('w:p')
    ppr = OxmlElement('w:pPr')
    if center:
        jc = OxmlElement('w:jc')
        jc.set(qn('w:val'), 'center')
        ppr.append(jc)
    p.append(ppr)
    r = OxmlElement('w:r')
    t = OxmlElement('w:t')
    t.set(qn('xml:space'), 'preserve')
    t.text = str(text)
    r.append(t)
    p.append(r)
    cell._tc.append(p)


def remove_numpr(p_el):
    ppr = p_el.find(qn('w:pPr'))
    if ppr is not None:
        numpr = ppr.find(qn('w:numPr'))
        if numpr is not None:
            ppr.remove(numpr)


def _as_list(value):
    if value is None:
        return []
    if isinstance(value, str):
        return [value]
    if isinstance(value, (list, tuple)):
        return [str(v) for v in value]
    return [str(value)]


def _parse_date(value):
    text = str(value or '').strip()
    if not text:
        return None
    text = text.replace('年', '-').replace('月', '-').replace('日', '')
    text = text.replace('/', '-')
    for fmt in ('%Y-%m-%d', '%Y-%m-%d %H:%M:%S'):
        try:
            return datetime.datetime.strptime(text, fmt).date()
        except ValueError:
            continue
    return None


def _fmt_date(value):
    return value.strftime('%Y-%m-%d')


def _to_float(value):
    text = str(value or '').strip().replace(',', '').replace('，', '')
    text = text.replace('元', '').replace('万元', '').strip()
    try:
        return float(text)
    except ValueError:
        return 0.0


def _fmt_amount(value):
    return f'{value:.2f}'


# ============================================================
# --scan 模式
# ============================================================
def scan(input_path: str):
    doc = Document(input_path)
    print(f"段落数: {len(doc.paragraphs)}")
    print(f"表格数: {len(doc.tables)}")
    print()
    for ti, t in enumerate(doc.tables):
        grid = t._tbl.tblGrid
        cols = [int(g.get(NS+'w')) for g in grid.findall(NS+'gridCol')]
        header = [c.text.strip() for c in t.rows[0].cells]
        print(f"表{ti}: {len(t.rows)}行 × {len(t.columns)}列  grid={cols} 表头={header[:5]}")
        if len(t.rows) > 1:
            first_data = [c.text.strip() for c in t.rows[1].cells]
            print(f"        首数据行: {first_data[:5]}")
    print()
    print("=== 章节标题 ===")
    for p in doc.paragraphs:
        if 'Heading' in p.style.name or '标题' in p.style.name:
            print(f"  [{p.style.name}] {p.text.strip()}")


# ============================================================
# --fill 模式
# ============================================================
def fill(input_path: str, config: dict, output_path: str = None):
    """按配置填模板。config 字段见 SKILL.md 示例。"""
    doc = Document(input_path)
    tables = doc.tables

    # ---- 封面 ----
    _fill_cover(tables[0], config)

    # ---- 修改记录 ----
    if 'revision' in config:
        _fill_revision(tables[1], config['revision'])

    # ---- 环境表 ----
    for ti, key in ((2, 'hw_table'), (3, 'sw_table'), (4, 'nw_table')):
        if key in config:
            _fill_data_table(tables[ti], config[key])

    # ---- 人员分配表 ----
    _fill_staff(tables[5], config.get('staff_table') or [])

    # ---- 进度计划表：补齐 11 个阶段和缺失日期 ----
    _fill_plan(tables[6], _complete_plan_rows(tables[6], config.get('plan_table') or [], config))

    # ---- 经费计划表：补齐 11 个费用项和合计 ----
    _fill_fee(tables[7], _complete_fee_rows(tables[7], config.get('fee_table') or [], config))

    # ---- 项目风险识别 ----
    if 'risk_table' in config:
        _fill_data_table(tables[8], config['risk_table'])

    # ---- 交付清单 ----
    if 'dl_table' in config:
        _fill_data_table(tables[9], config['dl_table'])

    # ---- 正文：项目标识 / 概述 / 引用标准 / 指标要求 / 技术要求 ----
    _fill_body(doc, config)
    # ---- 表头清理：模板里的红色提示字不能带进产出 ----
    _normalize_header_hints(doc)

    out = output_path or input_path
    doc.save(out)
    print(f"已保存: {out}")
    return out


def _set_tc_text_keep_fmt(tc, text):
    """改写单元格文字，保留首个 run 的格式（如 R3 的 22pt 黑体）"""
    ps = tc.findall(qn('w:p'))
    if not ps:
        return
    p0 = ps[0]
    runs = p0.findall(qn('w:r'))
    if runs:
        r0 = runs[0]
        wts = r0.findall(qn('w:t'))
        if wts:
            wts[0].text = str(text)
            wts[0].set(qn('xml:space'), 'preserve')
            for wt in wts[1:]:
                r0.remove(wt)
        else:
            t = OxmlElement('w:t')
            t.set(qn('xml:space'), 'preserve')
            t.text = str(text)
            r0.append(t)
        for r in runs[1:]:
            p0.remove(r)
    else:
        r = OxmlElement('w:r')
        t = OxmlElement('w:t')
        t.set(qn('xml:space'), 'preserve')
        t.text = str(text)
        r.append(t)
        p0.append(r)


def _normalize_header_hints(doc):
    """去掉模板表头里的红色提示字，只保留规范列名。

    进度计划表头含红色提示「阶段数量和名称按照项目配置来」，
    项目风险识别表头含红色提示「资源、进度、经费、客户、技术」；这些不能进交付物。
    """
    targets = ((6, 1, '项目阶段'), (8, 1, '风险类型'))
    for table_idx, cell_idx, label in targets:
        if table_idx >= len(doc.tables):
            continue
        table = doc.tables[table_idx]
        if not table.rows or len(table.rows[0].cells) <= cell_idx:
            continue
        _set_tc_text_keep_fmt(table.rows[0].cells[cell_idx]._tc, label)


def _fill_cover(cover, cfg):
    """按骨架固定行结构填封面（R0 密级 / R3 项目名称 / R5~R8 编号编制审核批准）"""
    rows = cover.rows

    def tcs(ri):
        return rows[ri]._tr.findall(qn('w:tc'))

    # R0 第 6 格 = 密级值
    if cfg.get('secret_level'):
        t = tcs(0)
        if len(t) >= 6:
            _set_tc_text_keep_fmt(t[5], cfg['secret_level'])

    # R3 整格 = 项目名称（保留 22pt 黑体格式）
    if cfg.get('project_name'):
        _set_tc_text_keep_fmt(tcs(3)[0], cfg['project_name'])

    # R5~R8 第 2 格 = 值，标签格不动
    for ri, key in ((5, 'project_code'), (6, 'prepared_by'),
                    (7, 'reviewed_by'), (8, 'approved_by')):
        if cfg.get(key):
            t = tcs(ri)
            if len(t) > 1:
                _set_tc_text_keep_fmt(t[1], cfg[key])


def _fill_revision(table, rev):
    """修改记录：rev 为 dict(version/date/section/editor/content)，写入首条数据行"""
    if len(table.rows) < 3:
        return
    row = table.rows[2]
    keys = ['version', 'date', 'section', 'editor', 'content']
    for ci, key in enumerate(keys):
        if rev.get(key) and ci < len(row.cells):
            _set_tc_text_keep_fmt(row.cells[ci]._tc, rev[key])


def _fill_data_table(table, rows_data):
    """通用数据表格填充：rows_data 为 list[list[str]]"""
    # 先删多余行
    needed = len(rows_data)
    existing_data = len(table.rows) - 1  # 减表头
    if existing_data > needed:
        for _ in range(existing_data - needed):
            tr = table.rows[-1]._tr
            tr.getparent().remove(tr)
    elif existing_data < needed:
        last_tr = table.rows[-1]._tr
        for _ in range(needed - existing_data):
            new_tr = copy.deepcopy(last_tr)
            for tc in new_tr.findall(qn('w:tc')):
                for p in tc.findall(qn('w:p')):
                    clear_paragraph(p)
            last_tr.addnext(new_tr)
            last_tr = new_tr

    for i, vals in enumerate(rows_data):
        for j, v in enumerate(vals):
            if j < len(table.rows[i + 1].cells):
                set_cell_text(table.rows[i + 1].cells[j], str(v))


def _rebuild_data_table(table, rows_data):
    """按 rows_data 重建数据区（保留表头和首行格式），用于动态阶段列表。"""
    if len(table.rows) < 2:
        return
    proto_tr = copy.deepcopy(table.rows[1]._tr)
    for row in list(table.rows)[1:]:
        table._tbl.remove(row._tr)
    last_tr = table.rows[0]._tr
    for _ in rows_data:
        new_tr = copy.deepcopy(proto_tr)
        for tc in new_tr.findall(qn('w:tc')):
            for p in tc.findall(qn('w:p')):
                clear_paragraph(p)
        last_tr.addnext(new_tr)
        last_tr = new_tr
    for i, vals in enumerate(rows_data):
        for j, v in enumerate(vals):
            if j < len(table.rows[i + 1].cells):
                set_cell_text(table.rows[i + 1].cells[j], str(v))


def _complete_plan_rows(table, rows, cfg):
    """按项目配置的阶段清单补齐进度表（无 stages 时沿用模板阶段）；缺的日期按合同签订日 + 12 个月顺序铺。"""
    stages = [str(s).strip() for s in (cfg.get('stages') or []) if str(s).strip()]
    if not stages:
        for i in range(1, len(table.rows)):
            stage = table.rows[i].cells[1].text.strip()
            if stage:
                stages.append(stage)

    by_stage = {}
    for r in rows:
        if len(r) >= 2 and str(r[1]).strip():
            by_stage[str(r[1]).strip()] = [str(v) for v in r]

    start = _parse_date(cfg.get('contract_date')) or datetime.date.today()
    final = _parse_date(cfg.get('final_date'))
    if final is None or final <= start:
        final = start + datetime.timedelta(days=365)

    total_days = max((final - start).days + 1, len(stages))
    slot = max(total_days // max(len(stages), 1), 1)
    cursor = start
    out = []
    for idx, stage in enumerate(stages):
        r = by_stage.get(stage) or [str(idx + 1), stage, '', '', '']
        r = (r + ['', '', '', '', ''])[:5]
        r[0] = r[0] or str(idx + 1)
        r[1] = stage
        if r[2] and r[3]:
            end = _parse_date(r[3])
            if end and end >= cursor:
                cursor = end + datetime.timedelta(days=1)
        else:
            begin = cursor
            end = min(begin + datetime.timedelta(days=slot - 1), final)
            r[2] = _fmt_date(begin)
            r[3] = _fmt_date(end)
            cursor = end + datetime.timedelta(days=1)
            if cursor > final:
                cursor = final
        if not r[4]:
            r[4] = '按合同期铺排'
        out.append(r)
    return out


def _fill_plan(table, rows_data):
    """进度计划：rows_data 每项 [序号, 阶段名, 开始日期, 结束日期, 备注]"""
    _rebuild_data_table(table, rows_data)


def _complete_fee_rows(table, rows, cfg):
    """按经费表的 11 个固定费用项和合计行组装；金额来自项目成本评估表，不再估算。"""
    items = []
    for i in range(1, len(table.rows)):
        item = table.rows[i].cells[1].text.strip()
        if item and item != '合计':
            items.append(item)

    by_item = {}
    conf_total = None
    for r in rows:
        if len(r) < 2:
            continue
        name = str(r[1]).strip()
        if name == '合计':
            conf_total = [str(v) for v in r]
        elif name:
            by_item[name] = [str(v) for v in r]

    out = []
    total = 0.0
    for idx, item in enumerate(items):
        r = by_item.get(item) or ['', item, '', '']
        r = (r + ['', '', '', ''])[:4]
        r[0] = r[0] or str(idx + 1)
        r[1] = item
        total += _to_float(r[2])
        out.append(r)

    if conf_total is None:
        conf_total = ['', '合计', _fmt_amount(total) if total else '', '']
    else:
        conf_total = (conf_total + ['', '', '', ''])[:4]
        conf_total[0] = ''
        conf_total[1] = '合计'
        if not conf_total[2] and total:
            conf_total[2] = _fmt_amount(total)
    out.append(conf_total)
    return out


def _fill_fee(table, rows_data):
    """经费计划：rows_data 每项 [序号, 费用项, 费用, 备注]，最后一行合计。"""
    _fill_data_table(table, rows_data)


def _fill_staff(table, rows_data):
    """人员分配：8 岗位固定，人数/人天按配置填，合计行写总人数和总人天。"""
    roles = []
    for i in range(1, len(table.rows)):
        role = table.rows[i].cells[1].text.strip()
        if role == '合计':
            break
        if role:
            roles.append(role)

    by_role = {}
    for r in rows_data:
        if len(r) >= 2 and str(r[1]).strip():
            by_role[str(r[1]).strip()] = [str(v) for v in r]

    total_count = 0
    total_days = 0
    for idx, role in enumerate(roles):
        r = by_role.get(role) or ['', role, '', '']
        r = (r + ['', '', '', ''])[:4]
        count = r[2] if len(r) > 2 else ''
        days = r[3] if len(r) > 3 else ''
        set_cell_text(table.rows[idx + 1].cells[0], str(idx + 1))
        set_cell_text(table.rows[idx + 1].cells[1], role)
        set_cell_text(table.rows[idx + 1].cells[2], count)
        set_cell_text(table.rows[idx + 1].cells[3], days)
        total_count += int(count) if count.isdigit() else 0
        total_days += int(days) if days.isdigit() else 0

    last = table.rows[-1]
    if '合计' not in ''.join(c.text for c in last.cells):
        new_tr = copy.deepcopy(last._tr)
        for tc in new_tr.findall(qn('w:tc')):
            for p in tc.findall(qn('w:p')):
                clear_paragraph(p)
        last._tr.addnext(new_tr)
        last = table.rows[-1]
    set_cell_text(last.cells[0], '')
    set_cell_text(last.cells[1], '合计')
    set_cell_text(last.cells[2], str(total_count) if total_count else '')
    set_cell_text(last.cells[3], str(total_days) if total_days else '')


def _insert_paragraph_after(paragraph, text):
    new_p = OxmlElement('w:p')
    paragraph._p.addnext(new_p)
    np = Paragraph(new_p, paragraph._parent)
    np.add_run(str(text))
    return np


def _insert_section(doc, heading, lines):
    """在指定标题后插入正文段落；标题不存在时忽略。"""
    lines = [str(x).strip() for x in lines if str(x).strip()]
    if not lines:
        return
    target = None
    for p in doc.paragraphs:
        if p.style.name.startswith('Heading') and p.text.strip() == heading:
            target = p
            break
    if target is None:
        return
    cursor = target
    for line in lines:
        cursor = _insert_paragraph_after(cursor, line)


def _fill_body(doc, cfg):
    """写正文：项目标识（项目名称/代号）、概述、引用标准、指标要求、技术要求。"""
    name = str(cfg.get('project_name', '')).strip()
    code = str(cfg.get('project_code', '')).strip()

    identifiers = []
    if name:
        identifiers.append(f'项目名称：{name}')
    if code:
        identifiers.append(f'项目代号：{code}')
    identifiers.extend(_as_list(cfg.get('identifiers')))
    _insert_section(doc, '项目标识', identifiers)

    _insert_section(doc, '项目概述', _as_list(cfg.get('overview')))

    standards = []
    for item in _as_list(cfg.get('standards')):
        item = item.strip()
        if not item:
            continue
        standards.append(item if item.startswith('《') else f'《{item}》')
    _insert_section(doc, '引用标准', standards)

    _insert_section(doc, '指标要求', _as_list(cfg.get('indicators')))
    _insert_section(doc, '技术要求', _as_list(cfg.get('requirements')))


def _load_config(path):
    """优先 JSON（沙箱没有 PyYAML）；本机有 YAML 时也兼容。"""
    with open(path, 'r', encoding='utf-8') as f:
        text = f.read()
    try:
        return json.loads(text)
    except json.JSONDecodeError:
        try:
            import yaml
        except ImportError:
            raise
        return yaml.safe_load(text)


# ============================================================
# main
# ============================================================
if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    g = ap.add_mutually_exclusive_group(required=True)
    g.add_argument('--scan', metavar='DOCX')
    g.add_argument('--fill', metavar='DOCX')
    ap.add_argument('--config', metavar='JSON', help='仅 --fill 时用')
    ap.add_argument('--output', metavar='DOCX', help='输出路径；沙箱里必须写到 /workspace/output/')
    args = ap.parse_args()

    if args.scan:
        scan(args.scan)
        sys.exit(0)

    if args.fill:
        if not args.config:
            print("--fill 模式必须提供 --config")
            sys.exit(1)
        cfg = _load_config(args.config)
        fill(args.fill, cfg, args.output)
        sys.exit(0)
