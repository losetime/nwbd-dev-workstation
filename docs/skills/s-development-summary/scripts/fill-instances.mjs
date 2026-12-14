import fs from 'node:fs';
import path from 'node:path';
import { unpackDocx, packDocx } from './zip-util.mjs';

// 用法：node fill-instances.mjs <template.docx> <mock.json> <out.docx>
// 功能：按 modules[]/phases[] 数量调整 5.2.x 模块节与 5.4.1.x 阶段节（删多余、复制末节），
//       并替换节内标题、描述段、阶段正文三段与 af2 题注；表格留待 fill-tables.mjs 展开。
const [SRC, MOCK, OUT] = process.argv.slice(2);
if (!SRC || !MOCK || !OUT) {
  console.error('用法: node fill-instances.mjs <template.docx> <mock.json> <out.docx>');
  process.exit(1);
}

const tmp = path.join(process.env.TEMP || '/tmp', 'sds_inst_' + Date.now());
fs.mkdirSync(tmp, { recursive: true });
const zip = path.join(tmp, 't.zip');
const unz = path.join(tmp, 'u');
fs.copyFileSync(SRC, zip);
unpackDocx(zip, unz);
const docPath = path.join(unz, 'word', 'document.xml');
const xml = fs.readFileSync(docPath, 'utf8');

const data = JSON.parse(fs.readFileSync(MOCK, 'utf8'));
const modules = Array.isArray(data.modules) ? data.modules : [];
const phases = Array.isArray(data.phases) ? data.phases : [];

