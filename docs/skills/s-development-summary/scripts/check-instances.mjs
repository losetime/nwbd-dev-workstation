import fs from 'node:fs';
import path from 'node:path';
import { unpackDocx } from './zip-util.mjs';

// 用法：node check-instances.mjs <expanded.docx> <mock.json> <输出目录>
// 校验：I1 节数一致、I2 模块节结构、I3 阶段节结构、I4 实例区无占位残留、I5 阶段序号连续
const [DOCX, MOCK, DIR] = process.argv.slice(2);
if (!DOCX || !MOCK || !DIR) {
  console.error('用法: node check-instances.mjs <expanded.docx> <mock.json> <输出目录>');
  process.exit(1);
}

const tmp = path.join(process.env.TEMP || '/tmp', 'sds_instchk_' + Date.now());
fs.mkdirSync(tmp, { recursive: true });
const zip = path.join(tmp, 'e.zip');
const unz = path.join(tmp, 'u');
fs.copyFileSync(DOCX, zip);
unpackDocx(zip, unz);
const xml = fs.readFileSync(path.join(unz, 'word', 'document.xml'), 'utf8');

const data = JSON.parse(fs.readFileSync(MOCK, 'utf8'));
const modules = Array.isArray(data.modules) ? data.modules : [];
const phases = Array.isArray(data.phases) ? data.phases : [];

// ---------- XML 工具 ----------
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
  return m ? Number(m[1]) : 0;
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

// ---------- body 块化 ----------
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

// ---------- 实例区定位（填充后标题已是数据值，按固定骨架标题定位边界） ----------
const paraText = (b) => (b.kind === 'para' ? textOf(b.raw).trim() : '');
const findHeading = (text, level, fromIdx = 0) => {
  for (let i = fromIdx; i < blocks.length; i++) {
    if (blocks[i].kind === 'para' && headingLevel(blocks[i].raw) === level && paraText(blocks[i]) === text) return i;
  }
  return -1;
};

// 模块节：「软件需求分析」(H2) 与下一个 H2（软件设计）之间的全部 H3 节
// 阶段节：「软件实现」(H3) 与下一个 H3/H2（软件单元测试）之间的全部 H4 节
function collectSections(startText, startLevel, endLevels, secLevel) {
  const a = findHeading(startText, startLevel);
  if (a < 0) return { error: `缺少边界标题「${startText}」`, sections: [] };
  let b = blocks.length;
  for (let j = a + 1; j < blocks.length; j++) {
    if (blocks[j].kind === 'para' && endLevels.includes(headingLevel(blocks[j].raw))) { b = j; break; }
  }
  const starts = [];
  for (let j = a + 1; j < b; j++) {
    if (blocks[j].kind === 'para' && headingLevel(blocks[j].raw) === secLevel) starts.push(j);
  }
  const sections = starts.map((s, k) => {
    let e = b;
    for (let j = s + 1; j < b; j++) {
      if (blocks[j].kind === 'para' && headingLevel(blocks[j].raw) <= secLevel && headingLevel(blocks[j].raw) > 0) { e = j; break; }
    }
    return { start: s, end: e, index: k };
  });
  return { sections, range: [a, b] };
}

const moduleArea = collectSections('软件需求分析', 2, [2], 3);
const phaseArea = collectSections('软件实现', 3, [2, 3], 4);

const results = [];
const add = (id, name, pass, detail) => results.push({ id, name, pass, detail });

// ---------- I1 节数与数据一致 ----------
{
  const problems = [];
  if (moduleArea.error) problems.push(moduleArea.error);
  if (phaseArea.error) problems.push(phaseArea.error);
  if (!moduleArea.error && moduleArea.sections.length !== modules.length) {
    problems.push(`模块节=${moduleArea.sections.length}≠数据 modules=${modules.length}`);
  }
  if (!phaseArea.error && phaseArea.sections.length !== phases.length) {
    problems.push(`阶段节=${phaseArea.sections.length}≠数据 phases=${phases.length}`);
  }
  add('I1', '实例节数量与数据一致', problems.length === 0,
    problems.length === 0
      ? `模块节 ${moduleArea.sections.length}/${modules.length}，阶段节 ${phaseArea.sections.length}/${phases.length}`
      : problems.join('；'));
}

