import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { unpackDocx, packDocx } from './zip-util.mjs';

// 参数：node build-template.mjs <样例docx> <输出目录>
const SRC = process.argv[2];
const OUT = process.argv[3];
if (!SRC || !OUT) {
  console.error('用法: node build-template.mjs <样例docx> <输出目录>');
  process.exit(1);
}
fs.mkdirSync(OUT, { recursive: true });

// ---------- 解包 ----------
const WORK = path.join(OUT, '_work');
if (fs.existsSync(WORK)) fs.rmSync(WORK, { recursive: true, force: true });
fs.mkdirSync(WORK, { recursive: true });
const zipCopy = path.join(WORK, 'sample.zip');
fs.copyFileSync(SRC, zipCopy);
unpackDocx(zipCopy, path.join(WORK, 'unz'));
const docPath = path.join(WORK, 'unz', 'word', 'document.xml');
const xml = fs.readFileSync(docPath, 'utf8');

// ---------- 工具 ----------
const getAttr = (tag, name) => {
  const m = tag.match(new RegExp(name + '="([^"]*)"'));
  return m ? m[1] : null;
};
const textOf = (s) => {
  let t = '';
  const re = /<w:t(?:\s[^>]*)?>([\s\S]*?)<\/w:t>/g;
  let m;
  while ((m = re.exec(s)) !== null) t += m[1];
  return t;
};
const unescapeXml = (s) => s.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&').replace(/&quot;/g, '"').replace(/&apos;/g, "'");
const escapeXml = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

function findBlockEnd(s, startIdx, tagName) {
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
}

// ---------- 段落解析 ----------
function parseParagraph(p) {
  const pPrM = p.match(/<w:pPr>[\s\S]*?<\/w:pPr>/);
  const pPr = pPrM ? pPrM[0] : '';
  const styleTag = pPr.match(/<w:pStyle[^>]*>/);
  const style = styleTag ? getAttr(styleTag[0], 'w:val') : null;
  const numPrM = pPr.match(/<w:numPr>[\s\S]*?<\/w:numPr>/);
  let numId = null, ilvl = null;
  if (numPrM) {
    const n = numPrM[0];
    const nt = n.match(/<w:numId[^>]*>/); if (nt) numId = getAttr(nt[0], 'w:val');
    const lt = n.match(/<w:ilvl[^>]*>/); if (lt) ilvl = getAttr(lt[0], 'w:val');
  }
  const runs = [];
  const rRe = /<w:r(?:\s[^>]*)?>[\s\S]*?<\/w:r>/g;
  let rm;
  while ((rm = rRe.exec(p)) !== null) {
    const raw = rm[0];
    const rPrM = raw.match(/<w:rPr>[\s\S]*?<\/w:rPr>/);
    const rPr = rPrM ? rPrM[0] : '';
    const cM = rPr.match(/<w:color w:val="([^"]*)"/);
    const t = unescapeXml(textOf(raw));
    runs.push({
      start: rm.index, end: rm.index + raw.length, raw, rPr,
      color: cM ? cM[1] : null, text: t
    });
  }
  return { style, numId, ilvl, pPr, runs, text: runs.map(r => r.text).join('') };
}

const BLUE = '0070C0', RED = 'FF0000', DARKRED = 'EE0000', WHITE = 'FFFFFF';
const isColored = (c, set) => c && set.includes(c);

// ---------- 正文扫描 ----------
const bodyStart = xml.indexOf('<w:body>') + 8;
const bodyEnd = xml.lastIndexOf('</w:body>');
const body = xml.slice(bodyStart, bodyEnd);
const head = xml.slice(0, bodyStart);
const tail = xml.slice(bodyEnd);

const blocks = [];
{
  let i = 0;
  while (i < body.length) {
    const candidates = [];
    for (const tag of ['w:tbl', 'w:p']) {
      const re = new RegExp(`<${tag}(?:\\s[^>]*)?>`, 'g');
      re.lastIndex = i;
      const m = re.exec(body);
      if (m) candidates.push({ tag, index: m.index });
    }
    if (!candidates.length) break;
    candidates.sort((a, b) => a.index - b.index);
    const first = candidates[0];
    const end = findBlockEnd(body, first.index, first.tag);
    blocks.push({ kind: first.tag === 'w:tbl' ? 'table' : 'para', start: first.index, end, raw: body.slice(first.index, end) });
    i = end;
  }
}

// ---------- 章节上下文 ----------
const SECTION_TITLES = {};
let currentSection = '0';
const blockInfo = [];
for (const b of blocks) {
  if (b.kind === 'para') {
    const p = parseParagraph(b.raw);
    const lvl = p.numId === '20' && p.ilvl ? Number(p.ilvl) : 0;
    if (lvl >= 1 && lvl <= 4) {
      // 章节号由编号渲染，这里用出现顺序推一个稳定标识
      const key = `h${blockInfo.filter(x => x.kind === 'heading').length + 1}`;
      currentSection = key;
      SECTION_TITLES[key] = p.text.trim();
      blockInfo.push({ kind: 'heading', level: lvl, title: p.text.trim(), para: p });
    } else {
      blockInfo.push({ kind: 'para', para: p });
    }
  } else {
    blockInfo.push({ kind: 'table' });
  }
}

// 为章节分配可读编号（依据标题层级顺序）
{
  const counters = [0, 0, 0, 0];
  let hi = 0;
  for (const bi of blockInfo) {
    if (bi.kind !== 'heading') continue;
    const lv = bi.level;
    counters[lv - 1]++;
    for (let k = lv; k < 4; k++) counters[k] = 0;
    bi.number = counters.slice(0, lv).filter((_, i) => i < lv).join('.');
    for (let k = 0; k < lv; k++) if (!counters[k]) counters[k] = counters[k] || 0;
    hi++;
  }
  // 修正：上面写法在层级跳跃时会丢父级，改为标准累加
  const cnt = [0, 0, 0, 0];
  for (const bi of blockInfo) {
    if (bi.kind !== 'heading') continue;
    const lv = bi.level;
    cnt[lv - 1]++;
    for (let k = lv; k < 4; k++) cnt[k] = 0;
    bi.number = cnt.slice(0, lv).join('.');
  }
}

// ---------- 剥离清单与 Token ----------
const blueNotes = [];
const sampleNotes = [];
const tokens = [];
let tokenSeq = 0;
const makeId = (section, kind) => `auto.s${section.replace(/\./g, '')}.${kind}${String(++tokenSeq).padStart(3, '0')}`;
const kindOf = (t) => {
  if (/^\d{4}年|\d{4}[-.]\d{1,2}/.test(t)) return 'date';
  if (/^[\d.]+(万行|个|份|人|天|小时|%)?$/.test(t.trim())) return 'num';
  return 'text';
};

