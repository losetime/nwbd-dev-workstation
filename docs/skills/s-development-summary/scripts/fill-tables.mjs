import fs from 'node:fs';
import path from 'node:path';
import { unpackDocx, packDocx } from './zip-util.mjs';
import { inSkippedSection, inputSkipped, STAGE_SKIPPED_TEXT } from './skip-util.mjs';

// 用法：node fill-tables.mjs <template.docx> <tables.json> <mock.json> <out.docx> [removed.json] [provenance.json]
// removed.json：apply-switches 实际删除的节号清单（可选），其内蓝图条目跳过不参与顺序对齐，
// 避免被删物理表导致的 expandSeq 错位；缺省视为无删节（L3 单跑场景）。
// provenance.json：bindings 落值时的 pending 占位依据（可选），值空且溯源 pending 输出【待补：语义名】。
const [SRC, TABLES, MOCK, OUT, REMOVED, PROV] = process.argv.slice(2);
if (!SRC || !TABLES || !MOCK || !OUT) {
  console.error('用法: node fill-tables.mjs <template.docx> <tables.json> <mock.json> <out.docx> [removed.json] [provenance.json]');
  process.exit(1);
}

const tmp = path.join(process.env.TEMP || '/tmp', 'sds_fill_' + Date.now());
fs.mkdirSync(tmp, { recursive: true });
const zip = path.join(tmp, 't.zip');
const unz = path.join(tmp, 'u');
fs.copyFileSync(SRC, zip);
unpackDocx(zip, unz);
const docPath = path.join(unz, 'word', 'document.xml');
const xml = fs.readFileSync(docPath, 'utf8');

const blueprintDoc = JSON.parse(fs.readFileSync(TABLES, 'utf8'));
const entries = blueprintDoc.entries || [];
const data = JSON.parse(fs.readFileSync(MOCK, 'utf8'));

// ---------- XML 工具 ----------
const escapeXml = (s) => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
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
const rowRawsOf = (tblRaw) => [...tblRaw.matchAll(/<w:tr(?:\s[^>]*)?>[\s\S]*?<\/w:tr>/g)].map((m) => m[0]);
const cellRawsOf = (rowRaw) => [...rowRaw.matchAll(/<w:tc(?:\s[^>]*)?>[\s\S]*?<\/w:tc>/g)].map((m) => m[0]);

function replaceRow(rowRaw, idx, newRow) {
  const cells = cellRawsOf(rowRaw);
  if (!cells[idx]) return rowRaw;
  const at = rowRaw.indexOf(cells[idx]);
  return rowRaw.slice(0, at) + newRow + rowRaw.slice(at + cells[idx].length);
}

function setCellText(cellRaw, text) {
  let done = false;
  const replaced = cellRaw.replace(/<w:t(?:\s[^>]*)?>[\s\S]*?<\/w:t>/g, () => {
    if (!done) {
      done = true;
      return `<w:t xml:space="preserve">${escapeXml(text)}</w:t>`;
    }
    return '<w:t xml:space="preserve"></w:t>';
  });
  if (done) return replaced;
  const open = (cellRaw.match(/^<w:tc(?:\s[^>]*)?>/) || ['<w:tc>'])[0];
  return cellRaw.replace(open, `${open}<w:p><w:r><w:t xml:space="preserve">${escapeXml(text)}</w:t></w:r></w:p>`);
}

function fillCellToken(cellRaw, value) {
  return cellRaw.replace(/\{\{(?:@\w+ )?[^}]+\}\}/g, escapeXml(value));
}

function setVMerge(cellRaw, mode) {
  const tag = mode === 'restart' ? '<w:vMerge w:val="restart"/>' : '<w:vMerge/>';
  if (/<w:vMerge[^>]*\/>/.test(cellRaw)) return cellRaw.replace(/<w:vMerge[^>]*\/>/, tag);
  if (/<\/w:tcPr>/.test(cellRaw)) return cellRaw.replace('</w:tcPr>', tag + '</w:tcPr>');
  return cellRaw.replace(/^(<w:tc(?:\s[^>]*)?>)/, `$1<w:tcPr>${tag}</w:tcPr>`);
}

