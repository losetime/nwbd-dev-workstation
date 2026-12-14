// 校验表格行蓝图 tables.json（S8）
// 用法：node check-tables.mjs <tables.json>
import fs from 'node:fs';

const FILE = process.argv[2];
if (!FILE) {
  console.error('用法: node check-tables.mjs <tables.json>');
  process.exit(1);
}

const KINDS = new Set(['LAYOUT', 'FIXED', 'DYNAMIC', 'INSTANCE']);
const EMPTY = new Set(['keep_header_pending', 'keep_blank', 'drop']);
const ID_RE = /^table\.[a-z][a-z0-9_]*$/;
const KEY_RE = /^[a-z][a-z0-9_]*$/;
const CELL_RE = /^R\d+C\d+$/;

const errors = [];
const warns = [];
const err = (m) => errors.push(m);
const warn = (m) => warns.push(m);

let data;
try {
  data = JSON.parse(fs.readFileSync(FILE, 'utf8'));
} catch (e) {
  console.error(`无法读取或解析: ${e.message}`);
  process.exit(1);
}

const entries = data.entries || [];
const ids = new Set();
const expectedIds = new Set([
  'table.cover', 'table.software_inventory', 'table.reference_docs', 'table.dev_process',
  'table.review_requirement', 'table.review_design', 'table.selftest_stats', 'table.system_test_stats',
  'table.review_release', 'table.thirdparty_survey', 'table.module_functions', 'table.phase_plan',
  'table.unit_test_plan', 'table.integration_test_plan', 'table.csci_test_plan', 'table.hwci_test_plan',
  'table.quality_issues', 'table.team_roles', 'table.review_records', 'table.tech_issues',
  'table.contract_metrics', 'table.software_deliverables', 'table.doc_deliverables',
  'table.model_deliverables', 'table.functional_performance'
]);

// 1 总量
if (entries.length !== 25) err(`条目数应为 25，实际 ${entries.length}`);
if (data.entryCount !== entries.length) err(`entryCount 字段与条目数不一致`);
const physical = entries.reduce((n, e) => n + (e.kind === 'INSTANCE' ? (e.instances?.count || 0) : 1), 0);
if (physical !== 29) err(`物理表数应为 29，实际 ${physical}`);
if (data.physicalTableCount !== physical) err(`physicalTableCount 字段与实算不一致`);

// 2 表 ID
for (const e of entries) {
  if (!e.id || !ID_RE.test(e.id)) err(`${e.id || '(缺 id)'} 表 ID 不合法`);
  if (ids.has(e.id)) err(`表 ID 重复: ${e.id}`);
  ids.add(e.id);
  if (!expectedIds.has(e.id)) err(`未在映射表中的表 ID: ${e.id}`);
}
for (const id of expectedIds) if (!ids.has(id)) err(`缺少表 ID: ${id}`);

