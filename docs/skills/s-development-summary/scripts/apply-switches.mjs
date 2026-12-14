#!/usr/bin/env node
/**
 * apply-switches.mjs — 条件节删留（S2）
 * 用法：node apply-switches.mjs <in.docx> <data.json> <out.docx>
 * 规则：switches 关闭的整节删除；锚点为 HeadingN 样式段落、文本以章节号开头；
 *       删除范围自锚点至下一同级或更高级标题前；目录（TOC 样式段）不处理。
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { unpackDocx, packDocx } from './zip-util.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const [SRC, DATA, OUT] = process.argv.slice(2);
if (!SRC || !DATA || !OUT) {
  console.error('用法: node apply-switches.mjs <in.docx> <data.json> <out.docx>');
  process.exit(1);
}
const data = JSON.parse(fs.readFileSync(DATA, 'utf8'));
const contract = Object.values(JSON.parse(fs.readFileSync(join(here, '..', 'template', 'chapter-contract.json'), 'utf8')));
// 章节号 → { 标题, 层级 }（模板标题由 Word 自动编号渲染，正文不含章节号，须按标题文本锚定）
const secInfo = new Map(contract.map(c => [c.id, { title: c.title, level: c.id.split('.').length }]));

const SWITCH_SECTIONS = {
  deploy: ['5.1.6'],
  thirdparty_test: ['5.1.7', '5.1.8'],
  integration: ['5.1.9'],
  hwci: ['5.7'],
  system_qualification: ['5.8'],
  models: ['12.3']
};
const toDelete = [];
for (const [sw, secs] of Object.entries(SWITCH_SECTIONS)) {
  if (data.switches?.[sw] === false) toDelete.push(...secs);
}

// ---------- 解包 ----------
const tmp = path.join(process.env.TEMP || '/tmp', 'sds_sw_' + Date.now());
fs.mkdirSync(tmp, { recursive: true });
const zip = path.join(tmp, 't.zip');
const unz = path.join(tmp, 'u');
fs.copyFileSync(SRC, zip);
unpackDocx(zip, unz);
const docPath = path.join(unz, 'word', 'document.xml');
let xml = fs.readFileSync(docPath, 'utf8');

// ---------- 顶层块解析 ----------
const stripTags = (s) => s.replace(/<[^>]+>/g, '');
const blocks = []; // { start, end, kind, level, text }
const re = /<w:tbl>[\s\S]*?<\/w:tbl>|<w:p\b[^>]*>[\s\S]*?<\/w:p>/g;
let m;
while ((m = re.exec(xml)) !== null) {
  const raw = m[0];
  const b = { start: m.index, end: m.index + raw.length, kind: raw.startsWith('<w:tbl>') ? 'tbl' : 'p', level: null, text: '' };
  if (b.kind === 'p') {
    const style = /<w:pStyle w:val="Heading(\d)"/.exec(raw);
    if (style) {
      b.level = Number(style[1]);
    } else {
      // Word 自动编号场景：无 HeadingN 样式，靠 outlineLvl 标层级（outlineLvl=0 → Heading1）
      const ol = /<w:outlineLvl w:val="(\d)"/.exec(raw);
      if (ol) b.level = Number(ol[1]) + 1;
    }
    if (b.level !== null) b.text = stripTags(raw).replace(/\s+/g, ' ').trim();
  }
  blocks.push(b);
}

// ---------- 计算删除区间 ----------
const norm = (s) => s.replace(/\s+/g, ' ').trim();
const ranges = [];
const misses = [];
for (const sec of toDelete) {
  const info = secInfo.get(sec);
  if (!info) { misses.push(`${sec}（契约缺失）`); continue; }
  const anchor = blocks.findIndex(b => b.level === info.level && norm(b.text) === norm(info.title));
  if (anchor === -1) { misses.push(`${sec}（${info.title}）`); continue; }
  const lvl = blocks[anchor].level;
  let end = blocks.length;
  for (let i = anchor + 1; i < blocks.length; i++) {
    if (blocks[i].level !== null && blocks[i].level <= lvl) { end = i; break; }
  }
  ranges.push({ sec, from: blocks[anchor].start, to: end < blocks.length ? blocks[end].start : findBodyEnd(xml) });
}
function findBodyEnd(s) {
  const i = s.lastIndexOf('</w:body>');
  const sect = s.lastIndexOf('<w:sectPr');
  return sect > -1 && sect < i ? sect : i;
}

// ---------- 执行删除（自后向前） ----------
ranges.sort((a, b) => b.from - a.from);
for (const r of ranges) xml = xml.slice(0, r.from) + xml.slice(r.to);

fs.writeFileSync(docPath, xml, 'utf8');

// ---------- 打包 ----------
fs.mkdirSync(path.dirname(OUT), { recursive: true });
if (fs.existsSync(OUT)) fs.rmSync(OUT, { force: true });
const outZip = path.join(tmp, 'out.zip');
packDocx(unz, outZip);
fs.copyFileSync(outZip, OUT);
fs.rmSync(tmp, { recursive: true, force: true });

// 输出实际删除节号清单，供 fill-tables 跳过被删节内的蓝图条目，避免顺序对齐错位
const removedList = [...new Set(ranges.map(r => r.sec))].sort();
fs.writeFileSync(`${OUT}.removed.json`, JSON.stringify(removedList, null, 2), 'utf8');

console.log(`关闭开关待删节：${toDelete.length ? toDelete.join('、') : '无'}`);
console.log(`已删除：${ranges.length ? ranges.map(r => r.sec).join('、') : '无'}（共 ${ranges.length} 节）`);
if (misses.length) { console.log(`错误：锚点未找到 ${misses.join('、')}`); process.exit(1); }
console.log(`产出：${OUT}`);