// ---------- 数据解析 ----------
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
  const head = parts[0];
  if (parts.length > 1 && ctx.ancestors[head] !== undefined) {
    return parts.slice(1).reduce((o, k) => (o == null ? o : o[k]), ctx.ancestors[head]);
  }
  return ctx.current?.[parts[parts.length - 1]];
}

function cellValue(ctx, col) {
  let v = valueOf(ctx, col.bind);
  if (v === undefined || v === null || v === '') return col.empty || '';
  if (typeof v === 'object') {
    throw new Error(`列「${col.key || col.col}」绑定到对象/数组（${col.bind}），须在抽取阶段派生文本字段`);
  }
  return String(v);
}

function rootValue(root, tokenId) {
  return tokenId.split('.').reduce((o, k) => (o == null ? o : o[k]), root);
}

// ---------- bindings 按格落值（FIXED 全表 / LAYOUT 版式区） ----------
// token id 即数据路径；值空且溯源 pending → 【待补：语义名】，否则空串
const provenance = PROV && fs.existsSync(PROV) ? JSON.parse(fs.readFileSync(PROV, 'utf8')) : {};
const semanticName = (p) => p.split('.').pop().replace('[]', '');
function bindValue(tk) {
  const v = rootValue(data, tk);
  if (v !== undefined && v !== null && v !== '') return String(v);
  if (provenance[tk]?.status === 'pending') return `【待补：${semanticName(tk)}】`;
  return '';
}
function applyBindings(raw, bp) {
  let out = raw;
  for (const b of bp.bindings || []) {
    for (const tk of b.tokens || []) {
      const re = new RegExp(`\\{\\{(?:@\\w+ )?${tk.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\}\\}`, 'g');
      out = out.replace(re, escapeXml(bindValue(tk)));
    }
  }
  return out;
}

// ---------- 表展开 ----------
// INSTANCE 实例数按数据数组长度推导（fill-instances 已按数据调整节数），数据缺失时回退蓝图声明
function instanceCount(bp) {
  const listName = (bp.instances?.source || '').replace('[]', '');
  const list = listName ? rootValue(data, listName) : null;
  return Array.isArray(list) ? list.length : (bp.instances?.count ?? 1);
}

const expandSeq = [];
for (const bp of entries) {
  const n = bp.kind === 'INSTANCE' ? instanceCount(bp) : 1;
  for (let k = 0; k < n; k++) expandSeq.push({ bp, instanceIndex: k });
}

// 跳过被 apply-switches 删除节内的蓝图条目（section 精确命中或为其子节）
const removedSecs = REMOVED && fs.existsSync(REMOVED) ? JSON.parse(fs.readFileSync(REMOVED, 'utf8')) : [];
const inRemoved = (sec) => typeof sec === 'string' && removedSecs.some((r) => sec === r || sec.startsWith(r + '.'));
const skipped = [];
const activeSeq = expandSeq.filter((item) => {
  if (inRemoved(item.bp.section)) { skipped.push(item.bp.id); return false; }
  return true;
});

function repeatColumns(bp) {
  const seg = (bp.segments || []).find((s) => s.type === 'repeat');
  return bp.kind === 'LAYOUT' ? (seg?.columns || []) : (bp.columns || []);
}

function repeatSource(bp) {
  return (bp.segments || []).find((s) => s.type === 'repeat')?.source || '';
}

