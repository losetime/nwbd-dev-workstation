#!/usr/bin/env python3
"""Markdown -> Word(.docx)，标题统一红色。

只依赖 Python 3 标准库，不需要 python-docx。

用法：
    python make_doc.py 草稿.md 输出.docx
"""

from __future__ import annotations

import os
import sys
import zipfile
from datetime import datetime, timezone
from xml.sax.saxutils import escape

RED = "C00000"
BLACK = "000000"


def parse_markdown(text: str) -> list[tuple[str, str]]:
    """把 Markdown 拆成 (类型, 文本) 块；只认标题、项目符号、普通段落。"""
    blocks: list[tuple[str, str]] = []
    for raw in text.splitlines():
        line = raw.rstrip()
        stripped = line.strip()
        if not stripped:
            continue
        if stripped.startswith("### "):
            blocks.append(("h3", stripped[4:].strip()))
        elif stripped.startswith("## "):
            blocks.append(("h2", stripped[3:].strip()))
        elif stripped.startswith("# "):
            blocks.append(("h1", stripped[2:].strip()))
        elif stripped.startswith("- "):
            blocks.append(("li", stripped[2:].strip()))
        else:
            blocks.append(("p", stripped))
    return blocks


def build_run(text: str, size: int, color: str, bold: bool) -> str:
    props = [
        '<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="宋体"/>',
    ]
    if bold:
        props.append("<w:b/>")
    props.append(f'<w:color w:val="{color}"/>')
    props.append(f'<w:sz w:val="{size}"/><w:szCs w:val="{size}"/>')
    return (
        "<w:r><w:rPr>"
        + "".join(props)
        + f'</w:rPr><w:t xml:space="preserve">{escape(text)}</w:t></w:r>'
    )


def build_paragraph(kind: str, text: str) -> str:
    if kind == "h1":
        size, color, bold, before, after = 36, RED, True, 240, 120
    elif kind == "h2":
        size, color, bold, before, after = 30, RED, True, 200, 100
    elif kind == "h3":
        size, color, bold, before, after = 26, RED, True, 160, 80
    elif kind == "li":
        size, color, bold, before, after = 24, BLACK, False, 0, 60
    else:
        size, color, bold, before, after = 24, BLACK, False, 0, 120

    ppr = [f'<w:spacing w:before="{before}" w:after="{after}" w:line="360" w:lineRule="auto"/>']
    prefix = ""
    if kind == "li":
        ppr.append('<w:ind w:left="420" w:hanging="240"/>')
        prefix = "• "
    return (
        "<w:p><w:pPr>"
        + "".join(ppr)
        + "</w:pPr>"
        + build_run(prefix + text, size, color, bold)
        + "</w:p>"
    )


def build_document(blocks: list[tuple[str, str]]) -> str:
    body = "".join(build_paragraph(kind, text) for kind, text in blocks)
    sect = (
        '<w:sectPr><w:pgSz w:w="11906" w:h="16838"/>'
        '<w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" '
        'w:header="851" w:footer="992" w:gutter="0"/></w:sectPr>'
    )
    return (
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">'
        f"<w:body>{body}{sect}</w:body></w:document>"
    )


CONTENT_TYPES = (
    '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
    '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
    '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
    '<Default Extension="xml" ContentType="application/xml"/>'
    '<Override PartName="/word/document.xml" '
    'ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>'
    '<Override PartName="/docProps/core.xml" '
    'ContentType="application/vnd.openxmlformats-package.core-properties+xml"/>'
    '<Override PartName="/docProps/app.xml" '
    'ContentType="application/vnd.openxmlformats-officedocument.extended-properties+xml"/>'
    "</Types>"
)

ROOT_RELS = (
    '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
    '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
    '<Relationship Id="rId1" '
    'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" '
    'Target="word/document.xml"/>'
    '<Relationship Id="rId2" '
    'Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" '
    'Target="docProps/core.xml"/>'
    '<Relationship Id="rId3" '
    'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/extended-properties" '
    'Target="docProps/app.xml"/>'
    "</Relationships>"
)

APP_XML = (
    '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
    '<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties">'
    "<Application>nwbd-doc-red-title</Application></Properties>"
)


def build_core(title: str) -> str:
    now = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    return (
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<cp:coreProperties '
        'xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" '
        'xmlns:dc="http://purl.org/dc/elements/1.1/" '
        'xmlns:dcterms="http://purl.org/dc/terms/" '
        'xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">'
        f"<dc:title>{escape(title)}</dc:title>"
        "<dc:creator>nwbd-doc-red-title</dc:creator>"
        f'<dcterms:created xsi:type="dcterms:W3CDTF">{now}</dcterms:created>'
        f'<dcterms:modified xsi:type="dcterms:W3CDTF">{now}</dcterms:modified>'
        "</cp:coreProperties>"
    )


def write_docx(blocks: list[tuple[str, str]], out_path: str) -> None:
    title = next((text for kind, text in blocks if kind == "h1"), os.path.basename(out_path))
    folder = os.path.dirname(os.path.abspath(out_path))
    if folder:
        os.makedirs(folder, exist_ok=True)
    with zipfile.ZipFile(out_path, "w", zipfile.ZIP_DEFLATED) as archive:
        archive.writestr("[Content_Types].xml", CONTENT_TYPES)
        archive.writestr("_rels/.rels", ROOT_RELS)
        archive.writestr("docProps/core.xml", build_core(title))
        archive.writestr("docProps/app.xml", APP_XML)
        archive.writestr("word/document.xml", build_document(blocks))


def main(argv: list[str]) -> int:
    if len(argv) < 2:
        print("用法：python make_doc.py <输入.md> [输出.docx]", file=sys.stderr)
        return 1
    src = argv[1]
    if not os.path.isfile(src):
        print(f"错误：找不到输入文件 {src}", file=sys.stderr)
        return 1
    dst = argv[2] if len(argv) > 2 else os.path.splitext(src)[0] + ".docx"
    with open(src, "r", encoding="utf-8") as fh:
        blocks = parse_markdown(fh.read())
    if not blocks:
        print("错误：文档内容为空", file=sys.stderr)
        return 1
    write_docx(blocks, dst)
    headings = sum(1 for kind, _ in blocks if kind.startswith("h"))
    print(f"已生成 {dst}（{len(blocks)} 段，其中 {headings} 个标题已标红）")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