// 节内元素收集（题注剥离 fill-tables 重编号前缀「表N 」后比较）
const stripCaptionNo = (t) => t.replace(/^表\s*\d+\s*/, '');
function sectionParts(sec) {
  const paras = [];
  let tables = 0;
  const captions = [];
  for (let j = sec.start + 1; j < sec.end; j++) {
    const b = blocks[j];
    if (b.kind === 'table') { tables++; continue; }
    const style = styleOf(b.raw);
    const text = paraText(b);
    if (style === 'af2') captions.push(stripCaptionNo(text));
    else if (headingLevel(b.raw) === 0 && text !== '') paras.push(text);
  }
  return { paras, tables, captions, title: paraText(blocks[sec.start]) };
}

// ---------- I2 模块节结构 ----------
{
  const problems = [];
  moduleArea.sections.forEach((sec, i) => {
    const mod = modules[i];
    if (!mod) return;
    const p = sectionParts(sec);
    if (p.title !== mod.name) problems.push(`节${i + 1}标题「${p.title}」≠「${mod.name}」`);
    if (p.tables !== 1) problems.push(`节${i + 1}表格=${p.tables}≠1`);
    if (p.captions.length !== 1) problems.push(`节${i + 1}题注=${p.captions.length}≠1`);
    else if (p.captions[0] !== `${mod.name}功能需求一览表`) problems.push(`节${i + 1}题注「${p.captions[0]}」≠「${mod.name}功能需求一览表」`);
    const fixed = p.paras.filter((t) => t === '包含以下功能需求：');
    if (fixed.length !== 1) problems.push(`节${i + 1}固定段=${fixed.length}≠1`);
    const desc = p.paras.filter((t) => t !== '包含以下功能需求：');
    if (desc.length !== 1) problems.push(`节${i + 1}描述段=${desc.length}≠1`);
    else if (desc[0] !== (mod.description ?? '')) problems.push(`节${i + 1}描述段与数据不一致`);
  });
  add('I2', '模块节结构与内容一致', problems.length === 0,
    problems.length === 0 ? `${moduleArea.sections.length} 节标题/描述/题注/表格全部匹配` : `差异 ${problems.length} 处；示例=` + problems.slice(0, 5).join('；'));
}

// ---------- I3 阶段节结构 ----------
{
  const problems = [];
  phaseArea.sections.forEach((sec, i) => {
    const ph = phases[i];
    if (!ph) return;
    const ord = ph.ordinal_cn ?? '';
    const p = sectionParts(sec);
    if (p.title !== `第${ord}阶段研制进度检查`) problems.push(`节${i + 1}标题「${p.title}」≠「第${ord}阶段研制进度检查」`);
    if (p.tables !== 1) problems.push(`节${i + 1}表格=${p.tables}≠1`);
    if (p.captions.length !== 1) problems.push(`节${i + 1}题注=${p.captions.length}≠1`);
    else if (p.captions[0] !== `第${ord}阶段研制计划情况表`) problems.push(`节${i + 1}题注「${p.captions[0]}」≠「第${ord}阶段研制计划情况表」`);
    const expSegs = [
      `第${ord}阶段：${ph.date_range ?? ''}`,
      `本阶段主要研制内容包含：${ph.content_summary ?? ''}`,
      `第${ord}阶段项目组检查时间：${ph.check_date ?? ''}`
    ];
    for (const exp of expSegs) {
      if (!p.paras.includes(exp)) problems.push(`节${i + 1}缺少正文段「${exp.slice(0, 24)}…」`);
    }
  });
  add('I3', '阶段节结构与内容一致', problems.length === 0,
    problems.length === 0 ? `${phaseArea.sections.length} 节标题/三段正文/题注/表格全部匹配` : `差异 ${problems.length} 处；示例=` + problems.slice(0, 5).join('；'));
}

