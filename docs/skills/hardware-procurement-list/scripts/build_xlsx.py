#!/usr/bin/env python3
"""生成硬件采购清单 xlsx。

纯 Python 标准库实现（沙箱镜像没有 openpyxl，也不允许执行时安装依赖）。

用法:
    python3 scripts/build_xlsx.py <数据.json> <输出.xlsx>

数据 JSON 结构（详见 SKILL.md）:
    {
      "title": "<项目名称> 硬件采购清单（计划）",
      "columns": ["序号", "设备名称", ...],
      "rows": [["1", "机架式服务器", ..., 2, ...], ...],   # 数字用数字类型，便于求和
      "notes": ["编制日期：2026-01-01", ...]
    }

版式：第 1 行标题（跨列合并、加粗）、第 2 行表头（加粗、冻结）、第 3 行起数据，
末尾空行后是备注（每条占一行）。
"""
import json
import re
import sys
import zipfile
from xml.sax.saxutils import escape

NS_MAIN = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
NS_REL = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"

CONTROL_CHARS = re.compile(r"[\x00-\x08\x0b\x0c\x0e-\x1f]")


def clean(text) -> str:
    """去掉 XML 非法控制字符并转义。"""
    return escape(CONTROL_CHARS.sub("", str(text)))


def display_width(text) -> int:
    """按显示宽度估算列宽：中日韩字符按 2 计。"""
    width = 0
    for ch in str(text):
        width += 2 if ord(ch) > 0x2E80 else 1
    return width


def cell_xml(ref: str, value, style: int = None) -> str:
    """一个单元格：数字写 <v>，其余写内联字符串。"""
    attr = f' r="{ref}"'
    if style is not None:
        attr += f' s="{style}"'
    if isinstance(value, bool):
        return f'<c{attr} t="b"><v>{1 if value else 0}</v></c>'
    if isinstance(value, (int, float)):
        return f"<c{attr}><v>{value}</v></c>"
    text = "" if value is None else str(value)
    if text == "":
        return f"<c{attr}/>"
    return f'<c{attr} t="inlineStr"><is><t xml:space="preserve">{clean(text)}</t></is></c>'


def col_letter(idx: int) -> str:
    """0 起列号 → Excel 列名（0=A, 25=Z, 26=AA）。"""
    result = ""
    idx += 1
    while idx > 0:
        idx, rem = divmod(idx - 1, 26)
        result = chr(ord("A") + rem) + result
    return result


def build_sheet(data: dict) -> str:
    title = str(data.get("title", ""))
    columns = [str(c) for c in data.get("columns", [])]
    rows = data.get("rows", []) or []
    notes = [str(n) for n in data.get("notes", [])] or []
    col_count = max(1, len(columns))

    # 列宽：按表头与数据的最大显示宽度估算
    widths = []
    for i in range(col_count):
        widest = display_width(columns[i]) if i < len(columns) else 0
        for row in rows:
            if i < len(row) and row[i] is not None:
                widest = max(widest, display_width(row[i]))
        widths.append(min(50, max(8, widest + 3)))

    parts = [
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>',
        f'<worksheet xmlns="{NS_MAIN}">',
        '<sheetViews><sheetView workbookViewId="0">'
        '<pane ySplit="2" topLeftCell="A3" activePane="bottomLeft" state="frozen"/>'
        "</sheetView></sheetViews>",
        "<cols>",
    ]
    for i, width in enumerate(widths, start=1):
        parts.append(f'<col min="{i}" max="{i}" width="{width:.1f}" customWidth="1"/>')
    parts.append("</cols><sheetData>")

    # 第 1 行：标题（加粗，跨列合并）
    parts.append('<row r="1" ht="20" customHeight="1">')
    parts.append(cell_xml("A1", title, style=1))
    for i in range(1, col_count):
        parts.append(f'<c r="{col_letter(i)}1"/>')
    parts.append("</row>")

    # 第 2 行：表头（加粗）
    parts.append('<row r="2" ht="18" customHeight="1">')
    for i, name in enumerate(columns):
        parts.append(cell_xml(f"{col_letter(i)}2", name, style=1))
    parts.append("</row>")

    # 数据行
    for r, row in enumerate(rows, start=3):
        parts.append(f'<row r="{r}">')
        for i in range(col_count):
            value = row[i] if i < len(row) else None
            parts.append(cell_xml(f"{col_letter(i)}{r}", value))
        parts.append("</row>")

    # 备注：空行后每条占一列 A
    if notes:
        note_row = len(rows) + 3
        parts.append(f'<row r="{note_row}"><c r="A{note_row}" t="inlineStr">'
                     f'<is><t xml:space="preserve">{clean("说明：")}</t></is></c></row>')
        for offset, note in enumerate(notes, start=1):
            r = note_row + offset
            parts.append(f'<row r="{r}"><c r="A{r}" t="inlineStr">'
                         f'<is><t xml:space="preserve">{clean(note)}</t></is></c></row>')

    parts.append("</sheetData>")
    parts.append(f'<mergeCells count="1"><mergeCell ref="A1:{col_letter(col_count - 1)}1"/></mergeCells>')
    parts.append("</worksheet>")
    return "".join(parts)


CONTENT_TYPES = """<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>
</Types>"""

ROOT_RELS = """<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>
</Relationships>"""

WORKBOOK = f"""<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook xmlns="{NS_MAIN}" xmlns:r="{NS_REL}">
<sheets><sheet name="采购清单" sheetId="1" r:id="rId1"/></sheets>
</workbook>"""

WORKBOOK_RELS = """<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
</Relationships>"""

# 两套字体（常规 / 加粗）、两套 cellXfs（常规 / 加粗表头）
STYLES = f"""<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<styleSheet xmlns="{NS_MAIN}">
<fonts count="2">
<font><sz val="11"/><name val="Calibri"/></font>
<font><b/><sz val="11"/><name val="Calibri"/></font>
</fonts>
<fills count="2">
<fill><patternFill patternType="none"/></fill>
<fill><patternFill patternType="gray125"/></fill>
</fills>
<borders count="1"><border/></borders>
<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>
<cellXfs count="2">
<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="0" fontId="1" fillId="0" borderId="0" xfId="0" applyFont="1"/>
</cellXfs>
</styleSheet>"""


def main(argv) -> int:
    if len(argv) != 3:
        print(__doc__, file=sys.stderr)
        return 2
    data_path, out_path = argv[1], argv[2]
    with open(data_path, "r", encoding="utf-8-sig") as f:  # 兼容带 BOM 的 JSON
        data = json.load(f)
    if not data.get("columns"):
        print("数据缺少 columns", file=sys.stderr)
        return 2

    with zipfile.ZipFile(out_path, "w", zipfile.ZIP_DEFLATED) as zf:
        zf.writestr("[Content_Types].xml", CONTENT_TYPES)
        zf.writestr("_rels/.rels", ROOT_RELS)
        zf.writestr("xl/workbook.xml", WORKBOOK)
        zf.writestr("xl/_rels/workbook.xml.rels", WORKBOOK_RELS)
        zf.writestr("xl/styles.xml", STYLES)
        zf.writestr("xl/worksheets/sheet1.xml", build_sheet(data))
    print(f"已生成 {out_path}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
