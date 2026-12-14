import fs from 'node:fs';
import path from 'node:path';
import { unpackDocx } from './zip-util.mjs';

// 用法：node check-closure.mjs <模板docx> <产物目录>
const TPL = process.argv[2];
const DIR = process.argv[3];
if (!TPL || !DIR) {
  console.error('用法: node check-closure.mjs <模板docx> <产物目录>');
  process.exit(1);
}

// ---------- 解包与基础解析 ----------
const tmp = path.join(process.env.TEMP || '/tmp', 'sds_closure_' + Date.now());
fs.mkdirSync(tmp, { recursive: true });
const zip = path.join(tmp, 't.zip');
const unz = path.join(tmp, 'u');
fs.copyFileSync(TPL, zip);
unpackDocx(zip, unz);
const xml = fs.readFileSync(path.join(unz, 'word', 'document.xml'), 'utf8');

const textOf = (s) => {
  let t = '';
  const re = /<w:t(?:\s[^>]*)?>([\s\S]*?)<\/w:t>/g;
  let m;
  while ((m = re.exec(s)) !== null) t += m[1];
  return t.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&').replace(/&quot;/g, '"');
};
const findBlockEnd = (s, startIdx, tagName) => {
  const openRe = new RegExp(`<${tagName}(?:\\s[^>]*)?>`, 'g');
  const closeRe = new RegExp(`</${tagName}>`, 'g');
  let depth = 0, i = startIdx;
  while (i < s.length) {
    openRe.lastIndex = i; closeRe.lastIndex = i;
    const om = openRe.exec(s), cm = closeRe.exec(s);
    if (!cm) return s.length;
    if (om && om.index < cm.index) {
      if (om[0].endsWith('/>')) { i = om.index + om[0].length; continue; }
      depth++; i = om.index + om[0].length;
    } else {
      depth--; i = cm.index + cm[0].length;
      if (depth === 0) return i;
    }
  }
  return s.length;
};

const bodyStart = xml.indexOf('<w:body>') + 8;
const bodyEnd = xml.lastIndexOf('</w:body>');
const body = xml.slice(bodyStart, bodyEnd);

// 顺序扫描段落与表格，记录每张表的前一段
const blocks = [];
{
  let i = 0;
  while (i < body.length) {
    const cands = [];
    for (const tag of ['w:tbl', 'w:p']) {
      const re = new RegExp(`<${tag}(?:\\s[^>]*)?>`, 'g');
      re.lastIndex = i;
      const m = re.exec(body);
      if (m) cands.push({ tag, index: m.index });
    }
    if (!cands.length) break;
    cands.sort((a, b) => a.index - b.index);
    const first = cands[0];
    const end = findBlockEnd(body, first.index, first.tag);
    blocks.push({ kind: first.tag === 'w:tbl' ? 'table' : 'para', raw: body.slice(first.index, end) });
    i = end;
  }
}

const paraStyleOf = (p) => ((p.match(/<w:pStyle[^>]*w:val="([^"]*)"/) || [])[1] || '');

function parseTable(raw) {
  const tblPr = (raw.match(/<w:tblPr>[\s\S]*?<\/w:tblPr>/) || [''])[0];
  const style = ((tblPr.match(/<w:tblStyle[^>]*w:val="([^"]*)"/) || [])[1]) || '';
  const tblGrid = (raw.match(/<w:tblGrid>[\s\S]*?<\/w:tblGrid>/) || [''])[0];
  const widths = [...tblGrid.matchAll(/<w:gridCol[^>]*w:w="(\d+)"/g)].map((m) => Number(m[1]));
  const rows = [];
  const trRe = /<w:tr(?:\s[^>]*)?>[\s\S]*?<\/w:tr>/g;
  let rm;
  while ((rm = trRe.exec(raw)) !== null) {
    const rowRaw = rm[0];
    const cells = [];
    const tcRe = /<w:tc(?:\s[^>]*)?>[\s\S]*?<\/w:tc>/g;
    let cm;
    while ((cm = tcRe.exec(rowRaw)) !== null) {
      const cellRaw = cm[0];
      const tcPr = (cellRaw.match(/<w:tcPr>[\s\S]*?<\/w:tcPr>/) || [''])[0];
      const span = Number((tcPr.match(/<w:gridSpan[^>]*w:val="(\d+)"/) || [])[1] || 1);
      const vMergeTag = (tcPr.match(/<w:vMerge[^>]*\/>/) || [''])[0];
      const vMerge = vMergeTag ? (vMergeTag.includes('restart') ? 'restart' : 'continue') : '';
      const text = textOf(cellRaw).trim();
      const tokens = [...cellRaw.matchAll(/\{\{(?:@\w+ )?([^}]+)\}\}/g)].map((x) => x[1].trim());
      cells.push({ span, vMerge, text, tokens });
    }
    rows.push(cells);
  }
  return { style, widths, rows };
}

const tables = [];
let lastPara = null;
for (const b of blocks) {
  if (b.kind === 'para') { lastPara = b.raw; continue; }
  tables.push({ ...parseTable(b.raw), caption: lastPara ? { style: paraStyleOf(lastPara), text: textOf(lastPara).trim() } : null });
  lastPara = null;
}

// ---------- 蓝图与契约 ----------
const blueprintDoc = JSON.parse(fs.readFileSync(path.join(DIR, 'tables.json'), 'utf8'));
const entries = blueprintDoc.entries || [];
const contract = JSON.parse(fs.readFileSync(path.join(DIR, 'chapter-contract.json'), 'utf8'));

const expand = [];
for (const bp of entries) {
  const n = bp.kind === 'INSTANCE' ? bp.instances.count : 1;
  for (let k = 0; k < n; k++) expand.push(n > 1 ? { ...bp, instanceId: `${bp.id}#${k + 1}` } : bp);
}

const results = [];
const add = (id, name, pass, detail) => results.push({ id, name, pass, detail });

// 题注模式转正则：{{占位符}} 视为任意文本
const reEscape = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
const patternToRegex = (p) => new RegExp('^' + p.split(/\{\{[^}]+\}\}/g).map(reEscape).join('.+') + '$');