// 3 逐条 schema
for (const e of entries) {
  const where = e.id || '(未知表)';
  if (!KINDS.has(e.kind)) err(`${where} kind 非法: ${e.kind}`);
  if (!e.title && e.kind !== 'LAYOUT') err(`${where} 缺 title`);
  if (!e.section) err(`${where} 缺 section`);
  if (e.style !== 'affff3') err(`${where} style 应为 affff3，实际 ${e.style}`);
  if (!e.grid || !Array.isArray(e.grid.widths)) {
    err(`${where} 缺 grid.widths`);
  } else {
    if (e.grid.columns !== e.grid.widths.length) err(`${where} grid.columns 与列宽数量不一致`);
    const sum = e.grid.widths.reduce((a, b) => a + b, 0);
    if (sum < 5000 || sum > 12000) warns.push(`${where} 列宽合计 ${sum} 超出常见页宽`);
  }
  if (!Array.isArray(e.segments) || !e.segments.length) err(`${where} 缺 segments`);
  if (!e.locator || typeof e.locator.caption !== 'string') err(`${where} 缺 locator.caption`);
  if (!e.caption || typeof e.caption.numbered !== 'boolean') err(`${where} 缺 caption.numbered`);
  if (e.kind !== 'LAYOUT') {
    if (!e.caption?.pattern) err(`${where} 缺题注文字`);
    if (e.caption?.position !== 'above') err(`${where} 题注应位于表格上方`);
  }
  if (!EMPTY.has(e.empty)) err(`${where} empty 非法: ${e.empty}`);
  if (!e.validate || typeof e.validate.minDataRows !== 'number' || typeof e.validate.maxDataRows !== 'number') {
    err(`${where} 缺 validate 行数范围`);
  } else if (e.validate.minDataRows > e.validate.maxDataRows) {
    err(`${where} minDataRows 大于 maxDataRows`);
  }

  // 表头
  if (e.header) {
    if (e.header.rows === 1) {
      if (!Array.isArray(e.header.cells) || e.header.cells.length !== e.grid.columns) {
        err(`${where} 表头列数与网格列数不一致`);
      }
    } else if (e.header.rows === 2) {
      if (!Array.isArray(e.header.cells) || e.header.cells.length !== 2) {
        err(`${where} 两行表头应为两个数组`);
      } else {
        for (const row of e.header.cells) {
          if (!Array.isArray(row) || row.length !== e.grid.columns) err(`${where} 两行表头列数不一致`);
        }
      }
    } else if (e.header.rows !== 0) {
      err(`${where} header.rows 只支持 0/1/2`);
    }
  } else {
    err(`${where} 缺 header`);
  }

  // 行段
  let repeatCount = 0;
  for (const [i, s] of (e.segments || []).entries()) {
    if (s.type === 'fixed') {
      if (!Array.isArray(s.rows) || !s.rows.length) err(`${where} 段 ${i + 1} fixed 缺 rows`);
    } else if (s.type === 'repeat') {
      repeatCount++;
      if (!s.source) err(`${where} 段 ${i + 1} repeat 缺 source`);
      if (typeof s.min !== 'number' || typeof s.max !== 'number') err(`${where} 段 ${i + 1} repeat 缺 min/max`);
      if (s.min > s.max) err(`${where} 段 ${i + 1} min 大于 max`);
      if (s.key && !KEY_RE.test(s.key.replace(/\./g, '_'))) warns.push(`${where} 段 ${i + 1} key 含点号`);
    } else {
      err(`${where} 段 ${i + 1} type 非法: ${s.type}`);
    }
  }
  if (repeatCount > 1) err(`${where} 存在多个 repeat 段`);

  // 列或按格绑定
  if (e.kind === 'DYNAMIC' || e.kind === 'INSTANCE') {
    if (e.kind === 'DYNAMIC' && repeatCount !== 1) err(`${where} DYNAMIC 应有 1 个 repeat 段`);
    if (!Array.isArray(e.columns) || !e.columns.length) {
      err(`${where} 缺 columns`);
    } else {
      const cols = e.columns;
      if (cols.length !== e.grid.columns) err(`${where} columns 数 ${cols.length} 与网格列数 ${e.grid.columns} 不一致`);
      const keys = new Set();
      cols.forEach((c, idx) => {
        if (c.col !== idx + 1) err(`${where} 列序应从 1 连续，第 ${idx + 1} 项为 ${c.col}`);
        if (!KEY_RE.test(c.key || '')) err(`${where} 列键不合法: ${c.key}`);
        if (keys.has(c.key)) err(`${where} 列键重复: ${c.key}`);
        keys.add(c.key);
        if (!['seq', 'bind', 'text'].includes(c.type)) err(`${where} 列 ${c.key} type 非法`);
        if (c.type === 'bind' && !c.bind) err(`${where} 列 ${c.key} 缺 bind`);
        if (c.type === 'text' && !c.text) err(`${where} 列 ${c.key} 缺 text`);
        if (c.type !== 'seq' && !KEY_RE.test((c.key || '').replace(/\./g, '_'))) warns.push(`${where} 列 ${c.key} 含非常规字符`);
      });
      const seqCount = cols.filter((c) => c.type === 'seq').length;
      const firstHeader = Array.isArray(e.header?.cells?.[0]) ? e.header.cells[0][0] : e.header?.cells?.[0];
      if (seqCount > 1) err(`${where} seq 列不得多于 1 个`);
      if (firstHeader === '序号' && seqCount !== 1) err(`${where} 表头首列为序号，但缺少 seq 列`);
      if (firstHeader !== '序号' && seqCount !== 0) err(`${where} 表头无序号列，不应定义 seq`);
    }
    if (e.bindings) err(`${where} DYNAMIC/INSTANCE 不应同时给 bindings`);
  } else {
    if (!Array.isArray(e.bindings) || !e.bindings.length) err(`${where} 缺 bindings`);
    else {
      const cells = new Set();
      for (const b of e.bindings) {
        if (!CELL_RE.test(b.cell || '')) err(`${where} 绑定位置不合法: ${b.cell}`);
        if (cells.has(b.cell)) err(`${where} 绑定位置重复: ${b.cell}`);
        cells.add(b.cell);
        if (!Array.isArray(b.tokens) || !b.tokens.length) err(`${where} ${b.cell} 缺 tokens`);
        for (const t of b.tokens || []) if (!/^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$/.test(t)) err(`${where} token 命名不合法: ${t}`);
      }
    }
    if (e.columns) err(`${where} LAYOUT/FIXED 不应给顶层 columns`);
  }

  // 合并
  for (const m of e.merges || []) {
    if (!Array.isArray(m.columns) || !m.columns.length) err(`${where} 合并缺 columns`);
    for (const c of m.columns || []) if (c < 1 || c > e.grid.columns) err(`${where} 合并列 ${c} 越界`);
    if (!m.key) err(`${where} 合并缺 key`);
  }

  // 实例
  if (e.kind === 'INSTANCE') {
    if (!e.instances || !e.instances.source || !e.instances.sectionPattern || !e.instances.count) {
      err(`${where} 缺 instances 定义`);
    }
  } else if (e.instances) {
    err(`${where} 非 INSTANCE 不应有 instances`);
  }

  // 位置式 token 残留
  const flat = JSON.stringify(e);
  if (/"t\d+".*[Rr]\d+[Cc]\d+/.test(flat)) err(`${where} 残留位置式 token`);
}