const OVERRIDES = {
  'XXX项目': 'meta.project.name',
  '25HT022ZBBZ': 'meta.project.code',
  'XXX应用系统': 'meta.system.name',
  'NW-25HT022-ZBBZ-SDSR': 'meta.doc.id',
  '公开': 'meta.doc.classification',
  'V1.0': 'meta.doc.version',
  'CFC': 'meta.doc.status',
  '陕西诺维北斗信息科技股份有限公司': 'org.developer',
  '系统总体架构图': 'image.system_architecture'
};

// 机械命名 → 语义命名（按文档顺序的稳定 auto id 对应，S4b）
const SEMANTIC_BY_AUTO = {
  'auto.s11.text001': 'meta.project.code',
  'auto.s11.text002': 'meta.system.short',
  'auto.s11.text003': 'meta.system.name_with_short',
  'auto.s11.text004': 'meta.system.short',
  'auto.s12.text005': 'text.system_overview',
  'auto.s12.text006': 'text.system_positioning',
  'auto.s12.text007': 'org.customer',
  'auto.s12.text008': 'org.user',
  'auto.s12.text009': 'org.developer.contact',
  'auto.s12.text010': 'org.thirdparty',
  'auto.s3.date011': 'text.task_source',
  'auto.s4.text012': 'text.software_overview',
  'auto.s4.text013': 'list.system_goal.1',
  'auto.s4.text014': 'list.system_goal.2',
  'auto.s4.text015': 'list.system_goal.3',
  'auto.s4.text016': 'list.system_goal.4',
  'auto.s4.text017': 'text.system_composition',
  'auto.s4.text018': 'image.system_composition',
  'auto.s51.date019': 'date.phase.overall',
  'auto.s51.text020': 'meta.project.name',
  'auto.s51.text021': 'list.phase.name',
  'auto.s511.date022': 'text.phase_requirement',
  'auto.s511.date023': 'text.phase_requirement_review',
  'auto.s511.text024': 'text.phase_requirement_docs',
  'auto.s512.date025': 'text.phase_design',
  'auto.s512.date026': 'text.phase_design_review',
  'auto.s512.text027': 'num.review_attendees',
  'auto.s512.text028': 'text.phase_design_report',
  'auto.s513.date029': 'text.phase_develop',
  'auto.s513.num030': 'num.year',
  'auto.s513.text031': 'enum.version_internal',
  'auto.s514.date032': 'text.phase_test_plan',
  'auto.s514.date033': 'text.phase_test_plan_review',
  'auto.s514.text034': 'text.phase_test_plan_review_detail',
  'auto.s514.date035': 'text.phase_test',
  'auto.s515.date036': 'date.phase_prototype_done',
  'auto.s515.date037': 'text.phase_prototype_review',
  'auto.s515.text038': 'text.phase_prototype_report',
  'auto.s516.date039': 'date.phase_deploy',
  'auto.s516.date040': 'text.phase_deploy',
  'auto.s517.date041': 'date.phase_thirdparty',
  'auto.s517.text042': 'text.phase_thirdparty_contract',
  'auto.s517.text043': 'org.thirdparty_a.name',
  'auto.s517.text044': 'org.thirdparty_a.qual1',
  'auto.s517.text045': 'org.thirdparty_a.qual2',
  'auto.s517.text046': 'org.thirdparty_a.qual3',
  'auto.s517.text047': 'org.thirdparty_a.qual4',
  'auto.s517.text048': 'org.thirdparty_a.qual5',
  'auto.s517.text049': 'org.thirdparty_a.capability',
  'auto.s517.text050': 'org.thirdparty_b.name',
  'auto.s517.text051': 'org.thirdparty_b.qual1',
  'auto.s517.text052': 'org.thirdparty_b.qual2',
  'auto.s517.text053': 'org.thirdparty_b.qual3',
  'auto.s517.text054': 'org.thirdparty_b.qual4',
  'auto.s517.text055': 'org.thirdparty_b.qual5',
  'auto.s517.text056': 'org.thirdparty_b.capability',
  'auto.s517.text057': 'org.thirdparty_c.name',
  'auto.s517.text058': 'org.thirdparty_c.qual1',
  'auto.s517.text059': 'org.thirdparty_c.qual2',
  'auto.s517.text060': 'org.thirdparty_c.qual3',
  'auto.s517.text061': 'org.thirdparty_c.qual4',
  'auto.s517.text062': 'org.thirdparty_c.qual5',
  'auto.s517.text063': 'org.thirdparty_c.qual6',
  'auto.s517.text064': 'org.thirdparty_c.capability',
  'auto.s517.text065': 'org.thirdparty.selected',
  'auto.s517.date066': 'date.phase_thirdparty_test',
  'auto.s518.date067': 'date.phase_acceptance_start',
  'auto.s518.date068': 'date.phase_acceptance_end',
  'auto.s518.text069': 'org.thirdparty.selected',
  'auto.s519.text070': 'date.phase_integration',
  'auto.s52.text071': 'meta.system.name',
  'auto.s52.text072': 'list.function.name',
  'auto.s521.text073': 'text.module.1',
  'auto.s522.text074': 'text.module.2',
  'auto.s523.text075': 'text.module.3',
  'auto.s524.text076': 'text.module.4',
  'auto.s53.text077': 'meta.project.name',
  'auto.s53.text078': 'text.design_basis',
  'auto.s541.text079': 'meta.system.name',
  'auto.s5411.text080': 'date.phase1.range',
  'auto.s5411.text081': 'list.phase.modules1',
  'auto.s5411.date082': 'date.phase1.checkpoint',
  'auto.s5412.date083': 'date.phase2.checkpoint',
  'auto.s542.text084': 'meta.system.name',
  'auto.s55.text085': 'text.integration_modules',
  'auto.s551.text086': 'meta.system.name',
  'auto.s56.text087': 'meta.system.name',
  'auto.s561.text088': 'meta.system.name',
  'auto.s57.text089': 'text.csci_hwci_intro',
  'auto.s571.text090': 'meta.system.name',
  'auto.s58.text091': 'meta.system.name',
  'auto.s73.text092': 'text.issue_tracking_doc',
  'auto.s73.num093': 'num.issue_count',
  'auto.s81.num094': 'num.tech_issue_count',
  'auto.s81.text095': 'text.tech_issue_breakdown',
  'auto.s92.text096': 'enum.vcs_tool',
  'auto.s93.text097': 'text.version_history_design',
  'auto.s93.text098': 'text.version_history_code',
  'auto.s112.text099': 'text.thirdparty_conclusion',
  'auto.s131.text100': 'meta.system.name',
  'auto.s132.text101': 'text.module_verification',
  'auto.s133.text102': 'meta.system.name'
};

function registerToken(scope, section, sample, location, extra = {}) {
  const trimmed = sample.trim();
  const autoId = OVERRIDES[trimmed] || makeId(section, kindOf(trimmed));
  const id = SEMANTIC_BY_AUTO[autoId] || autoId;
  const { anchor, ...rest } = extra;
  const tk = { id, scope, section, sample: trimmed, location, anchor: anchor || { before: '', after: '' }, provisional: id.startsWith('auto.'), ...rest };
  tokens.push(tk);
  return tk.id;
}

