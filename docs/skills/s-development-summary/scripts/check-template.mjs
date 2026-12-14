import fs from 'node:fs';
import path from 'node:path';
import { unpackDocx } from './zip-util.mjs';

// 用法：node check-template.mjs <样例docx> <模板docx> <产物目录>
const SAMPLE = process.argv[2];
const TPL = process.argv[3];
const DIR = process.argv[4];
if (!SAMPLE || !TPL || !DIR) {
  console.error('用法: node check-template.mjs <样例docx> <模板docx> <产物目录>');
  process.exit(1);
}

const tmp = path.join(process.env.TEMP || '/tmp', 'sds_check_' + Date.now());
fs.mkdirSync(tmp, { recursive: true });
function readDocXml(docx, tag) {
  const zip = path.join(tmp, tag + '.zip');
  const dir = path.join(tmp, tag);
  fs.copyFileSync(docx, zip);
  unpackDocx(zip, dir);
  return fs.readFileSync(path.join(dir, 'word', 'document.xml'), 'utf8');
}
const src = readDocXml(SAMPLE, 'src');
const tpl = readDocXml(TPL, 'tpl');
const count = (s, re) => (s.match(re) || []).length;

const results = [];
const add = (id, name, pass, detail) => results.push({ id, name, pass, detail });

// V1 结构计数（S9 起按蓝图行数校验）
const bpFile = path.join(DIR, 'tables.json');
const blueprints = fs.existsSync(bpFile) ? (JSON.parse(fs.readFileSync(bpFile, 'utf8')).entries || []) : [];
const rowsOf = (bp) => {
  const header = bp.header?.rows || 0;
  const fixed = (bp.segments || []).filter((s) => s.type === 'fixed').reduce((n, s) => n + (s.rows?.length || 0), 0);
  const repeat = (bp.segments || []).some((s) => s.type === 'repeat') ? 1 : 0;
  return header + fixed + repeat;
};
const expectedRows = blueprints.reduce((n, bp) => n + rowsOf(bp) * (bp.kind === 'INSTANCE' ? bp.instances.count : 1), 0);
const expectedTables = blueprints.reduce((n, bp) => n + (bp.kind === 'INSTANCE' ? bp.instances.count : 1), 0);
const aTables = count(src, /<w:tbl[ >]/g), bTables = count(tpl, /<w:tbl[ >]/g);
const aRows = count(src, /<w:tr[ >]/g), bRows = count(tpl, /<w:tr[ >]/g);
const aCells = count(src, /<w:tc[ >]/g), bCells = count(tpl, /<w:tc[ >]/g);
const aSect = count(src, /<w:sectPr[ >]/g), bSect = count(tpl, /<w:sectPr[ >]/g);
const structOk = bTables === expectedTables && bRows === expectedRows && aSect === bSect;
const structDetail = [
  `表 ${aTables}→${bTables}（预期 ${expectedTables}）`,
  `表行 ${aRows}→${bRows}（蓝图预期 ${expectedRows}）`,
  `单元格 ${aCells}→${bCells}`,
  `分节符 ${aSect}→${bSect}`
];
add('V1', '表格与分节结构符合蓝图', structOk, structDetail.join('，'));

// V2 彩色残留
const blue = count(tpl, /<w:color w:val="0070C0"\/>/g);
const white = count(tpl, /<w:color w:val="FFFFFF"\/>/g);
const dark = count(tpl, /<w:color w:val="EE0000"\/>/g);
add('V2', '蓝/白/暗红零残留', blue + white + dark === 0, `蓝=${blue}，白=${white}，暗红=${dark}`);

