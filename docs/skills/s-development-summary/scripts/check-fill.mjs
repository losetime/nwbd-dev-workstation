#!/usr/bin/env node
/**
 * check-fill.mjs — 产物填充校验（S22，F1–F10）
 * 用法：node check-fill.mjs <filled.docx> <data.json> <provenance.json>
 * 独立回读终态产物校验，不依赖各填充步骤的中间日志；
 * 被删节由 data.switches 按 extract-schema switches.drives 推导（与 apply-switches 同口径）。
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { unpackDocx } from './zip-util.mjs';
import { inSkippedSection, inputSkipped, skippedInputList, STAGE_SKIPPED_TEXT } from './skip-util.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const [DOCX, DATA, PROV] = process.argv.slice(2);
if (!DOCX || !DATA || !PROV) {
  console.error('用法: node check-fill.mjs <filled.docx> <data.json> <provenance.json>');
  process.exit(1);
}

const tplDir = join(here, '..', 'template');
const blueprintDoc = JSON.parse(fs.readFileSync(join(tplDir, 'tables.json'), 'utf8'));
const entries = blueprintDoc.entries || [];
const contract = Object.values(JSON.parse(fs.readFileSync(join(tplDir, 'chapter-contract.json'), 'utf8')));
const schema = JSON.parse(fs.readFileSync(join(tplDir, 'extract-schema.json'), 'utf8'));
// path→token→section 反查：用于把 pending 数据路径映射到模板节号，判断是否位于被删节
const tokensDoc = JSON.parse(fs.readFileSync(join(tplDir, 'tokens.json'), 'utf8'));
const tokenSec = {};
for (const t of (tokensDoc.tokens ?? tokensDoc)) tokenSec[t.id] = t.section;
const pathToken = {};
const putPT = (t, p) => { if (Array.isArray(t)) for (const x of t) pathToken[x] = p; };
for (const x of schema.scalars) putPT(x.tokens, x.path);
for (const a of schema.arrays) {
  const ab = a.path.replace('[]', '');
  for (const f of a.fields) putPT(f.tokens, `${ab}[].${f.name}`);
  if (a.nested) {
    const nb = `${ab}[].${a.nested.path.replace('[]', '')}`;
    for (const f of a.nested.fields) putPT(f.tokens, `${nb}[].${f.name}`);
  }
}
for (const o of schema.objects) for (const f of o.fields) putPT(f.tokens, `${o.path}.${f.name}`);
for (const sec of schema.prose) for (const f of sec.fields) putPT(f.tokens, `prose.${sec.section}.${f.name}`);
for (const b of schema.bindings ?? []) pathToken[b.token] = b.path;
// 数据路径 → 模板节号：prose 路径去掉「prose.」前缀与末段字段名（节号含多段点分），其余经 token 反查
const pathSec = (k) => {
  if (k.startsWith('prose.')) {
    const body = k.slice('prose.'.length);
    const i = body.lastIndexOf('.');
    const sec = i > 0 ? body.slice(0, i) : body;
    return /^\d+(\.\d+)*$/.test(sec) ? sec : undefined;
  }
  const t = pathToken[k];
  return t ? tokenSec[t] : undefined;
};
const data = JSON.parse(fs.readFileSync(DATA, 'utf8'));
const provenance = JSON.parse(fs.readFileSync(PROV, 'utf8'));

const results = [];
const add = (id, name, pass, detail) => results.push({ id, name, pass, detail });

// ---------- 解包与基础解析 ----------
const tmp = path.join(process.env.TEMP || '/tmp', 'sds_fillchk_' + Date.now());
let xml = '';
let unzipOk = true;
try {
  fs.mkdirSync(tmp, { recursive: true });
  const zip = path.join(tmp, 't.zip');
  const unz = path.join(tmp, 'u');
  fs.copyFileSync(DOCX, zip);
  unpackDocx(zip, unz);
  xml = fs.readFileSync(path.join(unz, 'word', 'document.xml'), 'utf8');
} catch (e) {
  unzipOk = false;
}

if (!unzipOk) {
  add('F8', '结构完整', false, 'docx 解包失败或缺少 word/document.xml');
  reportAndExit();
}

const textOf = (s) => {
  let t = '';
  const re = /<w:t(?:\s[^>]*)?>([\s\S]*?)<\/w:t>/g;
  let m;
  while ((m = re.exec(s)) !== null) t += m[1];
  return t.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&').replace(/&quot;/g, '"');
};
const norm = (s) => s.replace(/\s+/g, ' ').trim();
const fullText = textOf(xml);

// 顶层块：段落（含 Heading 层级/文本、af2 题注）与表格（行/单元格）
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
const styleOf = (raw) => (raw.match(/<w:pStyle[^>]*w:val="([^"]*)"/) || [])[1] || '';
const headingLevel = (raw) => {
  const m = styleOf(raw).match(/^Heading(\d)$/);
  if (m) return Number(m[1]);
  const ol = raw.match(/<w:outlineLvl w:val="(\d)"/);
  return ol ? Number(ol[1]) + 1 : 0;
};
const headings = []; // { level, text }
const tables = []; // { rows: [[{text}...]...], captionBefore }
for (let bi = 0; bi < blocks.length; bi++) {
  const b = blocks[bi];
  if (b.kind === 'para') {
    const lvl = headingLevel(b.raw);
    if (lvl) headings.push({ level: lvl, text: norm(textOf(b.raw)) });
  } else {
    const rows = [];
    for (const rm of b.raw.matchAll(/<w:tr(?:\s[^>]*)?>[\s\S]*?<\/w:tr>/g)) {
      const cells = [];
      for (const cm of rm[0].matchAll(/<w:tc(?:\s[^>]*)?>[\s\S]*?<\/w:tc>/g)) cells.push({ text: textOf(cm[0]).trim() });
      rows.push(cells);
    }
    let captionBefore = '';
    const prev = blocks[bi - 1];
    if (prev && prev.kind === 'para' && styleOf(prev.raw) === 'af2') captionBefore = norm(textOf(prev.raw));
    tables.push({ rows, captionBefore });
  }
}

// ---------- 删节推导（与 apply-switches 同口径：开关关 → drives 中节号删除） ----------
const secIdLike = (s) => /^\d+(\.\d+)*$/.test(s);
const removedSecs = [];
for (const sw of schema.switches || []) {
  if (data.switches?.[sw.name] === false) removedSecs.push(...(sw.drives || []).filter(secIdLike));
}
const inRemoved = (sec) => typeof sec === 'string' && removedSecs.some((r) => sec === r || sec.startsWith(r + '.'));

// ---------- 数据展开工具（与 fill-tables 同逻辑） ----------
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
function instanceCount(bp) {
  const listName = (bp.instances?.source || '').replace('[]', '');
  const list = listName ? rootValue(data, listName) : null;
  return Array.isArray(list) ? list.length : (bp.instances?.count ?? 1);
}

// 期望物理表序列：过滤删节条目、跳过 drop
const expandSeq = [];
for (const bp of entries) {
  if (inRemoved(bp.section)) continue;
  const n = bp.kind === 'INSTANCE' ? instanceCount(bp) : 1;
  for (let k = 0; k < n; k++) expandSeq.push({ bp, instanceIndex: k });
}
const mapping = [];
for (const item of expandSeq) {
  const tableSkipped = inSkippedSection(data, item.bp.section) || (item.bp.skipInput && inputSkipped(data, item.bp.skipInput));
  const ctxRows = tableSkipped || item.bp.kind === 'FIXED' ? [] : rowsOf(item.bp, item.instanceIndex);
  const dropped = !tableSkipped && item.bp.kind !== 'FIXED' && ctxRows.length === 0 && item.bp.empty === 'drop';
  if (!dropped) mapping.push({ ...item, ctxRows });
}

// ---------- F1 残留占位符 ----------
{
  const hits = xml.match(/\{\{(?:@\w+ )?[^}]+\}\}/g) || [];
  add('F1', '残留占位符', hits.length === 0,
    hits.length === 0 ? 'document.xml 零残留' : `残留 ${hits.length} 处：${[...new Set(hits)].slice(0, 5).join('、')}`);
}

// ---------- F2 表格行数对齐 ----------
{
  const problems = [];
  if (tables.length !== mapping.length) problems.push(`物理表 ${tables.length} 张 ≠ 期望 ${mapping.length} 张`);
  const n = Math.min(tables.length, mapping.length);
  for (let i = 0; i < n; i++) {
    const m = mapping[i], t = tables[i], bp = m.bp;
    if (bp.kind === 'FIXED') continue;
    const headerN = bp.header?.rows || 0;
    const dataRows = t.rows.length - headerN - fixedCount(bp);
    const expected = m.ctxRows.length;
    const want = expected === 0 ? 1 : expected;
    if (dataRows !== want) problems.push(`${bp.id}${bp.kind === 'INSTANCE' ? '#' + (m.instanceIndex + 1) : ''}: 数据行 ${dataRows}≠${want}`);
  }
  add('F2', '表格行数对齐', problems.length === 0,
    problems.length === 0 ? `${mapping.length} 张物理表行数全部对齐` : `差异 ${problems.length} 处；示例=` + problems.slice(0, 6).join('；'));
}

// ---------- F3 条件节删留 ----------
{
  const problems = [];
  for (const sw of schema.switches || []) {
    const secs = (sw.drives || []).filter(secIdLike);
    const on = data.switches?.[sw.name] !== false;
    for (const sec of secs) {
      const info = contract.find((c) => c.id === sec);
      if (!info) continue;
      const hits = headings.filter((h) => h.level === info.level && norm(h.text) === norm(info.title)).length;
      if (!on && hits !== 0) problems.push(`${sec}（${info.title}）应删但出现 ${hits} 次`);
      if (on && hits !== 1) problems.push(`${sec}（${info.title}）应保留 1 次，实测 ${hits} 次`);
    }
  }
  add('F3', '条件节删留', problems.length === 0,
    problems.length === 0 ? `关章节零出现，开章节均唯一（删除 ${removedSecs.length} 节）` : problems.join('；'));
}

// ---------- F4 占位一致 ----------
{
  // 期望集：溯源 pending（文本/bindings 类）→【待补：语义名】；空数据 keep_header_pending 表 →【待补：暂无记录】
  const expected = [];
  const imageKey = (k) => k.startsWith('images.') || k.startsWith('image.');
  for (const [k, v] of Object.entries(provenance)) {
    if (v?.status !== 'pending' || imageKey(k)) continue;
    // 删节感知：pending 字段的 token 位于被删节时占位符已随节删除，不计入期望
    if (inRemoved(k.replace('[]', ''))) continue;
    const sec = pathSec(k);
    if (sec && (inRemoved(sec) || inSkippedSection(data, sec))) continue;
    if (inSkippedSection(data, k.replace('[]', ''))) continue;
    expected.push(`【待补：${k.split('.').pop().replace('[]', '')}】`);
  }
  for (const m of mapping) {
    const bp = m.bp;
    if (bp.kind === 'FIXED' || bp.empty !== 'keep_header_pending') continue;
    if (inSkippedSection(data, bp.section)) continue;
    if (bp.skipInput && inputSkipped(data, bp.skipInput)) continue;
    if (m.ctxRows.length === 0) expected.push('【待补：暂无记录】');
  }
  const actual = (fullText.match(/【待补：[^】]+】/g) || []).filter((s) => s.startsWith('【待补：') && !s.startsWith('【待补图：'));
  const tally = (arr) => { const m = new Map(); for (const x of arr) m.set(x, (m.get(x) || 0) + 1); return m; };
  const em = tally(expected), am = tally(actual);
  const problems = [];
  for (const [k, c] of em) if (am.get(k) !== c) problems.push(`期望「${k}」×${c}，实测 ×${am.get(k) || 0}`);
  for (const [k, c] of am) if (!em.has(k)) problems.push(`多出占位「${k}」×${c}`);
  add('F4', '占位一致', problems.length === 0,
    problems.length === 0 ? `占位 ${actual.length} 处与 pending 推导一一对应` : problems.join('；'));
}

// ---------- F5 图片槽 ----------
{
  const SLOTS = [
    { key: 'images.image_system_composition', caption: '系统组成图' },
    { key: 'images.image_system_architecture', caption: '系统总体架构图' }
  ];
  const problems = [];
  const drawingCount = (xml.match(/<w:drawing>/g) || []).length;
  let expectDrawings = 0;
  for (const s of SLOTS) {
    const img = rootValue(data, s.key) || {};
    const filled = img.status === 'filled' && img.path && fs.existsSync(path.resolve(path.dirname(DATA), img.path));
    const placeholderHits = (fullText.match(new RegExp(`【待补图：${s.caption}】`, 'g')) || []).length;
    const captionHits = (fullText.match(new RegExp(s.caption, 'g')) || []).length;
    if (filled) {
      expectDrawings++;
      if (placeholderHits !== 0) problems.push(`${s.caption}：已嵌入但仍见占位`);
    } else {
      if (placeholderHits !== 1) problems.push(`${s.caption}：占位 ${placeholderHits} 处≠1`);
    }
    if (captionHits < 1) problems.push(`${s.caption}：题注缺失`);
  }
  if (drawingCount < expectDrawings) problems.push(`嵌入图 ${drawingCount} 幅 < 期望 ${expectDrawings} 幅`);
  add('F5', '图片槽', problems.length === 0,
    problems.length === 0 ? `2 图槽状态正确（嵌入 ${expectDrawings}，占位 ${2 - expectDrawings}）` : problems.join('；'));
}

// ---------- F6 数值回读 ----------
{
  const bp = entries.find((e) => e.id === 'table.system_test_stats');
  const t = tables.find((x) => x.captionBefore.includes(bp?.locator?.caption || '首轮测试用例执行情况统计表'));
  const problems = [];
  if (inSkippedSection(data, '5.1.4')) {
    add('F6', '数值回读', true, '5.1.4 阶段已跳过，不校验测试统计数值');
  } else if (!t) {
    problems.push('未找到首轮测试用例执行情况统计表');
  } else {
    const cellNum = (cellRef) => {
      const m = /^R(\d+)C(\d+)$/.exec(cellRef);
      const row = t.rows[Number(m[1]) - 1];
      const txt = row?.[Number(m[2]) - 1]?.text ?? '';
      const v = Number(txt);
      return txt === '' || Number.isNaN(v) ? null : v;
    };
    const vals = {};
    for (const b of bp.bindings || []) {
      for (const tk of b.tokens || []) vals[tk.split('.').pop()] = cellNum(b.cell);
    }
    const keys = Object.keys(vals);
    const missing = keys.filter((k) => vals[k] === null);
    if (missing.length) problems.push(`数值缺失/非数字：${missing.join('、')}`);
    const sum4 = ['func_cases', 'perf_cases', 'interface_cases', 'other_cases'].reduce((a, k) => a + (vals[k] ?? 0), 0);
    if (missing.length === 0 && sum4 !== vals.total_cases) problems.push(`func+perf+interface+other=${sum4}≠total=${vals.total_cases}`);
    const sum3 = ['passed_cases', 'partial_cases', 'failed_cases'].reduce((a, k) => a + (vals[k] ?? 0), 0);
    if (missing.length === 0 && sum3 !== vals.executed_cases) problems.push(`passed+partial+failed=${sum3}≠executed=${vals.executed_cases}`);
    if (missing.length === 0 && vals.executed_cases + vals.not_executed_cases !== vals.total_cases)
      problems.push(`executed ${vals.executed_cases}+not_executed ${vals.not_executed_cases}≠total ${vals.total_cases}`);
  }
  if (!inSkippedSection(data, '5.1.4')) {
    add('F6', '数值回读', problems.length === 0,
      problems.length === 0 ? '12 个统计数值回读勾稽成立' : problems.join('；'));
  }
}

// ---------- F7 实例节数 ----------
{
  const modules = Array.isArray(data.modules) ? data.modules : [];
  const phases = Array.isArray(data.phases) ? data.phases : [];
  const problems = [];
  for (const mod of modules) {
    const hits = headings.filter((h) => h.level === 3 && h.text === norm(mod.name ?? '')).length;
    if (hits !== 1) problems.push(`模块「${mod.name}」H3 标题 ${hits} 次≠1`);
  }
  const phaseHits = headings.filter((h) => h.level === 4 && /^第[一二三四五六七八九十]+阶段研制进度检查$/.test(h.text)).length;
  if (phaseHits !== phases.length) problems.push(`阶段节 ${phaseHits} 节≠phases ${phases.length} 节`);
  add('F7', '实例节数', problems.length === 0,
    problems.length === 0 ? `模块节 ${modules.length}、阶段节 ${phases.length} 与数据一致` : problems.join('；'));
}

// ---------- F8 结构完整 ----------
{
  const problems = [];
  const pairs = [['w:p', /<w:p\b/g, /<\/w:p>/g, /<w:p\b[^>]*\/>/g], ['w:tbl', /<w:tbl>/g, /<\/w:tbl>/g, null], ['w:tr', /<w:tr\b/g, /<\/w:tr>/g, /<w:tr\b[^>]*\/>/g], ['w:tc', /<w:tc\b/g, /<\/w:tc>/g, /<w:tc\b[^>]*\/>/g]];
  for (const [name, openRe, closeRe, selfCloseRe] of pairs) {
    let o = (xml.match(openRe) || []).length;
    if (selfCloseRe) o -= (xml.match(selfCloseRe) || []).length;
    const c = (xml.match(closeRe) || []).length;
    if (o !== c) problems.push(`${name} 开闭不配平：${o}/${c}`);
  }
  // V 类标题齐全：实例节标题含 token 或属实例收缩区的条目按数据展开后期望，超出实例数的跳过
  const modules = Array.isArray(data.modules) ? data.modules : [];
  const phases = Array.isArray(data.phases) ? data.phases : [];
  const vChapters = contract.filter((c) => c.class === 'V' && !inRemoved(c.id));
  const missing = [];
  for (const c of vChapters) {
    let expectTitle = c.title;
    if (expectTitle.includes('{{module.name}}')) {
      const idx = Number(c.id.split('.').pop()) - 1;
      if (idx >= modules.length) continue;
      expectTitle = modules[idx]?.name ?? expectTitle;
    } else if (/^5\.4\.1\.\d+$/.test(c.id) && /阶段研制进度检查$/.test(expectTitle)) {
      const idx = Number(c.id.split('.').pop()) - 1;
      if (idx >= phases.length) continue;
    }
    const hits = headings.filter((h) => h.level === c.level && norm(h.text) === norm(expectTitle)).length;
    if (hits === 0) missing.push(`${c.id} ${expectTitle}`);
  }
  if (missing.length) problems.push(`V 类标题缺失 ${missing.length} 处：${missing.slice(0, 5).join('、')}`);
  add('F8', '结构完整', problems.length === 0,
    problems.length === 0 ? `zip/XML 完整，V 类标题齐全（${vChapters.length} 条）` : problems.join('；'));
}

// ---------- F9 关键标识回读 ----------
{
  const segs = [data.org?.code_prefix, data.meta?.project?.code, data.meta?.system?.short, data.doc?.type_code]
    .map((v) => (typeof v === 'string' ? v.trim() : ''));
  const expected = segs.join('-');
  const problems = [];
  const cover = tables[0];
  const coverVals = [...new Set((cover?.rows || []).flat().map((c) => c.text).filter((t) => /^NW-[A-Z0-9-]+$/.test(t)))];
  if (coverVals.length !== 1) problems.push(`封面编号格命中 ${coverVals.length} 个不同值：${coverVals.join('、') || '无'}`);
  else if (coverVals[0] !== expected) problems.push(`封面编号 ${coverVals[0]} ≠ ${expected}`);
  const m = fullText.match(/文档标识号[：:]\s*([A-Z0-9-]+)/);
  if (!m) problems.push('未找到「文档标识号」及其值');
  else if (m[1] !== expected) problems.push(`文档标识号 ${m[1]} ≠ ${expected}`);
  for (const v of [coverVals[0], m?.[1]].filter(Boolean)) {
    if (v.split('-').length !== 4) problems.push(`编号段数异常（应 4 段）：${v}`);
  }
  add('F9', '关键标识回读', problems.length === 0,
    problems.length === 0 ? `封面编号与文档标识号均为 ${expected}` : problems.join('；'));
}

// ---------- F10 标题大纲级别（与模板 V9 同口径） ----------
{
  const paras = xml.match(/<w:p(?:\s[^>]*)?>[\s\S]*?<\/w:p>/g) || [];
  let headingCount = 0, bad = 0;
  for (const p of paras) {
    let lvl = 0;
    // HeadingN 样式场景
    const hm = p.match(/<w:pStyle w:val="Heading([1-4])"\/>/);
    if (hm) lvl = Number(hm[1]);
    // outlineLvl 场景（Word 自动编号）
    const ol = p.match(/<w:outlineLvl w:val="(\d)"\/>/);
    if (!lvl && ol) lvl = Number(ol[1]) + 1;
    if (!lvl || lvl > 4) continue;
    headingCount++;
    if (hm) {
      // HeadingN 必须有匹配的 outlineLvl
      const om = p.match(/<w:outlineLvl w:val="(\d+)"\/>/);
      if (!om || Number(om[1]) !== lvl - 1) bad++;
    } else {
      // outlineLvl 场景：必须能映射到正确层级
      if (ol && Number(ol[1]) !== lvl - 1) bad++;
    }
  }
  add('F10', '标题大纲级别', headingCount > 0 && bad === 0,
    bad === 0 ? `${headingCount} 个标题 outlineLvl 全部显式且正确` : `${bad}/${headingCount} 个标题 outlineLvl 缺失或与级别不符`);
}

// ---------- F11 阶段跳过附录 ----------
{
  const skipped = skippedInputList(data).filter((item) => item && String(item.key || '').trim());
  if (skipped.length) {
    const problems = [];
    if (!fullText.includes('附录A 阶段执行情况')) problems.push('缺少“附录A 阶段执行情况”');
    for (const item of skipped) {
      const title = String(item.title || item.key || '').trim();
      if (title && !fullText.includes(title)) problems.push(`附录缺少跳过项：${title}`);
    }
    if (!fullText.includes(STAGE_SKIPPED_TEXT)) problems.push('正文未写入阶段跳过说明');
    add('F11', '阶段跳过附录', problems.length === 0,
      problems.length === 0 ? `附录已汇总 ${skipped.length} 项跳过输入，正文已标注阶段跳过` : problems.join('；'));
  }
}

reportAndExit();

function reportAndExit() {
  const allPass = results.every((r) => r.pass);
  const report = { generatedAt: new Date().toISOString(), docx: path.resolve(DOCX), pass: allPass, results };
  const outPath = join(here, '..', 'verify', 'check-fill-report.json');
  fs.mkdirSync(path.dirname(outPath), { recursive: true });
  fs.writeFileSync(outPath, JSON.stringify(report, null, 2), 'utf8');
  console.log(`===== check-fill（F1–F10）=====`);
  for (const r of results) console.log(`${r.pass ? '通过' : '不通过'}  ${r.id} ${r.name}：${r.detail}`);
  console.log(`结论：${allPass ? '通过' : '不通过'}；报告：${outPath}`);
  if (typeof tmp !== 'undefined' && fs.existsSync(tmp)) fs.rmSync(tmp, { recursive: true, force: true });
  process.exit(allPass ? 0 : 1);
}