function buildRowsForData(bp, modelRow, ctxRows, seqOffset = 0) {
  const columns = repeatColumns(bp);
  const mergeCols = new Set((bp.merges || []).flatMap((m) => m.columns));
  const groupKey = bp.merges?.[0]?.key || null;
  const keys = ctxRows.map((ctx) => (groupKey ? String(valueOf(ctx, groupKey) ?? '') : ''));
  const out = [];
  let groupNo = 0;
  ctxRows.forEach((ctx, i) => {
    const isStart = i === 0 || (groupKey && keys[i] !== keys[i - 1]);
    if (isStart) groupNo++;
    let row = modelRow;
    for (const col of columns) {
      if (col.type === 'seq') {
        const inMerge = mergeCols.has(col.col);
        row = replaceRow(row, col.col - 1, setCellText(cellRawsOf(row)[col.col - 1], inMerge && !isStart ? '' : String(inMerge ? groupNo : i + 1 + seqOffset)));
      } else if (col.type === 'bind') {
        const val = inMergeGroup(col.col, mergeCols) && !isStart ? '' : cellValue(ctx, col);
        row = replaceRow(row, col.col - 1, fillCellToken(cellRawsOf(row)[col.col - 1], val));
      } else if (col.type === 'text') {
        row = replaceRow(row, col.col - 1, setCellText(cellRawsOf(row)[col.col - 1], col.text || ''));
      }
    }
    // 合并列：组首 restart，组内续行 continue 且清空
    const groupSize = countGroupSize(keys, i);
    for (const c of mergeCols) {
      if (groupSize <= 1) continue;
      const idx = c - 1;
      let cell = cellRawsOf(row)[idx];
      if (!isStart) cell = setCellText(cell, '');
      row = replaceRow(row, idx, setVMerge(cell, isStart ? 'restart' : 'continue'));
    }
    out.push(row);
  });
  return out;
}

const inMergeGroup = (colNo, mergeCols) => mergeCols.has(colNo);
const countGroupSize = (keys, i) => {
  let n = 1;
  for (let k = i + 1; k < keys.length && keys[k] === keys[i]; k++) n++;
  for (let k = i - 1; k >= 0 && keys[k] === keys[i]; k--) n++;
  return n;
};

function placeholderRow(modelRow, bp, text) {
  const columns = bp.kind === 'LAYOUT' ? (repeatColumns(bp)) : (bp.columns || []);
  let row = modelRow;
  const cells = cellCrawsCount(row);
  for (const col of columns) {
    if (col.col - 1 >= cells) continue;
    // 空表占位：首列放占位文案，其余列空串（L5 设计 §3.2）
    const v = col.col === 1 ? text : '';
    row = replaceRow(row, col.col - 1, setCellText(cellRawsOf(row)[col.col - 1], v));
  }
  return row;
}
const cellCrawsCount = (rowRaw) => cellRawsOf(rowRaw).length;

function rebuildTable(tblRaw, newRows) {
  const rows = rowRawsOf(tblRaw);
  if (!rows.length) return tblRaw;
  const first = tblRaw.indexOf(rows[0]);
  const last = rows[rows.length - 1];
  const end = tblRaw.indexOf(last) + last.length;
  return tblRaw.slice(0, first) + newRows.join('') + tblRaw.slice(end);
}

function instanceRoot(bp, instanceIndex) {
  const src = repeatSource(bp);
  const alias = src.split('.')[0].replace('[]', '');
  const listName = bp.instances?.source || `${alias}s[]`;
  const list = rootValue(data, listName.replace('[]', '')) || [];
  return { [alias]: list[instanceIndex] };
}

function expandTable(tblRaw, bp, instanceIndex) {
  const isInstance = bp.kind === 'INSTANCE';
  const skippedStage = inSkippedSection(data, bp.section) || (bp.skipInput && inputSkipped(data, bp.skipInput));
  if (skippedStage && bp.kind !== 'LAYOUT') {
    if (bp.kind === 'FIXED') {
      const raw = tblRaw.replace(/\{\{(?:@\w+ )?[^}]+\}\}/g, () => escapeXml(STAGE_SKIPPED_TEXT));
      return { raw, log: { id: bp.id, kind: bp.kind, dataRows: 0, skipped: true } };
    }
    const rows = rowRawsOf(tblRaw);
    const headerN = bp.header?.rows || 0;
    const modelRow = rows[rows.length - 1];
    const headerRows = rows.slice(0, headerN);
    const fixedRows = rows.slice(headerN, rows.length - 1);
    const newRows = [placeholderRow(modelRow, bp, STAGE_SKIPPED_TEXT)];
    const out = rebuildTable(tblRaw, [...headerRows, ...fixedRows, ...newRows]);
    return { raw: out, log: { id: bp.id, kind: bp.kind, dataRows: 0, skipped: true } };
  }
  if (bp.kind === 'FIXED') {
    return { raw: applyBindings(tblRaw, bp), log: { id: bp.id, kind: bp.kind, dataRows: 0 } };
  }

  tblRaw = applyBindings(tblRaw, bp);
  const rows = rowRawsOf(tblRaw);
  const headerN = bp.header?.rows || 0;
  const modelRow = rows[rows.length - 1];
  const headerRows = rows.slice(0, headerN);
  const fixedRows = rows.slice(headerN, rows.length - 1);

  const src = repeatSource(bp);
  let ctxRows;
  if (isInstance) ctxRows = collect(instanceRoot(bp, instanceIndex), src);
  else if (src) ctxRows = collect(data, src);
  else ctxRows = [];

  const log = { id: bp.id, instance: isInstance ? instanceIndex + 1 : undefined, kind: bp.kind, dataRows: ctxRows.length, dropped: false };

  let newRows;
  if (!ctxRows.length) {
    if (bp.empty === 'drop') {
      log.dropped = true;
      return { raw: null, log };
    }
    if (bp.empty === 'keep_blank') {
      newRows = [placeholderRow(modelRow, bp, '')];
    } else {
      newRows = [placeholderRow(modelRow, bp, '【待补：暂无记录】')];
    }
  } else {
    newRows = buildRowsForData(bp, modelRow, ctxRows, fixedRows.length);
  }

  const out = rebuildTable(tblRaw, [...headerRows, ...fixedRows, ...newRows]);
  return { raw: out, log };
}