// ---------- XML 工具 ----------
const escapeXml = (s) => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
const textOf = (s) => {
  let t = '';
  const re = /<w:t(?:\s[^>]*)?>([\s\S]*?)<\/w:t>/g;
  let m;
  while ((m = re.exec(s)) !== null) t += m[1];
  return t.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&').replace(/&quot;/g, '"');
};
const styleOf = (raw) => (raw.match(/<w:pStyle[^>]*w:val="([^"]*)"/) || [])[1] || '';
const headingLevel = (raw) => {
  const m = styleOf(raw).match(/^Heading(\d)$/);
  if (m) return Number(m[1]);
  // outlineLvl 场景：Word 自动编号无 Heading 样式
  const ol = raw.match(/<w:outlineLvl w:val="(\d)"/);
  return ol ? Number(ol[1]) + 1 : 0;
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

// 段落整段文本替换：保留首个 run 的格式，其余 run 文本清空
function setParaText(raw, text) {
  let done = false;
  return raw.replace(/<w:t(?:\s[^>]*)?>[\s\S]*?<\/w:t>/g, () => {
    if (!done) {
      done = true;
      return `<w:t xml:space="preserve">${escapeXml(text)}</w:t>`;
    }
    return '<w:t xml:space="preserve"></w:t>';
  });
}

// ---------- body 块化 ----------
const bodyStart = xml.indexOf('<w:body>') + 8;
const bodyEnd = xml.lastIndexOf('</w:body>');
const body = xml.slice(bodyStart, bodyEnd);
const head = xml.slice(0, bodyStart);
const tail = xml.slice(bodyEnd);

function splitBlocks(bodyStr) {
  const blocks = [];
  let i = 0;
  while (i < bodyStr.length) {
    const cands = [];
    for (const tag of ['w:tbl', 'w:p']) {
      const re = new RegExp(`<${tag}(?:\\s[^>]*)?>`, 'g');
      re.lastIndex = i;
      const m = re.exec(bodyStr);
      if (m) cands.push({ tag, index: m.index });
    }
    if (!cands.length) break;
    cands.sort((a, b) => a.index - b.index);
    const first = cands[0];
    const end = findBlockEnd(bodyStr, first.index, first.tag);
    blocks.push({ kind: first.tag === 'w:tbl' ? 'table' : 'para', raw: bodyStr.slice(first.index, end) });
    i = end;
  }
  return blocks;
}

const blocks = splitBlocks(body);

// ---------- 节定位 ----------
const isModuleHeading = (b) => b.kind === 'para' && headingLevel(b.raw) === 3 && textOf(b.raw).trim() === '{{module.name}}';
const isPhaseHeading = (b) => b.kind === 'para' && headingLevel(b.raw) === 4 && /^第[一二三四五六七八九十]+阶段研制进度检查$/.test(textOf(b.raw).trim());

function findSections(blockArr, isStart, endLevels) {
  const starts = [];
  blockArr.forEach((b, i) => { if (isStart(b)) starts.push(i); });
  return starts.map((s) => {
    let e = blockArr.length;
    for (let j = s + 1; j < blockArr.length; j++) {
      const b = blockArr[j];
      if (b.kind === 'para' && endLevels.includes(headingLevel(b.raw))) { e = j; break; }
    }
    return { start: s, end: e };
  });
}

// ---------- 数量调整（先调靠后的阶段节，再调靠前的模块节，避免索引偏移） ----------
function adjustSections(blockArr, secs, targetCount) {
  const before = secs.length;
  // 删除多余节（从后往前删，前面节索引不受影响）
  while (secs.length > targetCount) {
    const sec = secs.pop();
    blockArr.splice(sec.start, sec.end - sec.start);
  }
  // 复制末节补足（深拷贝块 raw 字符串）
  if (secs.length && secs.length < targetCount) {
    const tplStart = secs[secs.length - 1].start;
    const tplEnd = secs[secs.length - 1].end;
    const tpl = blockArr.slice(tplStart, tplEnd).map((b) => ({ ...b }));
    while (secs.length < targetCount) {
      const last = secs[secs.length - 1];
      const insertAt = last.end;
      blockArr.splice(insertAt, 0, ...tpl.map((b) => ({ ...b })));
      secs.push({ start: insertAt, end: insertAt + tpl.length });
    }
  }
  return before;
}

let phaseSecs = findSections(blocks, isPhaseHeading, [2, 3, 4]);
const phaseBefore = phaseSecs.length;
adjustSections(blocks, phaseSecs, phases.length);

let moduleSecs = findSections(blocks, isModuleHeading, [2, 3]);
const moduleBefore = moduleSecs.length;
adjustSections(blocks, moduleSecs, modules.length);

// ---------- 内容替换（调整后重新定位） ----------
phaseSecs = findSections(blocks, isPhaseHeading, [2, 3, 4]);
moduleSecs = findSections(blocks, isModuleHeading, [2, 3]);

function fillModuleSection(blockArr, sec, mod) {
  let descDone = false;
  for (let j = sec.start; j < sec.end; j++) {
    const b = blockArr[j];
    if (b.kind === 'table') continue;
    const lvl = headingLevel(b.raw);
    const text = textOf(b.raw).trim();
    if (lvl === 3) { b.raw = setParaText(b.raw, mod.name ?? ''); continue; }
    if (styleOf(b.raw) === 'af2') { b.raw = setParaText(b.raw, `${mod.name ?? ''}功能需求一览表`); continue; }
    // 描述段：节内首个普通段（固定段「包含以下功能需求：」保留不动）
    if (!descDone && lvl === 0 && text !== '包含以下功能需求：') {
      b.raw = setParaText(b.raw, mod.description ?? '');
      descDone = true;
    }
  }
}

function fillPhaseSection(blockArr, sec, ph) {
  const ord = ph.ordinal_cn ?? '';
  for (let j = sec.start; j < sec.end; j++) {
    const b = blockArr[j];
    if (b.kind === 'table') continue;
    const lvl = headingLevel(b.raw);
    const text = textOf(b.raw).trim();
    if (lvl === 4) { b.raw = setParaText(b.raw, `第${ord}阶段研制进度检查`); continue; }
    if (styleOf(b.raw) === 'af2') { b.raw = setParaText(b.raw, `第${ord}阶段研制计划情况表`); continue; }
    if (/^第[一二三四五六七八九十]+阶段：/.test(text)) {
      b.raw = setParaText(b.raw, `第${ord}阶段：${ph.date_range ?? ''}`);
      continue;
    }
    if (/^本阶段主要研制内容包含：/.test(text)) {
      b.raw = setParaText(b.raw, `本阶段主要研制内容包含：${ph.content_summary ?? ''}`);
      continue;
    }
    if (/^第[一二三四五六七八九十]+阶段项目组检查时间：/.test(text)) {
      b.raw = setParaText(b.raw, `第${ord}阶段项目组检查时间：${ph.check_date ?? ''}`);
      continue;
    }
    // 固定段（「本项目…如下表所示。」）保留不动
  }
}

moduleSecs.forEach((sec, i) => fillModuleSection(blocks, sec, modules[i] || {}));
phaseSecs.forEach((sec, i) => fillPhaseSection(blocks, sec, phases[i] || {}));

// ---------- 写回与打包 ----------
fs.writeFileSync(docPath, head + blocks.map((x) => x.raw).join('') + tail, 'utf8');

fs.mkdirSync(path.dirname(OUT), { recursive: true });
if (fs.existsSync(OUT)) fs.rmSync(OUT, { force: true });
const outZip = path.join(tmp, 'out.zip');
packDocx(unz, outZip);
fs.copyFileSync(outZip, OUT);

const log = {
  generatedAt: new Date().toISOString(),
  modules: { before: moduleBefore, after: moduleSecs.length, titles: modules.map((m) => m.name) },
  phases: { before: phaseBefore, after: phaseSecs.length, titles: phases.map((p) => `第${p.ordinal_cn}阶段研制进度检查`) }
};
const logPath = path.join(path.dirname(OUT), 'instance-log.json');
fs.writeFileSync(logPath, JSON.stringify(log, null, 2), 'utf8');
fs.rmSync(tmp, { recursive: true, force: true });

console.log(JSON.stringify({ out: OUT, modules: log.modules, phases: log.phases }, null, 2));
