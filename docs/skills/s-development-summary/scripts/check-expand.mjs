import fs from 'node:fs';
import path from 'node:path';
import { unpackDocx } from './zip-util.mjs';

// 用法：node check-expand.mjs <expanded.docx> <tables.json> <mock.json> <输出目录>
const [DOCX, TABLES, MOCK, DIR] = process.argv.slice(2);
if (!DOCX || !TABLES || !MOCK || !DIR) {
  console.error('用法: node check-expand.mjs <expanded.docx> <tables.json> <mock.json> <输出目录>');
  process.exit(1);
}

const tmp = path.join(process.env.TEMP || '/tmp', 'sds_expchk_' + Date.now());
fs.mkdirSync(tmp, { recursive: true });
const zip = path.join(tmp, 'e.zip');
const unz = path.join(tmp, 'u');
fs.copyFileSync(DOCX, zip);
unpackDocx(zip, unz);
const xml = fs.readFileSync(path.join(unz, 'word', 'document.xml'), 'utf8');

const blueprintDoc = JSON.parse(fs.readFileSync(TABLES, 'utf8'));
const entries = blueprintDoc.entries || [];
const data = JSON.parse(fs.readFileSync(MOCK, 'utf8'));

const textOf = (s) => {
  let t = '';
  const re = /<w:t(?:\s[^>]*)?>([\s\S]*?)<\/w:t>/g;
  let m;
  while ((m = re.exec(s)) !== null) t += m[1];
  return t.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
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

const tables = [];
{
  let i = 0;
  while (i < body.length) {
    const re = /<w:tbl(?:\s[^>]*)?>/g;
    re.lastIndex = i;
    const m = re.exec(body);
    if (!m) break;
    const end = findBlockEnd(body, m.index, 'w:tbl');
    const raw = body.slice(m.index, end);
    const rows = [];
    for (const rm of raw.matchAll(/<w:tr(?:\s[^>]*)?>[\s\S]*?<\/w:tr>/g)) {
      const cells = [];
      for (const cm of rm[0].matchAll(/<w:tc(?:\s[^>]*)?>[\s\S]*?<\/w:tc>/g)) {
        const tcPr = (cm[0].match(/<w:tcPr>[\s\S]*?<\/w:tcPr>/) || [''])[0];
        const vMergeTag = (tcPr.match(/<w:vMerge[^>]*\/>/) || [''])[0];
        cells.push({
          text: textOf(cm[0]).trim(),
          vMerge: vMergeTag ? (vMergeTag.includes('restart') ? 'restart' : 'continue') : ''
        });
      }
      rows.push(cells);
    }
    tables.push({ rows });
    i = end;
  }
}

// ---------- 数据展开规则（与 fill-tables.mjs 一致） ----------
const singular = (s) => (s.endsWith('ies') ? s.slice(0, -3) + 'y' : s.endsWith('s') ? s.slice(0, -1) : s);
function collect(root, source) {
  let ctxs = [{ current: root, ancestors: {} }];
  for (const rawSeg of source.split('.')) {
    const isArr = rawSeg.endsWith('[]');
    const seg = rawSeg.replace('[]', '');
    const next = [];
    for (const ctx of ctxs) {
      const v = ctx.current?.[seg];
      if (isArr) {
        if (!Array.isArray(v)) continue;
        for (const item of v) next.push({ current: item, ancestors: { ...ctx.ancestors, [singular(seg)]: item } });
      } else if (v !== undefined && v !== null) {
        next.push({ current: v, ancestors: ctx.ancestors });
      }
    }
    ctxs = next;
  }
  return ctxs;
}
function valueOf(ctx, bind) {
  if (!bind) return '';
  const parts = bind.split('.');
  if (parts.length > 1 && ctx.ancestors[parts[0]] !== undefined) {
    return parts.slice(1).reduce((o, k) => (o == null ? o : o[k]), ctx.ancestors[parts[0]]);
  }
  return ctx.current?.[parts[parts.length - 1]];
}
const rootValue = (root, p) => p.split('.').reduce((o, k) => (o == null ? o : o[k]), root);
const repeatSeg = (bp) => (bp.segments || []).find((s) => s.type === 'repeat');
const fixedCount = (bp) => (bp.segments || []).filter((s) => s.type === 'fixed').reduce((n, s) => n + (s.rows?.length || 0), 0);

function rowsOf(bp, instanceIndex) {
  const src = repeatSeg(bp)?.source || '';
  if (bp.kind === 'INSTANCE') {
    const alias = src.split('.')[0].replace('[]', '');
    const listName = (bp.instances?.source || `${alias}s[]`).replace('[]', '');
    const list = rootValue(data, listName) || [];
    return collect({ [alias]: list[instanceIndex] }, src);
  }
  return collect(data, src);
}

// ---------- 展开序列 ----------
// INSTANCE 实例数按数据数组长度推导（与 fill-instances/fill-tables 一致），数据缺失时回退蓝图声明
function instanceCount(bp) {
  const listName = (bp.instances?.source || '').replace('[]', '');
  const list = listName ? rootValue(data, listName) : null;
  return Array.isArray(list) ? list.length : (bp.instances?.count ?? 1);
}

const seq = [];
for (const bp of entries) {
  const n = bp.kind === 'INSTANCE' ? instanceCount(bp) : 1;
  for (let k = 0; k < n; k++) seq.push({ bp, instanceIndex: k });
}

// 跳过 drop 表，建立 物理表 → 蓝图 映射
const mapping = [];
let ti = 0;
for (const item of seq) {
  const ctxRows = item.bp.kind === 'FIXED' ? [] : rowsOf(item.bp, item.instanceIndex);
  const dropped = item.bp.kind !== 'FIXED' && ctxRows.length === 0 && item.bp.empty === 'drop';
  if (dropped) continue;
  mapping.push({ ...item, ctxRows, table: tables[ti++] });
}

const results = [];
const add = (id, name, pass, detail) => results.push({ id, name, pass, detail });

// ---------- V14 行展开与序号 ----------
{
  const problems = [];
  for (const m of mapping) {
    const bp = m.bp;
    const t = m.table;
    if (!t) { problems.push(`${bp.id}: 缺少物理表`); continue; }
    if (bp.kind === 'FIXED') continue;
    const headerN = bp.header?.rows || 0;
    const dataRows = t.rows.slice(headerN + fixedCount(bp));
    const expected = m.ctxRows.length;
    const v = bp.validate || {};
    if (expected === 0) {
      if (dataRows.length !== 1) problems.push(`${bp.id}: 空数据行=${dataRows.length}≠1`);
    } else {
      if (dataRows.length !== expected) problems.push(`${bp.id}: 数据行=${dataRows.length}≠${expected}`);
      if (v.minDataRows != null && expected < v.minDataRows) problems.push(`${bp.id}: 数据 ${expected}<min ${v.minDataRows}`);
      if (v.maxDataRows != null && expected > v.maxDataRows) problems.push(`${bp.id}: 数据 ${expected}>max ${v.maxDataRows}`);
    }
    // 序号（空数据表仅 1 行占位，不参与序号校验）
    const seqCol = (bp.columns || []).find((c) => c.type === 'seq');
    if (seqCol && dataRows.length && m.ctxRows.length) {
      const mergeCols = new Set((bp.merges || []).flatMap((x) => x.columns));
      const seqInMerge = mergeCols.has(seqCol.col);
      const values = dataRows.map((r) => (r[seqCol.col - 1]?.text || '').trim());
      if (!seqInMerge) {
        const ok = values.every((x, i) => x === String(i + 1));
        if (!ok) problems.push(`${bp.id}: 序号=${values.join(',')}`);
      } else {
        const starts = values.filter((x) => x !== '');
        const ok = starts.every((x, i) => x === String(i + 1));
        if (!ok) problems.push(`${bp.id}: 组首序号=${starts.join(',')}`);
      }
    }
  }
  add('V14', '行展开与序号连续', problems.length === 0,
    problems.length === 0 ? `${mapping.filter((m) => m.bp.kind !== 'FIXED').length} 张表行数与序号全部匹配` : `差异 ${problems.length} 处；示例=` + problems.slice(0, 6).join('；'));
}

// ---------- V15 合并合法 ----------
{
  const problems = [];
  for (const m of mapping) {
    const bp = m.bp;
    if (!bp.merges?.length) continue;
    const t = m.table;
    const headerN = bp.header?.rows || 0;
    const dataRows = t.rows.slice(headerN + fixedCount(bp));
    const key = bp.merges[0].key;
    const keys = m.ctxRows.map((c) => String(valueOf(c, key) ?? ''));
    const expectedGroups = [];
    for (let i = 0; i < keys.length;) {
      let n = 1;
      while (i + n < keys.length && keys[i + n] === keys[i]) n++;
      expectedGroups.push(n);
      i += n;
    }
    for (const col of bp.merges[0].columns) {
      let prev = '';
      let group = -1;
      const actualGroups = [];
      for (const r of dataRows) {
        const vm = r[col - 1]?.vMerge || '';
        if (vm === 'restart') { group++; actualGroups[group] = 1; prev = 'restart'; }
        else if (vm === 'continue') {
          if (prev !== 'restart' && prev !== 'continue') problems.push(`${bp.id} C${col}: 孤立 continue`);
          if (group >= 0) actualGroups[group]++;
          if ((r[col - 1]?.text || '') !== '') problems.push(`${bp.id} C${col}: continue 格非空`);
          prev = 'continue';
        } else if (vm === '') {
          if (prev === 'restart' || prev === 'continue') prev = '';
        }
      }
      const exp = expectedGroups.filter((n) => n > 1);
      const act = actualGroups.filter((n) => n > 1);
      if (JSON.stringify(exp) !== JSON.stringify(act)) problems.push(`${bp.id} C${col}: 组大小 ${act.join(',') || '无'}≠${exp.join(',') || '无'}`);
    }
  }
  add('V15', '纵向合并合法', problems.length === 0,
    problems.length === 0 ? `合并表 ${mapping.filter((m) => m.bp.merges?.length).length} 张，restart/continue 与分组一致` : `差异 ${problems.length} 处；示例=` + problems.slice(0, 6).join('；'));
}

// ---------- V17 空表策略 ----------
{
  const problems = [];
  const pending = mapping.find((m) => m.bp.id === 'table.quality_issues');
  if (!pending) problems.push('缺少 keep_header_pending 表 quality_issues');
  else {
    const headerN = pending.bp.header?.rows || 0;
    const rows = pending.table.rows.slice(headerN + fixedCount(pending.bp));
    if (rows.length !== 1) problems.push(`quality_issues 待填行=${rows.length}≠1`);
    if (!rows.some((r) => r.some((c) => c.text.includes('【待补：暂无记录】')))) problems.push('quality_issues 缺少待补占位');
  }
  const dropped = seq.filter((s) => s.bp.kind !== 'FIXED' && s.bp.empty === 'drop' && rowsOf(s.bp, s.instanceIndex).length === 0);
  for (const d of dropped) {
    if (mapping.some((m) => m.bp.id === d.bp.id)) problems.push(`${d.bp.id}: drop 表未删除`);
  }
  // 无样例空行：非空数据表的每个数据行至少一格有文本
  for (const m of mapping) {
    if (m.bp.kind === 'FIXED' || m.bp.empty === 'keep_blank') continue;
    const headerN = m.bp.header?.rows || 0;
    const rows = m.table.rows.slice(headerN + fixedCount(m.bp));
    for (let i = 0; i < rows.length; i++) {
      if (!rows[i].some((c) => c.text !== '')) problems.push(`${m.bp.id} 第${i + 1}数据行全空`);
    }
  }
  add('V17', '空表策略正确', problems.length === 0,
    problems.length === 0 ? `待填表 1 张，drop 表 ${dropped.length} 张已删除，无样例空行` : `差异 ${problems.length} 处；示例=` + problems.slice(0, 6).join('；'));
}

// ---------- 报告 ----------
const allPass = results.every((r) => r.pass);
const reportPath = path.join(DIR, 'verification-report.md');
let base = '';
if (fs.existsSync(reportPath)) {
  const old = fs.readFileSync(reportPath, 'utf8');
  const idx = old.indexOf('## S11');
  base = idx >= 0 ? old.slice(0, idx).replace(/\s+$/, '') : old.replace(/\s+$/, '');
}
const lines = [
  '',
  '## S11 展开引擎校验',
  '',
  '- 产物：`verify/expanded.docx`、`verify/expand-log.json`',
  '- 脚本：`scripts/fill-tables.mjs`、`scripts/check-expand.mjs`',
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