// ---------- I4 实例区无占位残留（仅扫实例节内部，父节引言 token 属正文填充范围） ----------
{
  const problems = [];
  const scanSections = (area, label) => {
    for (const sec of area.sections) {
      for (let j = sec.start; j < sec.end; j++) {
        const t = paraText(blocks[j]);
        if (/\{\{module\.name\}\}/.test(t)) problems.push(`${label}节${sec.index + 1} 残留 {{module.name}}`);
        if (/\{\{auto\.s52/.test(t)) problems.push(`${label}节${sec.index + 1} 残留 auto.s52 token`);
        if (/\{\{auto\.s541/.test(t)) problems.push(`${label}节${sec.index + 1} 残留 auto.s541 token`);
      }
    }
  };
  scanSections(moduleArea, '模块');
  scanSections(phaseArea, '阶段');
  add('I4', '实例区无占位残留', problems.length === 0,
    problems.length === 0 ? 'module.name 与 auto.s52x/auto.s541x token 零残留' : problems.join('；'));
}

// ---------- I5 阶段序号连续 ----------
{
  const CN = ['一', '二', '三', '四', '五', '六', '七', '八', '九', '十'];
  const problems = [];
  phases.forEach((ph, i) => {
    if (ph.ordinal_cn !== CN[i]) problems.push(`数据 phases[${i}].ordinal_cn=「${ph.ordinal_cn}」≠「${CN[i]}」`);
  });
  phaseArea.sections.forEach((sec, i) => {
    const t = paraText(blocks[sec.start]);
    const m = t.match(/^第([一二三四五六七八九十]+)阶段研制进度检查$/);
    if (!m) problems.push(`节${i + 1}标题「${t}」不符合阶段标题模式`);
    else if (m[1] !== CN[i]) problems.push(`节${i + 1}序号「${m[1]}」≠「${CN[i]}」`);
  });
  add('I5', '阶段序号连续', problems.length === 0,
    problems.length === 0 ? `阶段序号 ${CN.slice(0, phaseArea.sections.length).join('、')} 连续无跳号` : problems.join('；'));
}

// ---------- 报告 ----------
const allPass = results.every((r) => r.pass);
const reportPath = path.join(DIR, 'verification-report.md');
let base = '';
if (fs.existsSync(reportPath)) {
  const old = fs.readFileSync(reportPath, 'utf8');
  const idx = old.indexOf('## S12');
  base = idx >= 0 ? old.slice(0, idx).replace(/\s+$/, '') : old.replace(/\s+$/, '');
}
const lines = [
  '',
  '## S12 实例展开校验',
  '',
  '- 产物：`verify/instance-expanded.docx`、`verify/instance-log.json`、`verify/expanded.docx`',
  '- 脚本：`scripts/fill-instances.mjs`、`scripts/check-instances.mjs`',
  `- 时间：${new Date().toLocaleString('zh-CN')}`,
  `- 结论：${allPass ? '通过' : '不通过'}`,
  '',
  '| 编号 | 校验项 | 实测 | 结论 |',
  '|---|---|---|---|',
  ...results.map((r) => `| ${r.id} | ${r.name} | ${r.detail} | ${r.pass ? '通过' : '不通过'} |`),
  ''
];
fs.mkdirSync(DIR, { recursive: true });
fs.writeFileSync(reportPath, base + '\n' + lines.join('\n'), 'utf8');
fs.rmSync(tmp, { recursive: true, force: true });

console.log(JSON.stringify({ pass: allPass, results }, null, 2));
process.exit(allPass ? 0 : 1);