// ---------- 段落转换 ----------
// 生成 token 的字符属性：沿用原 run 的字体字号，只把颜色改为红色便于审阅
function tokenRPr(baseRPr) {
  let rPr = (baseRPr || '').replace(/<w:color[^>]*\/>/g, '');
  if (!rPr) return '<w:rPr><w:color w:val="FF0000"/></w:rPr>';
  if (/<\/w:rPr>/.test(rPr)) return rPr.replace('</w:rPr>', '<w:color w:val="FF0000"/></w:rPr>');
  return '<w:rPr><w:color w:val="FF0000"/></w:rPr>';
}
// 段落标记的字符属性不保留彩色
const cleanPPr = (s) => (s || '').replace(/<w:color w:val="(?:FF0000|EE0000|0070C0|FFFFFF)"\/>/g, '');
let sectionCursor = '0';
const headingNumbers = new Map();
for (const bi of blockInfo) {
  if (bi.kind !== 'heading') continue;
  headingNumbers.set(bi.number, bi);
}
let blockIdx = 0;
let headingIdx = 0;

function transformParagraph(raw, ctx) {
  const p = parseParagraph(raw);
  const textRuns = p.runs.filter(r => r.text.trim() !== '');
  const colors = [...new Set(textRuns.map(r => r.color || 'none'))];

  // 整段蓝/白：剥离；若该段承载分节符则保留段落壳，避免丢失页面设置
  if (textRuns.length && textRuns.every(r => isColored(r.color, [BLUE, WHITE]))) {
    const note = { section: ctx.section, anchor: ctx.anchor, text: p.text.trim() };
    if (textRuns.every(r => r.color === WHITE)) sampleNotes.push(note);
    else blueNotes.push(note);
    if (/<w:sectPr/.test(raw)) return `<w:p>${cleanPPr(p.pPr)}</w:p>`;
    return '';
  }

  const isHeading = p.numId === '20' && p.ilvl && Number(p.ilvl) >= 1 && Number(p.ilvl) <= 4;
  // 题注判定兼顾样式与文本：样例中个别表题样式缺失，仅以「表 N 标题」文本出现
  const isTableCaption = p.style === 'af2' || /^表\s*\d+\s*\S/.test(p.text.trim());
  const isFigureCaption = p.style === 'af0' || /^图\s*\d+\s*\S/.test(p.text.trim());

  // 暗红整段：图槽或条件段
  const hasDarkRed = textRuns.some(r => r.color === DARKRED);
  if (hasDarkRed && textRuns.every(r => isColored(r.color, [DARKRED, null]))) {
    const t = p.text.trim();
    if (/架构图图片/.test(t)) {
      registerToken('image', ctx.section, '系统总体架构图', ctx.anchor, { slot: 'image.system_architecture' });
      const base = (p.runs.find(r => r.color === DARKRED) || p.runs[0] || {}).rPr;
      return `<w:p>${cleanPPr(p.pPr)}<w:r>${tokenRPr(base)}<w:t xml:space="preserve">{{@image image.system_architecture}}</w:t></w:r></w:p>`;
    }
    const id = registerToken('para', ctx.section, t, ctx.anchor, { conditional: true });
    const base = (p.runs.find(r => r.color === DARKRED) || p.runs[0] || {}).rPr;
    return `<w:p>${cleanPPr(p.pPr)}<w:r>${tokenRPr(base)}<w:t xml:space="preserve">{{@para ${id}}}</w:t></w:r></w:p>`;
  }

  // 逐 run 处理
  let out = '';
  let cursor = 0;
  let charPos = 0;
  let redStart = 0;
  let redBuffer = [];
  const flushRed = () => {
    if (!redBuffer.length) return '';
    const sample = redBuffer.map(r => r.text).join('');
    const baseRPr = redBuffer[0].rPr;
    const anchor = {
      before: p.text.slice(Math.max(0, redStart - 12), redStart),
      after: p.text.slice(charPos, charPos + 12)
    };
    let id;
    if (ctx.headingModule) {
      id = 'module.name';
    } else if (ctx.inCell) {
      id = `table.${ctx.tableId}.r${ctx.row}.c${ctx.col}`;
    } else if (/图图片$/.test(sample.trim())) {
      id = registerToken('image', ctx.section, sample, ctx.anchor, { anchor });
      redBuffer = [];
      return `<w:r>${tokenRPr(baseRPr)}<w:t xml:space="preserve">{{@image ${id}}}</w:t></w:r>`;
    } else {
      id = registerToken('run', ctx.section, sample, ctx.anchor, { anchor });
    }
    if (!tokens.find(t => t.id === id)) {
      tokens.push({ id, scope: ctx.headingModule ? 'heading' : (ctx.inCell ? 'cell' : 'run'), section: ctx.section, sample, location: ctx.anchor, anchor, provisional: id.startsWith('auto.') });
    }
    redBuffer = [];
    return `<w:r>${tokenRPr(baseRPr)}<w:t xml:space="preserve">{{${ctx.inCell ? '@cell ' : ''}${id}}}</w:t></w:r>`;
  };

  for (const r of p.runs) {
    out += raw.slice(cursor, r.start);
    cursor = r.end;
    if (r.color === BLUE) {
      if (r.text.trim()) blueNotes.push({ section: ctx.section, anchor: ctx.anchor, text: r.text.trim() });
      charPos += r.text.length;
      continue;
    }
    if (r.color === WHITE) {
      if (r.text.trim()) sampleNotes.push({ section: ctx.section, anchor: ctx.anchor, text: r.text.trim() });
      charPos += r.text.length;
      continue;
    }
    if (r.color === RED || r.color === DARKRED) {
      if (!redBuffer.length) redStart = charPos;
      redBuffer.push(r);
      charPos += r.text.length;
      continue;
    }
    // 普通 run：若与红色缓冲相邻，先落红
    if (redBuffer.length) out += flushRed();
    out += r.raw;
    charPos += r.text.length;
  }
  if (redBuffer.length) out += flushRed();
  out += raw.slice(cursor);

  // 段落标记的字符属性中不保留任何彩色，避免残留
  out = out.replace(/(<w:pPr>[\s\S]*?<\/w:pPr>)/, (m) => cleanPPr(m));

  // 标题样式归一并保留编号；大纲级别显式声明——显式 outlineLvl 是导航与目录的唯一真源，
  // 不依赖样式隐含级别或样例作者习惯（样例不规范是常态）
  if (isHeading) {
    const level = Number(p.ilvl);
    const headingStyle = `Heading${level}`;
    if (/<w:pStyle[^>]*\/>/.test(out)) {
      out = out.replace(/<w:pStyle[^>]*\/>/, `<w:pStyle w:val="${headingStyle}"/>`);
    } else {
      out = out.replace('<w:pPr>', `<w:pPr><w:pStyle w:val="${headingStyle}"/>`);
    }
    const lvlTag = `<w:outlineLvl w:val="${level - 1}"/>`;
    const idx = out.indexOf('<w:pPr>');
    const end = out.indexOf('</w:pPr>', idx);
    if (idx >= 0 && end > idx) {
      let pPr = out.slice(idx, end + 8).replace(/<w:outlineLvl[^>]*\/>/, '');
      const rPrIdx = pPr.indexOf('<w:rPr>');
      // w:pPr 子元素有顺序要求，outlineLvl 必须位于段落字符属性 rPr 之前
      pPr = rPrIdx >= 0 ? pPr.slice(0, rPrIdx) + lvlTag + pPr.slice(rPrIdx) : pPr.replace('</w:pPr>', lvlTag + '</w:pPr>');
      out = out.slice(0, idx) + pPr + out.slice(end + 8);
    }
  }

  // 表题、图题去掉字面编号，并统一题注样式
  if (isTableCaption || isFigureCaption) {
    const plain = p.text.trim();
    const stripped = isTableCaption ? plain.replace(/^表\s*\d+\s*/, '') : plain.replace(/^图\s*\d+\s*/, '');
    if (stripped !== plain) {
      out = rebuildSingleRun(out, p, stripped);
    }
    out = ensureParagraphStyle(out, isTableCaption ? 'af2' : 'af0');
  }
  return out;
}

