# -*- coding: utf-8 -*-
"""
验证项目策划任务书：
1. 扫描全文档是否还有「待填写」残留
2. 检查各表表头是否与模板一致
3. 检查封面/正文项目名称、项目代号
4. 检查进度计划 11 个阶段是否都有具体年月日
5. 检查经费合计、项目风险识别与交付清单
"""
import argparse
import json
import os
import re
import sys
from docx import Document
from docx.oxml.ns import qn


def _load_expected_stages(path):
    """读取项目配置阶段快照中的 stages；文件不存在或格式不对时返回 None。"""
    if not path or not os.path.exists(path):
        return None
    try:
        with open(path, 'r', encoding='utf-8') as f:
            data = json.load(f)
    except (OSError, ValueError):
        return None
    if not isinstance(data, dict):
        return None
    stages = data.get('stages')
    if not isinstance(stages, list):
        return None
    return [str(s).strip() for s in stages if str(s).strip()]

EXPECTED_TABLE_HEADERS = {
    # 表索引 → 预期表头文字列表（前4列，不严格数量）
    2: ['序号', '名称', '数量', '配置'],   # 硬件环境
    3: ['序号', '名称', '数量', '配置'],   # 软件环境
    4: ['序号', '名称', '数量', '配置'],   # 网络环境
    5: ['序号', '岗位', '人数', '投入天数'],  # 人员分配
    6: ['序号', '项目阶段', '开始时间', '结束时间'],  # 进度计划
    7: ['序号', '费用项', '费用', '备注'],   # 经费计划
    8: ['序号', '风险类型', '风险描述', '解决方案'],  # 项目风险识别
    9: ['序号', '名称', '单位', '数量'],     # 交付清单
}

DATE_PAT = re.compile(r'^\d{4}[-/年]\d{1,2}[-/月]\d{1,2}[日]?$')
FORBIDDEN_HINTS = (
    '阶段数量和名称按照“项目配置”来',
    '（资源、进度、经费、客户、技术）',
    '(资源、进度、经费、客户、技术)',
)


def _iter_paragraphs(doc):
    yield from doc.paragraphs
    for table in doc.tables:
        for row in table.rows:
            for cell in row.cells:
                yield from cell.paragraphs


def _money_value(text):
    raw = str(text or '').strip().replace(',', '').replace('，', '').replace('元', '').strip()
    if not raw or raw in {'-', '—', '/'}:
        return 0.0
    try:
        return float(raw)
    except ValueError:
        return None


def _body_value(paragraphs, label):
    """取正文里「标签：值」的值。"""
    for p in paragraphs:
        text = p.text.strip()
        if text.startswith(label):
            rest = text[len(label):].lstrip('：:').strip()
            if rest:
                return rest
    return ''


