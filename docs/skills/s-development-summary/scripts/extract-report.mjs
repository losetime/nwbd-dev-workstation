#!/usr/bin/env node
/**
 * extract-report.mjs — D9 覆盖率统计与待填清单（report 级，不阻断）
 * 用法：node extract-report.mjs [--data=路径] [--provenance=路径] [--out=目录]
 * 产出：extract-report.json + extract-report.md（默认写入 design/template/）
 * 口径：filled=1、generic=0.5、pending=0；数组按「源」计 1 个单元（嵌套并入父级）；
 *       开关关闭的条件节与条件数组不计入分母；图片按槽位计。
 */
import { readFileSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join, resolve } from 'node:path';

const here = dirname(fileURLToPath(import.meta.url));
const root = join(here, '..');

function argValue(name) {
  const hit = process.argv.slice(2).find(a => a.startsWith(`--${name}=`));
  return hit ? hit.slice(name.length + 3) : null;
}
const dataFile = resolve(argValue('data') ?? join(here, 'fixtures', 'mock-extract.json'));
const provFile = resolve(argValue('provenance') ?? join(here, 'fixtures', 'mock-provenance.json'));
const outDir = resolve(argValue('out') ?? join(root, 'template'));

const schema = JSON.parse(readFileSync(join(root, 'template', 'extract-schema.json'), 'utf8'));
const contract = Object.values(JSON.parse(readFileSync(join(root, 'template', 'chapter-contract.json'), 'utf8')));
const data = JSON.parse(readFileSync(dataFile, 'utf8'));
const provenance = JSON.parse(readFileSync(provFile, 'utf8'));

const classOf = new Map(contract.map(c => [c.id, c.class]));
const titleOf = new Map(contract.map(c => [c.id, c.title]));

function get(obj, path) {
  let cur = obj;
  for (const seg of path.split('.')) {
    if (cur == null || typeof cur !== 'object') return undefined;
    cur = cur[seg];
  }
  return cur;
}
function switchOn(name) {
  if (!name) return true;
  return get(data, `switches.${name}`) !== false;
}

// 数组 → 主驱动章节（依 chapter-contract.json 的表格归属）
const ARRAY_CHAPTER = {
  'revisions': '封面',
  'software': '1.2',
  'references': '2',
  'phases': '5.1',
  'reviews': '7.3',
  'selftest': '5.1.3',
  'thirdparties': '5.1.7',
  'modules': '5.2',
  'quality_issues': '6.1',
  'tech_issues': '8.1',
  'contract_metrics': '11.2',
  'deliverables.software': '12.1',
  'deliverables.docs': '12.2',
  'deliverables.models': '12.3',
  'metrics': '13.2'
};
const OBJECT_CHAPTER = {
  'system_test': '5.1.4',
  'test_plans.unit': '5.4.2.3',
  'test_plans.integration': '5.5.3',
  'test_plans.csci': '5.6.3',
  'test_plans.hwci': '5.7.3',
  'team.roles': '7.1',
  'fixed_docs.bid': '2',
  'fixed_docs.contract': '2',
  'fixed_docs.biz_tech': '2',
  'images.image_system_composition': '4',
  'images.image_system_architecture': '5.3'
};

const units = []; // { path, chapter, category, source, status, tokens }
const WEIGHT = { filled: 1, generic: 0.5, pending: 0 };

function provStatus(path) {
  return provenance[path]?.status ?? 'pending';
}
function provSource(path, fallback) {
  return provenance[path]?.source_doc ?? fallback ?? '综合';
}
function addUnit(path, chapter, category, source, tokens) {
  units.push({ path, chapter, category, source, status: provStatus(path), tokens: tokens ?? [] });
}

// 标量区
for (const s of schema.scalars) {
  if (s.derived) continue;
  if (!switchOn(s.conditionalOn)) continue;
  const chapter = s.path.startsWith('meta.system') ? '1.1' : '封面';
  addUnit(s.path, chapter, '标量', provSource(s.path, s.sources?.[0]), s.tokens);
}

// 数组区（按源计 1 单元，嵌套并入父级）
for (const a of schema.arrays) {
  if (!switchOn(a.conditionalOn)) continue;
  const key = a.path.replace('[]', '');
  const rows = get(data, key);
  const hasRows = Array.isArray(rows) && rows.length > 0;
  const status = hasRows ? 'filled' : 'pending';
  units.push({
    path: a.path, chapter: ARRAY_CHAPTER[key] ?? '未映射', category: '数组',
    source: a.sources?.[0] ?? '综合', status, tokens: []
  });
}

// 对象区（图片按槽位计，取 .path 溯源状态）
for (const o of schema.objects) {
  if (!switchOn(o.conditionalOn)) continue;
  const chapter = OBJECT_CHAPTER[o.path] ?? '未映射';
  if (o.path.startsWith('images.')) {
    addUnit(`${o.path}.path`, chapter, 'image', provSource(`${o.path}.path`, o.sources?.[0]), o.fields.find(f => f.name === 'path')?.tokens);
    continue;
  }
  for (const f of o.fields) {
    addUnit(`${o.path}.${f.name}`, chapter, '标量', provSource(`${o.path}.${f.name}`, o.sources?.[0]), f.tokens);
  }
}

// 叙述区
for (const sec of schema.prose) {
  if (!switchOn(sec.conditionalOn)) continue;
  for (const f of sec.fields) {
    addUnit(`prose.${sec.section}.${f.name}`, sec.section, 'prose', provSource(`prose.${sec.section}.${f.name}`, f.sources?.[0]), f.tokens);
  }
}