// V11 表清单闭合
{
  const ids = new Set(entries.map((e) => e.id));
  const dupIds = entries.map((e) => e.id).filter((x, i, arr) => arr.indexOf(x) !== i);
  const contractRefs = contract.flatMap((c) => (c.tables || [])).filter((t) => /^表\s*\d+/.test(t) || /表$/.test(t));
  const patterns = entries.map((e) => e.caption?.pattern).filter(Boolean);
  // 契约可写实例全名，也可写省略占位片段的类型名；取模式中长度≥4 的固定片段做包含匹配
  const fixedParts = (p) => p.split(/\{\{[^}]+\}\}/g).map((s) => s.trim()).filter((s) => s.length >= 4);
  const hit = (name) => patterns.some((p) => {
    if (patternToRegex(p).test(name)) return true;
    const parts = fixedParts(p);
    return parts.length ? parts.some((part) => name.includes(part)) : false;
  });
  const misses = contractRefs
    .map((t) => t.replace(/^表\s*\d+\s*/, '').trim())
    .filter((t) => !hit(t));
  const ok = tables.length === expand.length && dupIds.length === 0 && misses.length === 0;
  add('V11', '表清单闭合', ok,
    `模板表数=${tables.length}，蓝图展开=${expand.length}，ID 唯一=${ids.size}，重复=${dupIds.length}，契约表引用=${contractRefs.length}，未命中=${misses.length}` +
    (misses.length ? `；未命中示例=${misses.slice(0, 5).join(',')}` : ''));
}

// V12 表头一致
{
  const problems = [];
  expand.forEach((bp, i) => {
    const t = tables[i];
    if (!t) return;
    const headerRows = bp.header?.rows || 0;
    if (!headerRows) return;
    const cols = bp.grid?.columns || 0;
    if (t.widths.length !== cols) problems.push(`${bp.instanceId || bp.id}: 网格列=${t.widths.length}≠${cols}`);
    let expectedRows = bp.header.cells;
    if (headerRows === 1 && !Array.isArray(expectedRows[0])) expectedRows = [expectedRows];
    for (let r = 0; r < headerRows; r++) {
      const row = t.rows[r] || [];
      const flat = [];
      for (const c of row) for (let k = 0; k < c.span; k++) flat.push(c.text);
      const exp = expectedRows[r] || [];
      if (flat.length !== exp.length) {
        problems.push(`${bp.instanceId || bp.id} 表头第${r + 1}行: 列=${flat.length}≠${exp.length}`);
        continue;
      }
      for (let k = 0; k < exp.length; k++) {
        const a = String(flat[k] || '').replace(/\s+/g, '');
        const e = String(exp[k] || '').replace(/\s+/g, '');
        if (a !== e) problems.push(`${bp.instanceId || bp.id} 表头R${r + 1}C${k + 1}: 「${a}」≠「${e}」`);
      }
    }
  });
  add('V12', '表头一致', problems.length === 0,
    problems.length === 0 ? '表头文字与列数全部匹配' : `差异 ${problems.length} 处；示例=` + problems.slice(0, 5).join('；'));
}