// 确保段落带有指定样式；缺失 pPr 时补建
function ensureParagraphStyle(rawParagraph, style) {
  if (/<w:pStyle[^>]*\/>/.test(rawParagraph)) {
    return rawParagraph.replace(/<w:pStyle[^>]*\/>/, `<w:pStyle w:val="${style}"/>`);
  }
  if (/<w:pPr>/.test(rawParagraph)) {
    return rawParagraph.replace('<w:pPr>', `<w:pPr><w:pStyle w:val="${style}"/>`);
  }
  return rawParagraph.replace(/^(<w:p[^>]*>)/, `$1<w:pPr><w:pStyle w:val="${style}"/></w:pPr>`);
}

// 用单个 run 重建段落文本，保留原段落属性与首个 run 的字符属性
function rebuildSingleRun(rawParagraph, parsed, newText) {
  const pPrM = rawParagraph.match(/<w:pPr>[\s\S]*?<\/w:pPr>/);
  const pPr = pPrM ? pPrM[0] : '';
  const firstRPr = parsed.runs.length ? parsed.runs[0].rPr : '';
  return `<w:p>${pPr}<w:r>${firstRPr}<w:t xml:space="preserve">${escapeXml(newText)}</w:t></w:r></w:p>`;
}

// ---------- 表格蓝图规范化（S9） ----------
const TABLES_FILE = path.join(OUT, 'tables.json');
const BLUEPRINTS = fs.existsSync(TABLES_FILE)
  ? (JSON.parse(fs.readFileSync(TABLES_FILE, 'utf8')).entries || [])
  : [];

const rowNumOf = (cell) => Number((String(cell).match(/^R(\d+)/) || [])[1] || 0);
const reEscape = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

function patternToRegex(p) {
  return new RegExp('^' + p.split(/\{\{[^}]+\}\}/g).map(reEscape).join('.+') + '$');
}
function sectionPatternRe(p) {
  return new RegExp('^' + p.split('.').map((x) => (x === '*' ? '\\d+' : reEscape(x))).join('\\.') + '$');
}

function matchBlueprint(caption, section) {
  const cap = (caption || '').replace(/^表\s*\d+\s*/, '').trim();
  if (!cap && section === '5.1.5') return BLUEPRINTS.find((b) => b.id === 'table.review_release') || null;
  for (const bp of BLUEPRINTS) {
    if (bp.kind === 'LAYOUT') continue;
    if (bp.kind === 'INSTANCE') {
      if (!sectionPatternRe(bp.instances.sectionPattern).test(section)) continue;
      if (patternToRegex(bp.caption.pattern).test(cap)) return bp;
    } else if (cap && bp.caption.pattern === cap) {
      return bp;
    }
  }
  return null;
}

function ensureToken(id, scope, section, extra = {}) {
  if (tokens.find((t) => t.id === id)) return;
  tokens.push({
    id, scope, section, sample: '', location: section,
    anchor: { before: '', after: '' }, provisional: false, ...extra
  });
}

function splitTable(raw) {
  const open = (raw.match(/^<w:tbl[^>]*>/) || ['<w:tbl>'])[0];
  const tblPr = (raw.match(/<w:tblPr>[\s\S]*?<\/w:tblPr>/) || [''])[0];
  const tblGrid = (raw.match(/<w:tblGrid>[\s\S]*?<\/w:tblGrid>/) || [''])[0];
  const rows = [];
  const re = /<w:tr(?:\s[^>]*)?>[\s\S]*?<\/w:tr>/g;
  let m;
  while ((m = re.exec(raw)) !== null) rows.push(m[0]);
  return { open, tblPr, tblGrid, rows };
}

function splitRow(rowRaw) {
  const open = (rowRaw.match(/^<w:tr[^>]*>/) || ['<w:tr>'])[0];
  const trPr = (rowRaw.match(/<w:trPr>[\s\S]*?<\/w:trPr>/) || [''])[0];
  const cells = [];
  const re = /<w:tc(?:\s[^>]*)?>[\s\S]*?<\/w:tc>/g;
  let m;
  while ((m = re.exec(rowRaw)) !== null) cells.push(m[0]);
  return { open, trPr, cells };
}

function cellParts(cellRaw) {
  const open = (cellRaw.match(/^<w:tc[^>]*>/) || ['<w:tc>'])[0];
  const tcPrRaw = (cellRaw.match(/<w:tcPr>[\s\S]*?<\/w:tcPr>/) || [''])[0];
  const tcPr = tcPrRaw.replace(/<w:vMerge[^>]*\/>/g, '');
  const inner = cellRaw.slice(open.length, cellRaw.lastIndexOf('</w:tc>')).replace(/<w:tcPr>[\s\S]*?<\/w:tcPr>/, '');
  const para = (cellRaw.match(/<w:p(?:\s[^>]*)?>[\s\S]*?<\/w:p>/) || [''])[0];
  const pPr = cleanPPr((para.match(/<w:pPr>[\s\S]*?<\/w:pPr>/) || [''])[0]);
  const run = (para.match(/<w:r(?:\s[^>]*)?>[\s\S]*?<\/w:r>/) || [''])[0];
  const rPr = (run.match(/<w:rPr>[\s\S]*?<\/w:rPr>/) || [''])[0].replace(/<w:color[^>]*\/>/g, '');
  return { open, tcPr, inner, pPr, rPr };
}

function makeParagraph(cellRaw, parts) {
  const { pPr, rPr } = cellParts(cellRaw);
  const runs = parts.map((pt) => {
    const text = pt.token
      ? (pt.cell === false ? `{{${pt.token}}}` : `{{@cell ${pt.token}}}`)
      : pt.text;
    return `<w:r>${rPr}<w:t xml:space="preserve">${escapeXml(text)}</w:t></w:r>`;
  }).join('');
  return `<w:p>${pPr}${runs}</w:p>`;
}