// 汇总
function summarize(list) {
  const total = list.length;
  const score = list.reduce((a, u) => a + (WEIGHT[u.status] ?? 0), 0);
  return { units: total, score: +score.toFixed(1), coverage: total ? +((score / total) * 100).toFixed(1) : 100 };
}
function groupBy(list, keyFn) {
  const m = new Map();
  for (const u of list) {
    const k = keyFn(u);
    if (!m.has(k)) m.set(k, []);
    m.get(k).push(u);
  }
  return m;
}

const overall = summarize(units);

const byChapter = [...groupBy(units, u => u.chapter).entries()]
  .map(([chapter, list]) => ({
    chapter, title: titleOf.get(chapter) ?? '', class: classOf.get(chapter) ?? '—', ...summarize(list),
    pending: list.filter(u => u.status !== 'filled').map(u => u.path)
  }))
  .sort((a, b) => String(a.chapter).localeCompare(String(b.chapter), 'zh-Hans-CN', { numeric: true }));

const byMaterial = [...groupBy(units, u => u.source).entries()]
  .map(([source, list]) => ({ source, ...summarize(list), pending: list.filter(u => u.status !== 'filled').map(u => u.path) }))
  .sort((a, b) => b.units - a.units);

const byCategory = [...groupBy(units, u => u.category).entries()]
  .map(([category, list]) => ({ category, ...summarize(list) }));

const pendingList = units.filter(u => u.status === 'pending')
  .map(u => ({ path: u.path, tokens: u.tokens, chapter: u.chapter, source: u.source, status: u.status }));

const vChapters = byChapter.filter(c => c.class === 'V');
const vFail = vChapters.filter(c => c.coverage < 100);
// 设计口径：V 类允许 pending 但必须清单化——未达 100% 的 V 类章节，其缺口字段须全部进入待填清单
const pendingPaths = new Set(pendingList.map(p => p.path));
const vGateOk = vFail.every(c => c.pending.every(p => pendingPaths.has(p) || units.find(u => u.path === p)?.status === 'generic'));

const report = {
  version: '1.0',
  generated_at: new Date().toISOString(),
  data: dataFile,
  provenance: provFile,
  rule: 'D9 覆盖率：filled=1、generic=0.5、pending=0；数组按源计；开关关闭的条件节不计入分母',
  overall,
  threshold: { v_class_required: '100%（允许 pending 但须清单化）', total_required: 95 },
  gate: { v_class_ok: vGateOk, total_ok: overall.coverage >= 95, v_chapters_below_100: vFail.map(c => c.chapter) },
  by_chapter: byChapter,
  by_material: byMaterial,
  by_category: byCategory,
  pending_list: pendingList
};

writeFileSync(join(outDir, 'extract-report.json'), JSON.stringify(report, null, 2) + '\n', 'utf8');

// Markdown 视图
const lines = [];
lines.push('# 数据抽取覆盖率报告（D9）', '');
lines.push(`- 数据文件：${dataFile}`);
lines.push(`- 溯源文件：${provFile}`);
lines.push(`- 统计口径：filled=1、generic=0.5、pending=0；数组按「源」计 1 单元；开关关闭的条件节不计入分母`);
lines.push(`- 总覆盖率：**${overall.coverage}%**（${overall.score}/${overall.units} 单元）`);
lines.push(`- 门禁：V 类章节 100%（允许 pending 清单化）${vGateOk ? '✓ 通过' : '✗ 未达'}${vFail.length ? `，未达章节：${vFail.map(c => c.chapter).join('、')}（缺口已列入待填清单）` : ''}；总覆盖率 ≥95% ${overall.coverage >= 95 ? '✓ 通过' : '✗ 未达'}`, '');
lines.push('## 按章节视图', '');
lines.push('| 章节 | 标题 | 类别 | 单元数 | 得分 | 覆盖率 | 未 filled 字段 |');
lines.push('|---|---|---|---|---|---|---|');
for (const c of byChapter) {
  lines.push(`| ${c.chapter} | ${c.title} | ${c.class} | ${c.units} | ${c.score} | ${c.coverage}% | ${c.pending.length ? c.pending.join('<br>') : '—'} |`);
}
lines.push('', '## 按资料类型视图', '');
lines.push('| 资料 | 单元数 | 得分 | 覆盖率 | 未 filled 字段 |');
lines.push('|---|---|---|---|---|');
for (const m of byMaterial) {
  lines.push(`| ${m.source} | ${m.units} | ${m.score} | ${m.coverage}% | ${m.pending.length ? m.pending.join('<br>') : '—'} |`);
}
lines.push('', '## 按字段类别视图', '');
lines.push('| 类别 | 单元数 | 得分 | 覆盖率 |');
lines.push('|---|---|---|---|');
for (const c of byCategory) {
  lines.push(`| ${c.category} | ${c.units} | ${c.score} | ${c.coverage}% |`);
}
lines.push('', '## 待填清单（pending）', '');
if (pendingList.length === 0) {
  lines.push('当前无 pending 字段。');
} else {
  lines.push('| 字段路径 | token | 所在章节 | 期望来源 | 状态 |');
  lines.push('|---|---|---|---|---|');
  for (const p of pendingList) {
    lines.push(`| ${p.path} | ${p.tokens.join('<br>') || '—'} | ${p.chapter} | ${p.source} | ${p.status} |`);
  }
}
lines.push('');
writeFileSync(join(outDir, 'extract-report.md'), lines.join('\n'), 'utf8');

console.log(`单元总数：${overall.units}，得分：${overall.score}，总覆盖率：${overall.coverage}%`);
console.log(`V 类章节：${vChapters.length} 个，未达 100%：${vFail.length} 个`);
console.log(`pending 字段：${pendingList.length} 个`);
console.log(`产出：${join(outDir, 'extract-report.json')} / extract-report.md`);