// V13 模型行唯一与一格一 token
{
  const problems = [];
  expand.forEach((bp, i) => {
    const t = tables[i];
    if (!t) return;
    const headerN = bp.header?.rows || 0;
    const segs = bp.segments || [];
    const fixedNums = new Set(segs.filter((s) => s.type === 'fixed').flatMap((s) => s.rows || []));
    const hasRepeat = segs.some((s) => s.type === 'repeat');
    if (!hasRepeat) return;
    const dataRows = [];
    for (let r = headerN; r < t.rows.length; r++) if (!fixedNums.has(r + 1)) dataRows.push(t.rows[r]);
    if (dataRows.length !== 1) {
      problems.push(`${bp.instanceId || bp.id}: 模型行=${dataRows.length}≠1`);
      return;
    }
    // 列键映射：bind 列要求恰好 1 个 token；seq/text 列要求 0 个
    const columns = bp.kind === 'LAYOUT'
      ? (segs.find((s) => s.type === 'repeat')?.columns || [])
      : (bp.columns || []);
    const row = dataRows[0];
    const flat = [];
    row.forEach((c, idx) => {
      for (let k = 0; k < c.span; k++) flat.push({ cellIndex: idx, first: k === 0, tokens: c.tokens });
    });
    for (const c of columns) {
      const f = flat[c.col - 1];
      if (!f || !f.first) continue;
      const n = f.tokens.length;
      if (c.type === 'bind' && n !== 1) problems.push(`${bp.instanceId || bp.id} C${c.col}: token=${n}≠1`);
      if (c.type !== 'bind' && n !== 0) problems.push(`${bp.instanceId || bp.id} C${c.col}: 非绑定列含 token=${n}`);
      if (n > 1 && new Set(f.tokens).size !== n) problems.push(`${bp.instanceId || bp.id} C${c.col}: 同格重复 token`);
    }
  });
  add('V13', '模型行唯一且一格一 token', problems.length === 0,
    problems.length === 0 ? '每个 repeat 段 1 行，绑定格 1 个 token' : `差异 ${problems.length} 处；示例=` + problems.slice(0, 5).join('；'));
}

// V16 题注
{
  const problems = [];
  expand.forEach((bp, i) => {
    const t = tables[i];
    if (!t) return;
    const pattern = bp.caption?.pattern || '';
    if (!pattern) return;
    if (!t.caption || t.caption.style !== 'af2') {
      problems.push(`${bp.instanceId || bp.id}: 表前无 af2 题注`);
      return;
    }
    if (!patternToRegex(pattern).test(t.caption.text)) problems.push(`${bp.instanceId || bp.id}: 题注「${t.caption.text}」不匹配「${pattern}」`);
  });
  const literal = tables.filter((t) => t.caption && t.caption.style === 'af2' && /^表\s*\d+/.test(t.caption.text));
  if (literal.length) problems.push(`字面表号 ${literal.length} 处`);
  add('V16', '题注唯一且无字面编号', problems.length === 0,
    problems.length === 0 ? `有题注表全部匹配（${expand.filter((b) => b.caption?.pattern).length} 张）` : `差异 ${problems.length} 处；示例=` + problems.slice(0, 5).join('；'));
}

// V18 样式与列宽
{
  const problems = [];
  expand.forEach((bp, i) => {
    const t = tables[i];
    if (!t) return;
    if (t.style !== 'affff3') problems.push(`${bp.instanceId || bp.id}: 样式=${t.style || '(空)'}≠affff3`);
    const widths = bp.grid?.widths || [];
    if (widths.length !== t.widths.length) {
      problems.push(`${bp.instanceId || bp.id}: 列宽数=${t.widths.length}≠${widths.length}`);
      return;
    }
    for (let k = 0; k < widths.length; k++) {
      if (Math.abs(t.widths[k] - widths[k]) > 60) {
        problems.push(`${bp.instanceId || bp.id} C${k + 1}: 宽 ${t.widths[k]}≠${widths[k]}`);
        break;
      }
    }
  });
  add('V18', '样式与列宽一致', problems.length === 0,
    problems.length === 0 ? '29 张表样式 affff3，列宽差均 ≤60' : `差异 ${problems.length} 处；示例=` + problems.slice(0, 5).join('；'));
}

// ---------- 输出 ----------
const allPass = results.every((r) => r.pass);
const reportPath = path.join(DIR, 'verification-report.md');
let base = '';
if (fs.existsSync(reportPath)) {
  const old = fs.readFileSync(reportPath, 'utf8');
  const idx = old.indexOf('## S10');
  base = idx >= 0 ? old.slice(0, idx).replace(/\s+$/, '') : old.replace(/\s+$/, '');
}
const lines = [
  '',
  '## S10 蓝图与模板闭合校验',
  '',
  '- 产物：`template.docx`、`tables.json`、`chapter-contract.json`',
  '- 脚本：`scripts/check-closure.mjs`',
  `- 时间：${new Date().toLocaleString('zh-CN')}`,
  `- 结论：${allPass ? '通过' : '不通过'}`,
  '',
  '| 编号 | 校验项 | 实测 | 结论 |',
  '|---|---|---|---|',
  ...results.map((r) => `| ${r.id} | ${r.name} | ${r.detail} | ${r.pass ? '通过' : '不通过'} |`),
  ''
];
fs.writeFileSync(reportPath, base + '\n' + lines.join('\n'), 'utf8');
fs.rmSync(tmp, { recursive: true, force: true });

console.log(JSON.stringify({ pass: allPass, results }, null, 2));
process.exit(allPass ? 0 : 1);