function rebuildCell(cellRaw, paragraphXml) {
  const { open, tcPr } = cellParts(cellRaw);
  return `${open}${tcPr}${paragraphXml}</w:tc>`;
}

// 补齐单元格四边框线：封面大表表级 inside=none，修改记录区需显式声明
function ensureCellBorders(cellRaw, sz = '6') {
  const borders = ['top', 'left', 'bottom', 'right']
    .map((s) => `<w:${s} w:val="single" w:sz="${sz}" w:space="0" w:color="auto"/>`)
    .join('');
  const tcBorders = `<w:tcBorders>${borders}</w:tcBorders>`;
  if (/<w:tcBorders>[\s\S]*?<\/w:tcBorders>/.test(cellRaw)) {
    return cellRaw.replace(/<w:tcBorders>[\s\S]*?<\/w:tcBorders>/, tcBorders);
  }
  if (/<\/w:tcPr>/.test(cellRaw)) return cellRaw.replace('</w:tcPr>', `${tcBorders}</w:tcPr>`);
  return cellRaw.replace(/^(<w:tc(?:\s[^>]*)?>)/, `$1<w:tcPr>${tcBorders}</w:tcPr>`);
}

function bindingParts(b, section) {
  const parts = [];
  if (b.text && /\{[a-z0-9_.]+\}/.test(b.text)) {
    for (const seg of b.text.split(/(\{[a-z0-9_.]+\})/)) {
      const m = seg.match(/^\{([a-z0-9_.]+)\}$/);
      if (m) {
        ensureToken(m[1], 'run', section);
        parts.push({ token: m[1], cell: false });
      } else if (seg) {
        parts.push({ text: seg });
      }
    }
  } else {
    for (const id of b.tokens || []) {
      ensureToken(id, 'table-cell', section);
      parts.push({ token: id, cell: false });
    }
  }
  return parts;
}

function applyBindings(rowRaw, bindings, ctx) {
  const { open, trPr, cells } = splitRow(rowRaw);
  for (const b of bindings) {
    const idx = Number((b.cell.match(/^R\d+C(\d+)$/) || [])[1] || 0) - 1;
    if (idx < 0 || idx >= cells.length) continue;
    cells[idx] = rebuildCell(cells[idx], makeParagraph(cells[idx], bindingParts(b, ctx.section)));
  }
  return `${open}${trPr}${cells.join('')}</w:tr>`;
}

function buildRowByColumns(rowRaw, columns, bp, ctx, fixedCount) {
  const { open, trPr, cells } = splitRow(rowRaw);
  const nextCells = columns.map((c) => {
    const idx = c.col - 1;
    if (idx < 0 || idx >= cells.length) return null;
    let parts;
    if (c.type === 'seq') {
      parts = [{ text: String(fixedCount + 1) }];
    } else if (c.type === 'text') {
      parts = [{ text: c.text }];
    } else {
      const token = `${bp.id}.${c.key}`;
      ensureToken(token, 'table-cell', ctx.section, { tableId: bp.id, column: c.key });
      parts = [];
      if (c.prefix) parts.push({ text: c.prefix });
      parts.push({ token });
      if (c.suffix) parts.push({ text: c.suffix });
    }
    return rebuildCell(cells[idx], makeParagraph(cells[idx], parts));
  }).filter(Boolean);
  return `${open}${trPr}${nextCells.join('')}</w:tr>`;
}

function renumberFirstCell(rowRaw, n) {
  const { open, trPr, cells } = splitRow(rowRaw);
  if (!cells.length) return rowRaw;
  cells[0] = rebuildCell(cells[0], makeParagraph(cells[0], [{ text: String(n) }]));
  return `${open}${trPr}${cells.join('')}</w:tr>`;
}

function replaceCellText(rowRaw, colIdx, text) {
  const { open, trPr, cells } = splitRow(rowRaw);
  if (colIdx >= cells.length) return rowRaw;
  cells[colIdx] = rebuildCell(cells[colIdx], makeParagraph(cells[colIdx], [{ text }]));
  return `${open}${trPr}${cells.join('')}</w:tr>`;
}

function stripRowVMerge(rowRaw) {
  const { open, trPr, cells } = splitRow(rowRaw);
  return `${open}${trPr}${cells.map((c) => rebuildCell(c, (c.match(/<w:p(?:\s[^>]*)?>[\s\S]*?<\/w:p>/) || ['<w:p/>'])[0])).join('')}</w:tr>`;
}

function assembleTable(t, rows) {
  let tblPr = t.tblPr;
  if (/<w:tblStyle[^>]*\/>/.test(tblPr)) {
    tblPr = tblPr.replace(/<w:tblStyle[^>]*\/>/, '<w:tblStyle w:val="affff3"/>');
  } else if (tblPr) {
    tblPr = tblPr.replace('<w:tblPr>', '<w:tblPr><w:tblStyle w:val="affff3"/>');
  } else {
    tblPr = '<w:tblPr><w:tblStyle w:val="affff3"/></w:tblPr>';
  }
  return `${t.open}${tblPr}${t.tblGrid}${rows.join('')}</w:tbl>`;
}

function buildTeamRoles(t, bp, ctx) {
  const bindingOf = (cell) => bp.bindings.find((b) => b.cell === cell);
  const header = t.rows[0];
  const leader = t.rows[1];
  const tester = t.rows[2];
  const config = t.rows[4];
  const quality = t.rows[5];
  const rows = [];
  rows.push(applyBindings(leader, [bindingOf('R2C3')], ctx));
  rows.push(applyBindings(stripRowVMerge(tester), [bindingOf('R3C3')], ctx));
  rows.push(applyBindings(stripRowVMerge(config), [bindingOf('R4C3')], ctx));
  rows.push(applyBindings(stripRowVMerge(quality), [bindingOf('R5C3')], ctx));
  let dev = replaceCellText(leader, 0, '开发人员');
  dev = replaceCellText(dev, 1, '按任务分工完成软件设计、编码和单元测试，记录并修复缺陷。');
  dev = replaceCellText(dev, 3, '-');
  rows.push(applyBindings(dev, [bindingOf('R6C3')], ctx));
  return assembleTable(t, [header, ...rows]);
}