// 4 专项
const get = (id) => entries.find((e) => e.id === id);
const t3 = get('table.reference_docs');
if (!t3 || !t3.segments.some((s) => s.type === 'fixed') || !t3.segments.some((s) => s.type === 'repeat')) {
  err('table.reference_docs 应为 fixed + repeat 分段结构');
}
const t28 = get('table.model_deliverables');
if (!t28 || !t28.columns || t28.columns.filter((c) => c.type === 'bind').length !== 3) {
  err('table.model_deliverables 应有 3 个绑定列');
}
const cover = get('table.cover');
if (!cover || cover.title) err('table.cover 不应有题注');
if (cover && cover.segments.find((s) => s.type === 'repeat')?.max !== 8) err('封面修改记录上限应为 8');
const team = get('table.team_roles');
if (!team || team.validate?.maxDataRows !== 5) err('table.team_roles 应为 5 行');

// 5 token 唯一
const tokenOwner = new Map();
for (const e of entries) {
  for (const t of e.cellTokens || []) {
    if (tokenOwner.has(t) && tokenOwner.get(t) !== e.id) err(`单元格 token 跨表重复: ${t}`);
    tokenOwner.set(t, e.id);
  }
}

// 输出
const kinds = {};
for (const e of entries) kinds[e.kind] = (kinds[e.kind] || 0) + 1;
console.log('S8 表格蓝图校验');
console.log(`条目 ${entries.length}，物理表 ${physical}，类型 ${JSON.stringify(kinds)}`);
console.log(`语义单元格 token ${tokenOwner.size} 条`);
for (const w of warns) console.log(`警告: ${w}`);
if (errors.length) {
  for (const e of errors) console.log(`失败: ${e}`);
  console.log(`结论: 不通过（${errors.length} 项）`);
  process.exit(1);
}
console.log('结论: 通过');