def validate(input_path: str, expected_stages=None):
    doc = Document(input_path)
    errors = []
    warnings = []

    # ---- 0. 模板红色提示字/红字残留 ----
    hinted = []
    red_texts = []
    for p in _iter_paragraphs(doc):
        text = p.text.strip()
        if any(h in text for h in FORBIDDEN_HINTS):
            hinted.append(text[:120])
        for run in p.runs:
            try:
                rgb = run.font.color.rgb if run.font.color is not None else None
            except Exception:  # noqa: BLE001
                rgb = None
            if rgb is not None and str(rgb).upper() == 'FF0000' and run.text.strip():
                red_texts.append(run.text.strip()[:80])
    if hinted:
        errors.append("残留模板提示字：" + " / ".join(dict.fromkeys(hinted)[:5]))
    elif red_texts:
        errors.append("残留红色提示字：" + " / ".join(dict.fromkeys(red_texts)[:5]))
    else:
        print("[OK] 无模板红色提示字残留")

    # ---- 清理后的固定表头 ----
    for ti, ci, expected in ((6, 1, '项目阶段'), (8, 1, '风险类型')):
        if ti < len(doc.tables) and len(doc.tables[ti].rows[0].cells) > ci:
            actual = doc.tables[ti].rows[0].cells[ci].text.strip()
            if actual != expected:
                errors.append(f"表{ti} 表头 C{ci} 应为「{expected}」，实际为「{actual}」")

    # ---- 1. 待填写残留 ----
    found = []
    for ti, t in enumerate(doc.tables):
        for ri, row in enumerate(t.rows):
            for ci, cell in enumerate(row.cells):
                if '待填写' in cell.text:
                    found.append(f"表{ti} R{ri}C{ci}: {cell.text.strip()}")
    if found:
        errors.append(f"残留「待填写」{len(found)}处:\n  " + "\n  ".join(found))
    else:
        print("[OK] 无「待填写」残留")

    # ---- 2. 表头检查 ----
    for ti, expected in EXPECTED_TABLE_HEADERS.items():
        if ti >= len(doc.tables):
            errors.append(f"表{ti}不存在")
            continue
        t = doc.tables[ti]
        actual = [c.text.strip() for c in t.rows[0].cells]
        for i, (e, a) in enumerate(zip(expected, actual)):
            if e not in a:  # 允许实际有合并/空格差异
                errors.append(f"表{ti} 表头 C{i} 期望含'{e}' 实际'{a}'")
    if not any('表头' in e for e in errors):
        print("[OK] 所有表表头与模板一致")

    # ---- 3. 项目名称/代号：平台从正文读 ----
    body_name = _body_value(doc.paragraphs, '项目名称')
    body_code = _body_value(doc.paragraphs, '项目代号')
    if not body_name:
        errors.append("正文缺少「项目名称：」，平台会判项目名称与项目不一致")
    if not body_code:
        errors.append("正文缺少「项目代号：」，平台会判项目代号与项目不一致")
    if body_name and body_code:
        print(f"[OK] 正文项目标识：{body_name} / {body_code}")

    # ---- 4. 进度计划阶段与项目配置一致 ----
    plan = doc.tables[6]
    actual_stages = []
    for ri in range(1, len(plan.rows)):
        row = plan.rows[ri]
        if len(row.cells) > 1 and row.cells[1].text.strip():
            actual_stages.append(row.cells[1].text.strip())
    if expected_stages:
        if actual_stages != expected_stages:
            missing = [s for s in expected_stages if s not in actual_stages]
            extra = [s for s in actual_stages if s not in expected_stages]
            detail = []
            if missing:
                detail.append("缺少阶段: " + "、".join(missing))
            if extra:
                detail.append("多出阶段: " + "、".join(extra))
            if not missing and not extra:
                detail.append("阶段顺序不一致: 期望 " + "、".join(expected_stages) +
                              "；实际 " + "、".join(actual_stages))
            errors.append("进度计划阶段与项目配置 stages 不一致（" + "；".join(detail) + "）")
        else:
            print(f"[OK] 进度计划阶段与项目配置一致（{len(expected_stages)} 个阶段）")
    elif not actual_stages:
        errors.append("进度计划为空，至少需要 1 个阶段")

    bad_dates = []
    for ri in range(1, len(plan.rows)):
        row = plan.rows[ri]
        if len(row.cells) < 4:
            continue
        stage = row.cells[1].text.strip()
        if not stage:
            bad_dates.append(f"R{ri} 阶段名为空")
            continue
        for ci in [2, 3]:  # 开始/结束时间列
            val = row.cells[ci].text.strip()
            if not val:
                bad_dates.append(f"R{ri}C{ci} 空")
            elif not DATE_PAT.match(val):
                bad_dates.append(f"R{ri}C{ci}='{val}' 非具体年月日")
    if bad_dates:
        errors.append("进度表时间列不完整:\n  " + "\n  ".join(bad_dates))
    else:
        print(f"[OK] 进度表 {len(actual_stages)} 个阶段日期完整")

    # ---- 5. 经费合计 ----
    fee = doc.tables[7]
    has_total = False
    fee_sum = 0.0
    fee_total = None
    bad_amounts = []
    for row in fee.rows[1:]:
        label = row.cells[1].text.strip()
        raw_amount = row.cells[2].text.strip()
        amount = _money_value(raw_amount)
        if '合计' in label:
            has_total = True
            fee_total = amount
            continue
        if not label:
            continue
        if amount is None:
            bad_amounts.append(f"{label}：'{raw_amount}'")
        else:
            fee_sum += amount
    if not has_total:
        warnings.append("经费计划未发现合计行")
    else:
        print("[OK] 经费计划有合计行")
        if bad_amounts:
            errors.append("经费计划金额无法解析：" + "；".join(bad_amounts))
        elif fee_total is not None and abs(fee_total - fee_sum) > 0.01:
            errors.append(f"经费计划合计 {fee_total:.2f} 与 11 项分项之和 {fee_sum:.2f} 不一致")
        else:
            print(f"[OK] 经费计划合计等于分项之和（{fee_sum:.2f}）")

    # ---- 6. 项目风险识别 ----
    risk = doc.tables[8]
    risk_rows = sum(1 for ri in range(1, len(risk.rows))
                    if any(c.text.strip() for c in risk.rows[ri].cells))
    if risk_rows < 1:
        warnings.append("项目风险识别表为空")
    else:
        print(f"[OK] 项目风险识别 {risk_rows} 项")

    # ---- 7. 交付清单 ----
    dl = doc.tables[9]
    filled_rows = sum(1 for ri in range(1, len(dl.rows))
                      if any(c.text.strip() for c in dl.rows[ri].cells))
    if filled_rows < 1:
        errors.append("交付清单为空，至少写 1 项")
    else:
        print(f"[OK] 交付清单 {filled_rows} 项")

    # ---- 汇总 ----
    print()
    print(f"=== 验证结果 ===")
    print(f"错误 {len(errors)} 个 / 警告 {len(warnings)} 个")
    for e in errors:
        print(f"[ERROR] {e}")
    for w in warnings:
        print(f"[WARN]  {w}")
    return len(errors) == 0


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("docx", nargs="?")
    ap.add_argument("--project-config", default="/workspace/PROJECT_CONFIG.json",
                    help="项目配置阶段快照（默认 /workspace/PROJECT_CONFIG.json）")
    args = ap.parse_args()
    if not args.docx:
        print("用法: python validate.py <docx路径> [--project-config <PROJECT_CONFIG.json>]")
        sys.exit(1)
    expected = _load_expected_stages(args.project_config)
    ok = validate(args.docx, expected)
    sys.exit(0 if ok else 1)