function normalizeTable(raw, bp, ctx) {
  const t = splitTable(raw);

  if (bp.kind === 'LAYOUT') {
    let rows = t.rows.map((r, i) => {
      const bs = bp.bindings.filter((b) => rowNumOf(b.cell) === i + 1);
      return bs.length ? applyBindings(r, bs, ctx) : r;
    });
    const rep = bp.segments.find((s) => s.type === 'repeat');
    if (rep) {
      const fixed = bp.segments.filter((s) => s.type === 'fixed').flatMap((s) => s.rows || []);
      const start = Math.max(...fixed, 0) + 1;
      const model = buildRowByColumns(t.rows[start - 1], rep.columns, bp, ctx, fixed.length);
      rows = rows.slice(0, start);
      rows[start - 1] = model;
    }
    if (bp.id === 'table.cover') {
      // 第 13–16 行为文件修改记录区，表级 inside=none，需逐格补边框
      for (let i = 12; i <= 15 && i < rows.length; i++) {
        rows[i] = rows[i].replace(/<w:tc(?:\s[^>]*)?>[\s\S]*?<\/w:tc>/g, (cell) => ensureCellBorders(cell));
      }
    }
    return assembleTable(t, rows);
  }

  if (bp.kind === 'FIXED') {
    if (bp.id === 'table.team_roles') return buildTeamRoles(t, bp, ctx);
    const rows = t.rows.map((r, i) => {
      const bs = bp.bindings.filter((b) => rowNumOf(b.cell) === i + 1);
      return bs.length ? applyBindings(r, bs, ctx) : r;
    });
    return assembleTable(t, rows);
  }

  const headerN = bp.header.rows;
  const header = t.rows.slice(0, headerN);
  const fixedNums = new Set(bp.segments.filter((s) => s.type === 'fixed').flatMap((s) => s.rows || []));
  let fixedRows = [];
  let modelSource = null;
  for (let i = headerN; i < t.rows.length; i++) {
    if (fixedNums.has(i + 1)) fixedRows.push(t.rows[i]);
    else if (!modelSource) modelSource = t.rows[i];
  }
  if (!modelSource) modelSource = t.rows[headerN] || t.rows[t.rows.length - 1];
  if (bp.id === 'table.reference_docs') fixedRows = fixedRows.map((r, i) => renumberFirstCell(r, i + 1));
  const model = buildRowByColumns(modelSource, bp.columns, bp, ctx, fixedRows.length);
  return assembleTable(t, [...header, ...fixedRows, model]);
}

function captionParagraph(text) {
  return `<w:p><w:pPr><w:pStyle w:val="af2"/></w:pPr><w:r><w:t xml:space="preserve">${escapeXml(text)}</w:t></w:r></w:p>`;
}

// ---------- 表格转换 ----------
function transformTable(raw, ctx) {
  let tableSeq = ctx.tableIndex;
  let rowIdx = 0;
  let out = raw.replace(/<w:tr(?:\s[^>]*)?>[\s\S]*?<\/w:tr>/g, (rowRaw) => {
    rowIdx++;
    let colIdx = 0;
    const newRow = rowRaw.replace(/<w:tc(?:\s[^>]*)?>[\s\S]*?<\/w:tc>/g, (cellRaw) => {
      colIdx++;
      let newCell = cellRaw.replace(/<w:p(?:\s[^>]*)?>[\s\S]*?<\/w:p>/g, (paraRaw) => {
        return transformParagraph(paraRaw, {
          section: ctx.section, anchor: `表${tableSeq}-R${rowIdx}C${colIdx}`,
          inCell: true, tableId: `t${tableSeq}`, row: rowIdx, col: colIdx
        }) || '<w:p/>';
      });
      return newCell;
    });
    return newRow;
  });
  return out;
}

// ---------- 主循环 ----------
let outBody = '';
let lastAnchor = '';
let curSection = '0';
let tableIndex = 0;
let consumed = 0;
// 漏网标题登记：文本呈编号模式却未挂编号列表的段落，静默降级为正文会丢失大纲级别与目录条目
const unmappedHeadings = [];

for (let i = 0; i < blocks.length; i++) {
  const b = blocks[i];
  const bi = blockInfo[i];
  if (bi && bi.kind === 'heading') {
    curSection = bi.number;
    headingIdx++;
  }
  if (b.kind === 'para') {
    const p = parseParagraph(b.raw);
    const anchor = lastAnchor || SECTION_TITLES[curSection] || '';
    const isModuleHeading = bi && bi.kind === 'heading' && /^5\.2\.\d+$/.test(curSection);
    const replaced = transformParagraph(b.raw, { section: curSection, anchor, headingModule: isModuleHeading });
    outBody += replaced;
    const t = p.text.trim();
    // 排除目录域缓存条目：TOC 样式、或「编号+题名+页码」以数字结尾
    const isTocEntry = /^TOC/.test(p.style || '') || /\d{1,3}$/.test(t);
    if (bi && bi.kind !== 'heading' && !p.numId && t.length > 0 && t.length < 40
      && /^\d+(\.\d+)+\s+\S/.test(t) && !/^(表|图)\s*\d+/.test(t) && !isTocEntry) {
      unmappedHeadings.push(`${curSection}: ${t}`);
    }
    if (t) lastAnchor = t.slice(0, 40);
  } else {
    tableIndex++;
    let caption = '';
    const prev = blocks[i - 1];
    if (prev && prev.kind === 'para') {
      const pp = parseParagraph(prev.raw);
      if (pp.style === 'af2' || /^表\s*\d+\s*\S/.test(pp.text.trim())) caption = pp.text.trim();
    }
    const bp = tableIndex === 1 ? BLUEPRINTS.find((x) => x.id === 'table.cover') : matchBlueprint(caption, curSection);
    if (bp && bp.id === 'table.review_release' && !caption) {
      outBody += captionParagraph(bp.title);
    }
    const normalized = bp ? normalizeTable(b.raw, bp, { section: curSection }) : b.raw;
    outBody += transformTable(normalized, { section: curSection, tableIndex });
  }
  consumed = b.end;
}
// 末块之后的尾部内容（如正文级 sectPr）必须原样接回
outBody += body.slice(consumed);

// 文档编号收敛为单一 token：四段拼接只允许在数据侧完成，模板内不再保留分段占位。
// 占位符可能被拆到多个 run，必须在段落文本层面识别后重建段落。
function collapseDocIdentifier(xmlStr) {
  // 兼容样例原文与已 token 化后的段落文本
  const idRe = /NW-(?:\{\{[^}]+\}\}|[A-Z0-9]+)-(?:\{\{[^}]+\}\}|[A-Z0-9]+)-SDSR/;
  return xmlStr.replace(/<w:p(?:\s[^>]*)?>[\s\S]*?<\/w:p>/g, (p) => {
    const text = textOf(p);
    const m = text.match(idRe);
    if (!m) return p;
    const pPr = (p.match(/<w:pPr>[\s\S]*?<\/w:pPr>/) || [''])[0];
    const run = (p.match(/<w:r(?:\s[^>]*)?>[\s\S]*?<\/w:r>/) || [''])[0];
    const rPr = (run.match(/<w:rPr>[\s\S]*?<\/w:rPr>/) || [''])[0];
    const before = text.slice(0, m.index);
    const after = text.slice(m.index + m[0].length);
    const mkRun = (t) => `<w:r>${rPr}<w:t xml:space="preserve">${escapeXml(t)}</w:t></w:r>`;
    return `<w:p>${pPr}${before ? mkRun(before) : ''}${mkRun('{{meta.doc.identifier}}')}${after ? mkRun(after) : ''}</w:p>`;
  });
}
const newXml = collapseDocIdentifier(head + outBody + tail);
fs.writeFileSync(docPath, newXml, 'utf8');