// ---------- 正文组装 ----------
const bodyStart = xml.indexOf('<w:body>') + 8;
const bodyEnd = xml.lastIndexOf('</w:body>');
const body = xml.slice(bodyStart, bodyEnd);
const head = xml.slice(0, bodyStart);
const tail = xml.slice(bodyEnd);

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

const isCaptionPara = (raw) => {
  const style = (raw.match(/<w:pStyle[^>]*w:val="([^"]*)"/) || [])[1] || '';
  return style === 'af2' || /^表\s*\d+\s*\S/.test(textOf(raw).trim());
};

const prefixCaption = (raw, prefix) => raw.replace(/(<w:t(?:\s[^>]*)?>)/, `$1${escapeXml(prefix)}`);

const outBlocks = [];
const logs = [];
let tableIdx = 0;
let tableNo = 0;
for (const b of blocks) {
  if (b.kind === 'para') { outBlocks.push({ ...b }); continue; }
  const item = activeSeq[tableIdx++];
  if (!item) { outBlocks.push({ ...b }); continue; }
  const { bp, instanceIndex } = item;
  const result = expandTable(b.raw, bp, instanceIndex);
  logs.push(result.log);
  if (result.raw === null) {
    // drop：连带删除上方题注
    const last = outBlocks[outBlocks.length - 1];
    if (last && last.kind === 'para' && isCaptionPara(last.raw)) outBlocks.pop();
    continue;
  }
  // 仅对有题注的表占用编号，封面等无题注表不占号
  const last = outBlocks[outBlocks.length - 1];
  if (last && last.kind === 'para' && isCaptionPara(last.raw)) {
    tableNo++;
    last.raw = prefixCaption(last.raw, `表${tableNo} `);
  }
  outBlocks.push({ kind: 'table', raw: result.raw });
}

fs.writeFileSync(docPath, head + outBlocks.map((x) => x.raw).join('') + tail, 'utf8');

// ---------- 打包 ----------
fs.mkdirSync(path.dirname(OUT), { recursive: true });
if (fs.existsSync(OUT)) fs.rmSync(OUT, { force: true });
const outZip = path.join(tmp, 'out.zip');
packDocx(unz, outZip);
fs.copyFileSync(outZip, OUT);

const logPath = path.join(path.dirname(OUT), 'expand-log.json');
fs.writeFileSync(logPath, JSON.stringify({ generatedAt: new Date().toISOString(), tables: logs }, null, 2), 'utf8');
fs.rmSync(tmp, { recursive: true, force: true });

const totalRows = logs.reduce((n, l) => n + l.dataRows, 0);
console.log(JSON.stringify({ out: OUT, tables: logs.length, totalDataRows: totalRows, dropped: logs.filter((l) => l.dropped).length, skippedRemovedSections: skipped }, null, 2));
