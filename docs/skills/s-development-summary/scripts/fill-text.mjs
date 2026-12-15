#!/usr/bin/env node
/**
 * fill-text.mjs — 文本类 token 填充（run 77 - 8 实例节 token、cell 6、para 1、heading 跳过 module.name）
 * 用法：node fill-text.mjs <in.docx> <data.json> <provenance.json> <out.docx>
 * 规则：数据有值 → 原位替换；溯源 pending → 「【待补：语义名】」；既无值又无 pending → 契约违例报错。
 * 跳过：fill-instances.mjs 负责的 token（module.name 与实例节内 8 个 auto.*）。
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { unpackDocx, packDocx } from './zip-util.mjs';
import { inSkippedSection, STAGE_SKIPPED_TEXT } from './skip-util.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const [SRC, DATA, PROV, OUT, REMOVED] = process.argv.slice(2);
if (!SRC || !DATA || !PROV || !OUT) {
  console.error('用法: node fill-text.mjs <in.docx> <data.json> <provenance.json> <out.docx> [removed.json]');
  process.exit(1);
}
// removed.json：apply-switches 实际删除的节号清单；删节节内的 token 不参与填充，也不因占位符消失而报错
const removedSecs = REMOVED && fs.existsSync(REMOVED) ? JSON.parse(fs.readFileSync(REMOVED, 'utf8')) : [];
const inRemoved = (sec) => typeof sec === 'string' && removedSecs.some((r) => sec === r || sec.startsWith(r + '.'));

const schema = JSON.parse(fs.readFileSync(join(here, '..', 'template', 'extract-schema.json'), 'utf8'));
const tokensDoc = JSON.parse(fs.readFileSync(join(here, '..', 'template', 'tokens.json'), 'utf8'));
const tokenList = tokensDoc.tokens ?? tokensDoc;
const data = JSON.parse(fs.readFileSync(DATA, 'utf8'));
const provenance = JSON.parse(fs.readFileSync(PROV, 'utf8'));

// ---------- token → 数据路径映射 ----------
const tokenMap = {};
const put = (t, p) => { if (Array.isArray(t)) for (const x of t) tokenMap[x] = p; };
for (const x of schema.scalars) put(x.tokens, x.path);
for (const a of schema.arrays) {
  const ab = a.path.replace('[]', '');
  for (const f of a.fields) put(f.tokens, `${ab}[].${f.name}`);
  if (a.nested) {
    const nb = `${ab}[].${a.nested.path.replace('[]', '')}`;
    for (const f of a.nested.fields) put(f.tokens, `${nb}[].${f.name}`);
  }
}
for (const o of schema.objects) for (const f of o.fields) put(f.tokens, `${o.path}.${f.name}`);
for (const sec of schema.prose) for (const f of sec.fields) put(f.tokens, `prose.${sec.section}.${f.name}`);
for (const b of schema.bindings ?? []) tokenMap[b.token] = b.path;

// fill-instances.mjs 负责的 token（实例节标题与节内叙述段）
const INSTANCE_HANDLED = new Set([
  'module.name',
  'auto.s521.text051', 'auto.s522.text052', 'auto.s523.text053', 'auto.s524.text054',
  'auto.s5411.text058', 'auto.s5411.text059', 'auto.s5411.date060', 'auto.s5412.date061'
]);

// ---------- 取值 ----------
function get(obj, pathStr) {
  let cur = obj;
  for (const seg of pathStr.split('.')) {
    if (cur == null || typeof cur !== 'object') return undefined;
    cur = cur[seg];
  }
  return cur;
}
function proseGet(p) { // p = prose.<section>.<field>，section 含点号，field 为末段
  const field = p.split('.').pop();
  const section = p.slice('prose.'.length, -(field.length + 1));
  return data.prose?.[section]?.[field];
}
function valueOf(tokenId, dataPath) {
  if (tokenId === 'meta.system.name_with_short') {
    const n = data.meta?.system?.name, s = data.meta?.system?.short;
    return n && s ? `${n}(${s})` : undefined;
  }
  if (/^list\.system_goal\.\d+$/.test(tokenId)) {
    const idx = Number(tokenId.split('.').pop()) - 1;
    const arr = data.prose?.['4']?.system_goals;
    return Array.isArray(arr) ? arr[idx] : undefined;
  }
  if (dataPath.startsWith('prose.')) return proseGet(dataPath);
  return get(data, dataPath);
}
function semanticName(tokenId, dataPath) {
  const src = dataPath || tokenId;
  return src.split('.').pop().replace('[]', '');
}

// ---------- XML 工具 ----------
const escapeXml = (s) => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
const escapeRe = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

// ---------- 解包 ----------
const tmp = path.join(process.env.TEMP || '/tmp', 'sds_text_' + Date.now());
fs.mkdirSync(tmp, { recursive: true });
const zip = path.join(tmp, 't.zip');
const unz = path.join(tmp, 'u');
fs.copyFileSync(SRC, zip);
unpackDocx(zip, unz);
const docPath = path.join(unz, 'word', 'document.xml');
let xml = fs.readFileSync(docPath, 'utf8');

// ---------- 填充 ----------
const filled = [], placeholders = [], errors = [], skipped = [];
for (const tok of tokenList) {
  // table-cell：同一 token 可能既出现在表格绑定格（fill-tables 已落值），也出现在正文 run
  if (!['run', 'cell', 'para', 'heading', 'table-cell'].includes(tok.scope)) continue;
  const id = tok.id;
  if (INSTANCE_HANDLED.has(id)) { skipped.push(id); continue; }
  // 删节节内的 token：S2 已随节删除，跳过取值与占位符查找
  if (inRemoved(tok.section)) { skipped.push(id); continue; }
  const dataPath = tokenMap[id];
  if (!dataPath) {
    // table-cell 中的结构占位（如 table.cover.version）由 fill-tables 按蓝图落值
    if (tok.scope === 'table-cell') continue;
    errors.push(`${id}：无数据映射`);
    continue;
  }

  let value = valueOf(id, dataPath);
  const isPending = provenance[dataPath]?.status === 'pending';
  if (inSkippedSection(data, tok.section)) {
    value = STAGE_SKIPPED_TEXT;
  } else if ((value === undefined || value === null || value === '') && isPending) {
    value = `【待补：${semanticName(id, dataPath)}】`;
    placeholders.push(id);
  } else if (value === undefined || value === null || value === '') {
    errors.push(`${id}（${dataPath}）：无值且无 pending 记录，契约违例`);
    continue;
  }

  const re = new RegExp(`\\{\\{(?:@\\w+ )?${escapeRe(id)}\\}\\}`, 'g');
  const hits = (xml.match(re) ?? []).length;
  if (hits === 0) {
    // table-cell 占位符可能已被 fill-tables 落值，此处无需报错
    if (tok.scope === 'table-cell') continue;
    errors.push(`${id}：docx 中未找到占位符`);
    continue;
  }
  xml = xml.replace(re, escapeXml(String(value)));
  filled.push(id);
}

fs.writeFileSync(docPath, xml, 'utf8');

// ---------- 打包 ----------
fs.mkdirSync(path.dirname(OUT), { recursive: true });
if (fs.existsSync(OUT)) fs.rmSync(OUT, { force: true });
const outZip = path.join(tmp, 'out.zip');
packDocx(unz, outZip);
fs.copyFileSync(outZip, OUT);
fs.rmSync(tmp, { recursive: true, force: true });

console.log(`填充：${filled.length}，占位：${placeholders.length}，跳过（fill-instances）：${skipped.length}，错误：${errors.length}`);
if (placeholders.length) console.log(`占位明细：${placeholders.join('、')}`);
if (errors.length) {
  console.log('错误明细：');
  for (const e of errors) console.log(`  - ${e}`);
  process.exit(1);
}
console.log(`产出：${OUT}`);