// 目录域缓存需在 Word 打开时重算
const settingsPath = path.join(WORK, 'unz', 'word', 'settings.xml');
if (fs.existsSync(settingsPath)) {
  let settings = fs.readFileSync(settingsPath, 'utf8');
  if (!settings.includes('w:updateFields')) {
    settings = settings.replace('</w:settings>', '<w:updateFields w:val="true"/></w:settings>');
    fs.writeFileSync(settingsPath, settings, 'utf8');
  }
}

// ---------- 章节契约 ----------
const SECTION_SPEC = {
  '1': { c: 'C' },
  '1.1': { c: 'V', f: 'prose', s: ['合同', '需求规格说明封面'], fb: 'pending', min: 60 },
  '1.2': { c: 'V', f: 'mixed', s: ['需求规格说明 1.2'], fb: 'pending', min: 120, t: ['表1 软件规模一览表'] },
  '1.3': { c: 'F', f: 'prose', s: ['模板固定'], fb: 'keep', min: 0 },
  '2': { c: 'V', f: 'table', s: ['合同附件', '开发计划'], fb: 'pending', min: 0, t: ['软件研制依据文档表'] },
  '3': { c: 'V', f: 'prose', s: ['合同', '中标通知'], fb: 'generic', min: 60 },
  '4': { c: 'V', f: 'mixed', s: ['需求规格说明 1.2', '设计说明'], fb: 'pending', min: 120, t: ['系统组成图'] },
  '5': { c: 'C' },
  '5.1': { c: 'V', f: 'mixed', s: ['开发计划', '会议纪要'], fb: 'pending', min: 100, t: ['表4 软件研发过程表'] },
  '5.1.1': { c: 'V', f: 'mixed', s: ['评审记录', '会议纪要'], fb: 'pending', min: 80, t: ['表5 需求规格说明评审意见闭环表'] },
  '5.1.2': { c: 'V', f: 'mixed', s: ['评审记录'], fb: 'pending', min: 80, t: ['表6 系统设计评审意见闭环表'] },
  '5.1.3': { c: 'V', f: 'mixed', s: ['测试记录', '开发计划'], fb: 'pending', min: 60, t: ['表7 系统自测试情况说明表'] },
  '5.1.4': { c: 'V', f: 'mixed', s: ['测试报告'], fb: 'pending', min: 60, t: ['表8 首轮测试用例执行情况统计表'] },
  '5.1.5': { c: 'V', f: 'mixed', s: ['评审记录'], fb: 'pending', min: 60, t: ['系统出厂审核评审意见闭环表'] },
  '5.1.6': { c: 'N', f: 'prose', s: ['部署记录'], fb: 'drop', min: 40 },
  '5.1.7': { c: 'N', f: 'mixed', s: ['第三方测评报告', '合同'], fb: 'drop', min: 60, t: ['第三方测评机构调研情况说明表'] },
  '5.1.8': { c: 'V', f: 'prose', s: ['验收记录'], fb: 'pending', min: 40 },
  '5.1.9': { c: 'N', f: 'prose', s: ['集成记录', '合同'], fb: 'drop', min: 40 },
  '5.2': { c: 'C', repeat: { source: 'modules[]', titleField: 'name' } },
  '5.2.x': { c: 'V', f: 'mixed', s: ['需求规格说明对应章节'], fb: 'pending', min: 80, t: ['功能需求一览表'] },
  '5.3': { c: 'V', f: 'mixed', s: ['设计说明'], fb: 'generic', min: 150, t: ['系统总体架构图'] },
  '5.4': { c: 'C' },
  '5.4.1': { c: 'V', f: 'prose', s: ['开发计划'], fb: 'generic', min: 60 },
  '5.4.1.x': { c: 'V', f: 'mixed', s: ['开发计划', '周报'], fb: 'pending', min: 60, t: ['阶段研制计划情况表'] },
  '5.4.2': { c: 'V', f: 'prose', s: ['测试说明'], fb: 'generic', min: 60 },
  '5.4.2.1': { c: 'F', f: 'list', s: ['模板固定'], fb: 'keep', min: 0 },
  '5.4.2.2': { c: 'F', f: 'prose', s: ['模板固定'], fb: 'keep', min: 0 },
  '5.4.2.3': { c: 'V', f: 'mixed', s: ['测试计划'], fb: 'generic', min: 40, t: ['系统单元测试计划表'] },
  '5.5': { c: 'C' },
  '5.5.1': { c: 'F', f: 'list', s: ['模板固定'], fb: 'keep', min: 0 },
  '5.5.2': { c: 'F', f: 'list', s: ['模板固定'], fb: 'keep', min: 0 },
  '5.5.3': { c: 'V', f: 'mixed', s: ['测试计划'], fb: 'generic', min: 40, t: ['系统单元与集成测试计划表'] },
  '5.6': { c: 'C' },
  '5.6.1': { c: 'F', f: 'list', s: ['模板固定'], fb: 'keep', min: 0 },
  '5.6.2': { c: 'F', f: 'list', s: ['模板固定'], fb: 'keep', min: 0 },
  '5.6.3': { c: 'V', f: 'mixed', s: ['测试计划'], fb: 'generic', min: 40, t: ['系统CSCI合格性测试计划表'] },
  '5.7': { c: 'N', f: 'mixed', s: ['硬件配置项', '合同'], fb: 'drop', min: 60, t: ['系统CSCI/HWCI集成和测试计划表'] },
  '5.7.1': { c: 'F', f: 'list', s: ['模板固定'], fb: 'keep', min: 0 },
  '5.7.2': { c: 'F', f: 'list', s: ['模板固定'], fb: 'keep', min: 0 },
  '5.7.3': { c: 'V', f: 'mixed', s: ['测试计划'], fb: 'generic', min: 40, t: ['系统CSCI/HWCI集成和测试计划表'] },
  '5.8': { c: 'N', f: 'prose', s: ['第三方报告', '验收'], fb: 'drop', min: 60 },
  '6': { c: 'C' },
  '6.1': { c: 'V', f: 'mixed', s: ['质量记录'], fb: 'pending', min: 60, t: ['表19 质量控制解决情况表'] },
  '6.2': { c: 'V', f: 'prose', s: ['问题报告单'], fb: 'generic', min: 80 },
  '7': { c: 'C' },
  '7.1': { c: 'V', f: 'mixed', s: ['项目组名单'], fb: 'generic', min: 60, t: ['表20 项目组成员'] },
  '7.2': { c: 'F', f: 'prose', s: ['模板固定'], fb: 'keep', min: 0 },
  '7.3': { c: 'V', f: 'mixed', s: ['评审记录'], fb: 'pending', min: 80, t: ['表21 评审记录表'] },
  '8': { c: 'C' },
  '8.1': { c: 'V', f: 'mixed', s: ['问题报告单'], fb: 'pending', min: 60, t: ['表22 技术问题解决记录表'] },
  '8.2': { c: 'V', f: 'prose', s: ['问题报告单'], fb: 'generic', min: 80 },
  '9': { c: 'C' },
  '9.1': { c: 'V', f: 'prose', s: ['配置管理计划'], fb: 'generic', min: 60 },
  '9.2': { c: 'V', f: 'prose', s: ['配置管理记录'], fb: 'generic', min: 60 },
  '9.3': { c: 'V', f: 'prose', s: ['配置状态记录'], fb: 'generic', min: 60 },
  '10': { c: 'C' },
  '10.1': { c: 'F', f: 'prose', s: ['模板固定'], fb: 'keep', min: 0 },
  '10.2': { c: 'F', f: 'prose', s: ['模板固定'], fb: 'keep', min: 0 },
  '10.3': { c: 'F', f: 'prose', s: ['模板固定'], fb: 'keep', min: 0 },
  '11': { c: 'C' },
  '11.1': { c: 'V', f: 'prose', s: ['需求规格说明指标章节'], fb: 'pending', min: 80 },
  '11.2': { c: 'V', f: 'mixed', s: ['测试报告', '验收大纲'], fb: 'pending', min: 80, t: ['表23 合同指标满足情况说明表'] },
  '12': { c: 'C' },
  '12.1': { c: 'V', f: 'table', s: ['交付清单'], fb: 'pending', min: 0, t: ['表24 软件交付成果表'] },
  '12.2': { c: 'V', f: 'table', s: ['交付清单'], fb: 'pending', min: 0, t: ['表25 文档交付成果表'] },
  '12.3': { c: 'N', f: 'table', s: ['交付清单'], fb: 'drop', min: 0, t: ['表26 模型交付成果表'] },
  '13': { c: 'C' },
  '13.1': { c: 'V', f: 'prose', s: ['综合'], fb: 'generic', min: 80 },
  '13.2': { c: 'V', f: 'mixed', s: ['测试报告'], fb: 'pending', min: 80, t: ['表27 功性能满足情况说明表'] },
  '13.3': { c: 'V', f: 'prose', s: ['综合'], fb: 'generic', min: 60 },
  '14': { c: 'F', f: 'prose', s: ['模板固定'], fb: 'keep', min: 0 }
};