// V3 红色仅用于 token
const redRuns = tpl.match(/<w:r(?:\s[^>]*)?>(?:(?!<\/w:r>)[\s\S])*?<w:color w:val="FF0000"\/>[\s\S]*?<\/w:r>/g) || [];
const redWithoutToken = redRuns.filter(r => !/\{\{/.test(r)).length;
add('V3', '红色仅用于 token', redWithoutToken === 0, `红色 run=${redRuns.length}，非 token=${redWithoutToken}`);

// V4 token 闭合
const tokens = JSON.parse(fs.readFileSync(path.join(DIR, 'tokens.json'), 'utf8'));
const ids = new Set(tokens.map(t => t.id));
const used = new Set();
for (const m of tpl.matchAll(/\{\{(?:@\w+ )?([^}]+)\}\}/g)) used.add(m[1].trim());
const orphan = [...used].filter(x => !ids.has(x));
const unused = [...ids].filter(x => !used.has(x));
add('V4', 'token 双向闭合', orphan.length === 0 && unused.length === 0,
  `模板使用=${used.size}，定义=${ids.size}，未定义=${orphan.length}，未使用=${unused.length}` +
  (orphan.length ? `；未定义示例=${orphan.slice(0, 5).join(',')}` : ''));

// V5 标题样式
const legacy = count(tpl, /<w:pStyle w:val="(?:1|22|31|41)"\/>/g);
const h1 = count(tpl, /<w:pStyle w:val="Heading1"\/>/g);
const h2 = count(tpl, /<w:pStyle w:val="Heading2"\/>/g);
const h3 = count(tpl, /<w:pStyle w:val="Heading3"\/>/g);
const h4 = count(tpl, /<w:pStyle w:val="Heading4"\/>/g);
add('V5', '标题样式统一', legacy === 0 && h1 + h2 + h3 + h4 > 0,
  `H1=${h1}，H2=${h2}，H3=${h3}，H4=${h4}，旧样式残留=${legacy}`);

// V6 题注去数字
const capOk = !/<w:pStyle w:val="af2"\/>[\s\S]{0,400}?<w:t[^>]*>表\s*\d/.test(tpl)
  && !/<w:pStyle w:val="af0"\/>[\s\S]{0,400}?<w:t[^>]*>图\s*\d/.test(tpl);
add('V6', '表题图题不含字面编号', capOk, capOk ? '未发现字面编号' : '发现残留编号');

// V7 契约完整
const contract = JSON.parse(fs.readFileSync(path.join(DIR, 'chapter-contract.json'), 'utf8'));
const cIds = contract.map(c => c.id);
const dup = cIds.filter((x, i) => cIds.indexOf(x) !== i);
const validClass = contract.every(c => ['C', 'F', 'V', 'N', 'O'].includes(c.class));
add('V7', '章节契约完整', contract.length === 75 && dup.length === 0 && validClass,
  `条数=${contract.length}，重复=${dup.length}，非法类别=${contract.filter(c => !['C', 'F', 'V', 'N', 'O'].includes(c.class)).length}`);

// V8 指引与示例剥离
const blueNotes = JSON.parse(fs.readFileSync(path.join(DIR, 'blue-notes.json'), 'utf8'));
const sampleNotes = JSON.parse(fs.readFileSync(path.join(DIR, 'sample-notes.json'), 'utf8'));
add('V8', '指引与示例已剥离', blueNotes.length > 0 && sampleNotes.length > 0,
  `指引=${blueNotes.length}，示例=${sampleNotes.length}`);

// V9 标题大纲级别完备性：每个 Heading 段落必须显式 outlineLvl 且值 = 级别-1，
// 这是导航栏与目录域收录该标题的唯一可靠依据（Word 对样式隐含级别的处理不可依赖）
{
  const paras = tpl.match(/<w:p(?:\s[^>]*)?>[\s\S]*?<\/w:p>/g) || [];
  const bad = [];
  let headingCount = 0;
  for (const p of paras) {
    const m = p.match(/<w:pStyle w:val="Heading([1-4])"\/>/);
    if (!m) continue;
    headingCount++;
    const lvl = Number(m[1]);
    const om = p.match(/<w:outlineLvl w:val="(\d+)"\/>/);
    if (!om) bad.push(`第${headingCount}个${lvl}级标题缺 outlineLvl`);
    else if (Number(om[1]) !== lvl - 1) bad.push(`第${headingCount}个${lvl}级标题 outlineLvl=${om[1]}≠${lvl - 1}`);
  }
  add('V9', '标题大纲级别完备性', headingCount > 0 && bad.length === 0,
    bad.length === 0 ? `Heading 段落 ${headingCount} 个，outlineLvl 全部显式且正确` : `${bad.length} 处异常：${bad.slice(0, 4).join('；')}`);
}

// 输出报告（保留已有的 S8 等追加章节）
const allPass = results.every(r => r.pass);
const reportPath = path.join(DIR, 'verification-report.md');
let preserved = '';
if (fs.existsSync(reportPath)) {
  const old = fs.readFileSync(reportPath, 'utf8');
  const idx = old.indexOf('## S8');
  if (idx >= 0) preserved = '\n' + old.slice(idx);
}
const lines = [
  '# 空壳模板构建校验报告',
  '',
  `- 样例：${path.basename(SAMPLE)}`,
  `- 模板：${path.basename(TPL)}`,
  `- 时间：${new Date().toLocaleString('zh-CN')}`,
  `- 结论：${allPass ? '通过' : '不通过'}`,
  '',
  '| 编号 | 校验项 | 实测 | 结论 |',
  '|---|---|---|---|',
  ...results.map(r => `| ${r.id} | ${r.name} | ${r.detail} | ${r.pass ? '通过' : '不通过'} |`),
  ''
];
fs.writeFileSync(reportPath, lines.join('\n') + preserved, 'utf8');
fs.rmSync(tmp, { recursive: true, force: true });

console.log(JSON.stringify({ pass: allPass, results }, null, 2));
process.exit(allPass ? 0 : 1);
