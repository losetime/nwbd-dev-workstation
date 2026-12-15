# -*- coding: utf-8 -*-
"""项目策划技能输入预检。

在调用模型之前判断合同初稿内容够不够写《项目策划任务书》：
  - 必须有技术范围 / 建设内容；
  - 技术指标、交付/验收、工期、合同条款/金额 至少再覆盖 2 项；
  - 技术指标允许缺失（策划书里留空，写进 qa.md）。

内容不足时输出一行 NEEDS_INPUT: <原因>，沙箱会直接转「待补充」。
文件名不参与判断（一般就叫「合同初稿」），只看正文和表格内容。
"""
import re
import sys
from pathlib import Path

INPUTS = Path("/workspace/inputs")

SCOPE = [
    "建设内容", "技术范围", "系统组成", "子系统", "功能", "模块", "业务流程",
    "技术要求", "技术评审", "技术参数", "需求规格", "需求分析", "开发内容",
    "总体要求", "性能", "接口", "安全",
]
TECH = [
    "技术指标", "技术参数", "性能指标", "★", "配置", "并发", "响应时间",
    "接口", "安全", "国产化", "兼容",
]
DELIV = ["交付", "验收", "交付物", "交付清单", "成果", "考核方法", "测试报告", "评审通过"]
PERIOD = ["工期", "进度", "交付日期", "完成时间", "合同生效后", "个月", "日历天", "里程碑", "节点"]
TERMS = ["甲方", "乙方", "合同金额", "付款", "违约", "知识产权", "合同条款", "质保"]
REVIEW = ["评审意见", "质量部", "财务部", "法务", "审批内容", "评审项目"]


def extract_docx(path: Path) -> str:
    from docx import Document

    doc = Document(str(path))
    parts = [p.text for p in doc.paragraphs]
    for table in doc.tables:
        for row in table.rows:
            parts.append(" | ".join(cell.text for cell in row.cells))
    return "\n".join(parts)


def extract_pdf(path: Path) -> str:
    import fitz

    doc = fitz.open(str(path))
    try:
        return "\n".join(page.get_text() for page in doc)
    finally:
        doc.close()


def extract_text(path: Path) -> str:
    suffix = path.suffix.lower()
    try:
        if suffix == ".docx":
            return extract_docx(path)
        if suffix == ".pdf":
            return extract_pdf(path)
        if suffix in {".md", ".txt", ".csv"}:
            return path.read_text(encoding="utf-8", errors="ignore")
    except Exception:  # noqa: BLE001
        return ""
    return ""


def hits(text: str, words: list) -> list:
    return [w for w in words if w in text]


def main() -> None:
    files = [p for p in INPUTS.glob("*") if p.is_file()] if INPUTS.exists() else []
    if not files:
        print("NEEDS_INPUT: 没有收到合同初稿，请上传内容完整的合同初稿或技术协议后继续。")
        return

    text = "\n".join(extract_text(p) for p in files)
    # 去掉空格/全角空格，避免「技 术 要 求」这类排版影响判断
    text = re.sub(r"[ \t\u3000]+", "", text)
    if len(text.strip()) < 200:
        print("NEEDS_INPUT: 合同初稿没有可读取的正文内容（文件为空或格式不支持），请上传合同初稿或技术协议后继续。")
        return

    length = len(text)
    scope = hits(text, SCOPE)
    tech = hits(text, TECH)
    deliv = hits(text, DELIV)
    period = hits(text, PERIOD)
    terms = hits(text, TERMS)
    review = hits(text, REVIEW)

    # 技术范围是硬门槛；长文档里至少要 3 个信号，短文档至少 2 个。
    scope_ok = len(scope) >= 3 or (len(scope) >= 2 and length >= 2000)
    # 技术指标允许缺失（A 方案）；再覆盖 2 项即可。
    coverage = sum(1 for group in (tech, deliv, period, terms) if group)
    review_only = len(review) >= 2 and len(scope) < 2 and len(tech) < 2 and len(deliv) < 2

    if scope_ok and coverage >= 2 and not review_only:
        print(f"PREFLIGHT OK: chars={length} scope={len(scope)} coverage={coverage}")
        return

    missing = []
    if not scope_ok:
        missing.append("技术范围/建设内容")
    if not deliv:
        missing.append("交付物/验收")
    if not period:
        missing.append("工期/进度")
    if not terms:
        missing.append("合同主体/条款/金额")


    prefix = "合同初稿内容不足"
    if review_only or (review and not scope_ok):
        prefix += "（只识别到评审意见）"
    detail = "、".join(missing) if missing else "技术范围/建设内容"
    print(f"NEEDS_INPUT: {prefix}：缺少{detail}；请补充内容完整的合同初稿或技术协议后继续。")


if __name__ == "__main__":
    main()