const contract = [];
for (const bi of blockInfo) {
  if (bi.kind !== 'heading') continue;
  let key = bi.number;
  if (/^5\.2\.\d+$/.test(key)) key = '5.2.x';
  if (/^5\.4\.1\.\d+$/.test(key)) key = '5.4.1.x';
  const spec = SECTION_SPEC[key] || { c: 'V', f: 'prose', s: ['项目资料'], fb: 'pending', min: 50 };
  contract.push({
    id: bi.number,
    title: /^5\.2\.\d+$/.test(bi.number) ? '{{module.name}}' : bi.title,
    level: bi.level,
    class: spec.c,
    repeat: spec.repeat || null,
    format: spec.f || 'prose',
    tables: spec.t || [],
    sources: spec.s || [],
    fallback: spec.fb || 'pending',
    minChars: spec.min ?? 50
  });
}

// ---------- 打包 ----------
const zipOut = path.join(WORK, 'template.zip');
packDocx(path.join(WORK, 'unz'), zipOut);
fs.copyFileSync(zipOut, path.join(OUT, 'template.docx'));

// ---------- 写出产物 ----------
const write = (name, obj) => fs.writeFileSync(path.join(OUT, name), JSON.stringify(obj, null, 2), 'utf8');

const colorStat = {};
const styleStat = {};
for (const bi of blockInfo) {
  if (bi.kind !== 'para') continue;
  styleStat[bi.para.style || '(默认)'] = (styleStat[bi.para.style || '(默认)'] || 0) + 1;
  for (const r of bi.para.runs) {
    if (!r.text.trim()) continue;
    const c = r.color || 'none';
    colorStat[c] = (colorStat[c] || 0) + r.text.trim().length;
  }
}

write('analysis.json', {
  source: path.basename(SRC),
  stats: { headings: blockInfo.filter(x => x.kind === 'heading').length, paragraphs: blockInfo.filter(x => x.kind !== 'table').length, tables: tableIndex, colors: colorStat, styles: styleStat },
  sections: contract.map(c => ({ id: c.id, title: c.title, level: c.level }))
});
write('blue-notes.json', blueNotes);
write('sample-notes.json', sampleNotes);
// 同一 token 可能在多处复用：以最终 XML 的实际占位符为准重算出现次数，并剔除已收敛的旧 token
const occurrenceMap = new Map();
{
  const re = /\{\{(?:@\w+ )?([^}]+)\}\}/g;
  let m;
  while ((m = re.exec(newXml)) !== null) {
    occurrenceMap.set(m[1], (occurrenceMap.get(m[1]) || 0) + 1);
  }
}
if (!tokens.find((t) => t.id === 'meta.doc.identifier')) {
  ensureToken('meta.doc.identifier', 'run', '0');
}
const tokenMap = new Map();
for (const t of tokens) {
  if (!occurrenceMap.has(t.id) || tokenMap.has(t.id)) continue;
  tokenMap.set(t.id, { ...t, occurrences: occurrenceMap.get(t.id) });
}
const uniqTokens = [...tokenMap.values()];
write('tokens.json', uniqTokens);
write('chapter-contract.json', contract);

// 骨架哈希
const crypto = await import('node:crypto');
const frame = [];
let frameSection = 'front';
for (const bi of blockInfo) {
  if (bi.kind === 'heading') {
    frameSection = bi.number || '';
    continue;
  }
  if (bi.kind !== 'para') continue;
  const t = bi.para.text.replace(/\s+/g, '').trim();
  if (!t) continue;
  if (/^\{\{/.test(t)) continue;
  frame.push({ section: frameSection, text: t.slice(0, 40), sha256: crypto.createHash('sha256').update(t).digest('hex') });
}
write('frame-hashes.json', { count: frame.length, items: frame });

console.log(JSON.stringify({
  template: path.join(OUT, 'template.docx'),
  headings: blockInfo.filter(x => x.kind === 'heading').length,
  paragraphs: blockInfo.filter(x => x.kind === 'para').length,
  tables: tableIndex,
  tokens: tokens.length,
  blueNotes: blueNotes.length,
  sampleNotes: sampleNotes.length,
  contract: contract.length,
  frameItems: frame.length,
  unmappedHeadings: unmappedHeadings.length,
  unmappedHeadingsList: unmappedHeadings
}, null, 2));
if (unmappedHeadings.length) {
  console.error(`警告：发现 ${unmappedHeadings.length} 个编号模式但未挂编号列表的疑似标题段落（已按正文处理），请人工裁决：`);
  unmappedHeadings.forEach((s) => console.error('  - ' + s));
}
