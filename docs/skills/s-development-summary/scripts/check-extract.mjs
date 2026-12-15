#!/usr/bin/env node
/**
 * check-extract.mjs — L4 数据契约校验（D1 schema 合规 / D2 必填覆盖 / D3 格式 / D4 一致性组 / D5 派生勾稽 / D6 行数约束 / D7 溯源完整 / D8 不可编造守卫 / D10 开关联动）
 * 用法：node check-extract.mjs [--data=路径] [--provenance=路径]
 * 退出码：0 通过；1 存在 fail
 * D7/D8 仅在提供 --provenance 时启用；D5 参考级判定以告警输出，不阻断
 */
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join, resolve } from 'node:path';
import { inSkippedSection, inputSkipped } from './skip-util.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const root = join(here, '..');

function argValue(name) {
  const hit = process.argv.slice(2).find(a => a.startsWith(`--${name}=`));
  return hit ? hit.slice(name.length + 3) : null;
}
const dataFile = resolve(argValue('data') ?? join(here, 'fixtures', 'mock-extract.json'));
const provFile = argValue('provenance') ? resolve(argValue('provenance')) : null;

const schema = JSON.parse(readFileSync(join(root, 'template', 'extract-schema.json'), 'utf8'));
const data = JSON.parse(readFileSync(dataFile, 'utf8'));
const provenance = provFile ? JSON.parse(readFileSync(provFile, 'utf8')) : null;

const errors = [];   // { rule, path, message }
const notes = [];    // 非阻断提示
const checked = [];  // 非空字段台账 { path, type, value }，供 D7/D8 使用
const tally = { D1: 0, D2: 0, D3: 0, D4: 0, D5: 0, D6: 0, D7: 0, D8: 0, D10: 0 };
const warns = [];    // 参考级告警（不阻断）

function fail(rule, path, message) { errors.push({ rule, path, message }); tally[rule]++; }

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
  const v = get(data, `switches.${name}`);
  return v !== false;
}

function isPending(path) {
  return provenance?.[path]?.status === 'pending';
}

const TYPE_CHECKERS = {
  string: v => typeof v === 'string',
  'string[]': v => Array.isArray(v) && v.every(x => typeof x === 'string'),
  date: v => typeof v === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(v),
  date_cn: v => typeof v === 'string' && /^\d{4}年\d{1,2}月\d{1,2}日$/.test(v),
  date_or_year: v => typeof v === 'string' && (/^\d{4}-\d{2}-\d{2}$/.test(v) || /^\d{4}$/.test(v)),
  number: v => typeof v === 'string' && /^\d+$/.test(v),
  enum: (v, f) => typeof v === 'string' && f.enum.includes(v)
};

function checkField(container, field, basePath) {
  const path = basePath ? `${basePath}.${field.name}` : field.name;
  const value = container?.[field.name];
  const provenanceOptional = path.startsWith('skipped_inputs[');

  // D1 存在性与类型
  if (value === undefined || value === null) {
    if (field.required) {
      if (isPending(path)) { notes.push(`D2 待填：${path}`); return; }
      fail('D1', path, '必填字段缺失');
    }
    return;
  }
  // 空串且已登记 pending：直接放行（date/number 等类型校验器不接受空串，pending 豁免须在格式检查前生效）
  if (typeof value === 'string' && value.trim() === '' && isPending(path)) {
    if (field.required) { notes.push(`D2 待填：${path}`); return; }
  }
  const checker = TYPE_CHECKERS[field.type] ?? TYPE_CHECKERS.string;
  if (!checker(value, field)) {
    fail('D3', path, `类型/格式不符：期望 ${field.type}${field.enum ? `（${field.enum.join('/')})` : ''}，实际 ${JSON.stringify(value)}`);
    return;
  }
  if (field.pattern && typeof value === 'string' && !new RegExp(field.pattern).test(value)) {
    fail('D3', path, `格式不符：${JSON.stringify(value)} 不匹配 ${field.pattern}`);
  }
  // D2 必填非空
  if (field.required && typeof value === 'string' && value.trim() === '') {
    if (isPending(path)) { notes.push(`D2 待填：${path}`); return; }
    fail('D2', path, '必填字段为空串');
  }
  if (field.required && Array.isArray(value) && value.length === 0) {
    fail('D2', path, '必填数组为空');
  }
  const nonEmpty = !(typeof value === 'string' && value.trim() === '') && !(Array.isArray(value) && value.length === 0);
  if (nonEmpty && !provenanceOptional) checked.push({ path, type: field.type, value });
}

function checkArray(arrDef, key, rows, basePath) {
  const path = basePath ? `${basePath}.${key}` : key;
  if (!Array.isArray(rows)) { fail('D1', `${path}[]`, '期望数组'); return; }

  // D6 行数约束
  const len = rows.length;
  if (len < arrDef.min) {
    if (len === 0 && arrDef.emptyStrategy) {
      notes.push(`D6 空表：${path}[] 按 ${arrDef.emptyStrategy} 处理`);
    } else {
      fail('D6', `${path}[]`, `行数 ${len} 少于下限 ${arrDef.min}`);
    }
  }
  if (len > arrDef.max) fail('D6', `${path}[]`, `行数 ${len} 超过上限 ${arrDef.max}`);

  rows.forEach((row, i) => {
    const rowPath = `${path}[${i}]`;
    if (row == null || typeof row !== 'object' || Array.isArray(row)) {
      fail('D1', rowPath, '行必须是对象'); return;
    }
    for (const f of arrDef.fields) checkField(row, f, rowPath);
    // D1 严格字段集（嵌套数组键除外）
    const allowed = new Set([...arrDef.fields.map(f => f.name), ...(arrDef.nested ? [arrDef.nested.path.replace('[]', '')] : [])]);
    for (const k of Object.keys(row)) {
      if (!allowed.has(k)) fail('D1', `${rowPath}.${k}`, '未声明的多余字段');
    }
    if (arrDef.nested) {
      const nestedKey = arrDef.nested.path.replace('[]', '');
      if (row[nestedKey] === undefined) { fail('D1', `${rowPath}.${nestedKey}[]`, '嵌套数组缺失'); return; }
      checkArray(arrDef.nested, nestedKey, row[nestedKey], rowPath);
    }
  });
}

// ---- 标量区 ----
for (const s of schema.scalars) {
  if (s.derived) {
    // 派生字段不参与必填/类型校验，但已落值时登记为已检查，避免被误判为孤立溯源
    const v = get(data, s.path);
    if (typeof v === 'string' && v.trim() !== '') checked.push({ path: s.path, type: s.type, value: v });
    continue;
  }
  if (!switchOn(s.conditionalOn)) { notes.push(`跳过（开关 ${s.conditionalOn} 关闭）：${s.path}`); continue; }
  const value = get(data, s.path);
  const leaf = s.path.split('.').pop();
  const parent = get(data, s.path.split('.').slice(0, -1).join('.'));
  checkField(parent ?? {}, { ...s, name: leaf }, s.path.split('.').slice(0, -1).join('.'));
  void value;
}

// ---- 数组区 ----
for (const arr of schema.arrays) {
  if (!switchOn(arr.conditionalOn)) { notes.push(`跳过（开关 ${arr.conditionalOn} 关闭）：${arr.path}`); continue; }
  if (arr.skipIfInputSkipped && inputSkipped(data, arr.skipIfInputSkipped)) {
    notes.push(`跳过（输入 ${arr.skipIfInputSkipped} 已跳过）：${arr.path}`);
    continue;
  }
  const key = arr.path.replace('[]', '');
  const rows = get(data, key);
  if (rows === undefined) {
    if (arr.min > 0 && !arr.emptyStrategy) fail('D1', `${key}[]`, '数组缺失');
    else notes.push(`D6 空表：${key}[] 缺省，按 ${arr.emptyStrategy ?? 'min=0'} 处理`);
    continue;
  }
  checkArray(arr, key, rows, '');
}

// ---- 对象区 ----
for (const obj of schema.objects) {
  if (!switchOn(obj.conditionalOn)) { notes.push(`跳过（开关 ${obj.conditionalOn} 关闭）：${obj.path}`); continue; }
  const container = get(data, obj.path);
  if (container == null || typeof container !== 'object') { fail('D1', obj.path, '对象缺失'); continue; }
  for (const f of obj.fields) checkField(container, f, obj.path);
}

// ---- 叙述区 ----
for (const sec of schema.prose) {
  if (!switchOn(sec.conditionalOn)) { notes.push(`跳过（开关 ${sec.conditionalOn} 关闭）：prose.${sec.section}`); continue; }
  if (inSkippedSection(data, sec.section)) { notes.push(`跳过（阶段已跳过）：prose.${sec.section}`); continue; }
  const container = data.prose?.[sec.section];
  if (container == null || typeof container !== 'object') { fail('D1', `prose.${sec.section}`, '叙述节缺失'); continue; }
  for (const f of sec.fields) checkField(container, f, `prose.${sec.section}`);
}

// ---- D7 溯源完整 / D8 不可编造守卫 ----
if (provenance) {
  const checkedSet = new Set(checked.map(c => c.path));
  for (const c of checked) {
    const rec = provenance[c.path];
    if (!rec) { fail('D7', c.path, '非空字段缺少溯源记录'); continue; }
    const st = rec.status;
    if (!['filled', 'generic', 'pending'].includes(st)) { fail('D7', c.path, `非法溯源状态：${JSON.stringify(st)}`); continue; }
    if (st === 'filled') {
      if (!['script', 'ai', 'manual'].includes(rec.method)) fail('D7', c.path, `filled 状态 method 非法：${JSON.stringify(rec.method)}`);
      if (typeof rec.source_doc !== 'string' || rec.source_doc.trim() === '') fail('D7', c.path, 'filled 状态缺少 source_doc');
    }
    if (st === 'pending') {
      if (typeof rec.note !== 'string' || rec.note.trim() === '') fail('D7', c.path, 'pending 状态缺少 note 说明');
      notes.push(`D7 状态矛盾：${c.path} 有值但标记 pending`);
    }
    if (st === 'generic') {
      if (typeof rec.note !== 'string' || rec.note.trim() === '') fail('D7', c.path, 'generic 状态缺少 note 说明');
      if (!c.path.startsWith('prose.')) fail('D8', c.path, 'generic 仅允许 prose 字段');
      if (!['string', 'string[]'].includes(c.type)) fail('D8', c.path, `数字/日期/枚举类字段不得 generic（type=${c.type}）`);
      const text = Array.isArray(c.value) ? c.value.join('') : String(c.value);
      if (/\d/.test(text)) fail('D8', c.path, 'generic 表述含数字，存在项目特异事实');
    }
  }
  for (const k of Object.keys(provenance)) {
    if (!checkedSet.has(k) && provenance[k]?.status !== 'pending') notes.push(`D7 孤立溯源条目（数据无对应非空字段）：${k}`);
  }
} else {
  notes.push('未提供 --provenance，跳过 D7/D8');
}

// ---- D4 一致性组 / D5 派生勾稽 / D10 开关联动 ----
const num = v => (typeof v === 'string' && /^\d+$/.test(v)) ? Number(v) : null;
const leadNum = v => { const m = /(\d+)/.exec(String(v ?? '')); return m ? Number(m[1]) : null; };
const splitCn = s => String(s ?? '').split(/[、，,。；;\s]+/).map(x => x.trim()).filter(Boolean);

// G1 系统名：software[].system_name 与 prose 引用须等于 meta.system.name
// 注意：prose 章节键含点号（如 "5.2"），不能用 get() 寻址，须直接按键访问
const proseAt = (section, field) => data.prose?.[section]?.[field];
const sysName = data.meta?.system?.name;
if (sysName) {
  (data.software ?? []).forEach((r, i) => {
    if (r?.system_name && r.system_name !== sysName) fail('D4', `software[${i}].system_name`, `G1 与 meta.system.name 不一致：${r.system_name} ≠ ${sysName}`);
  });
  for (const [sec, fld] of [['5.2', 'system_ref'], ['13.1', 'engineering_ref'], ['13.3', 'delivery_ref']]) {
    const v = proseAt(sec, fld);
    if (v && v !== sysName) fail('D4', `prose.${sec}.${fld}`, `G1 与 meta.system.name 不一致：${v} ≠ ${sysName}`);
  }
}

// G2 开发方：org.developer.name 与 software[].developer 同值
const devName = data.org?.developer?.name;
if (devName) {
  (data.software ?? []).forEach((r, i) => {
    if (r?.developer && r.developer !== devName) fail('D4', `software[${i}].developer`, `G2 与 org.developer.name 不一致：${r.developer} ≠ ${devName}`);
  });
}

// G4 模块清单：modules[].name 序列 = prose.5.2.function_list = prose.5.5.module_list
const moduleNames = (data.modules ?? []).map(m => m?.name).filter(Boolean);
if (moduleNames.length) {
  for (const [sec, fld] of [['5.2', 'function_list'], ['5.5', 'module_list']]) {
    const v = proseAt(sec, fld);
    if (v) {
      const list = splitCn(v);
      if (list.join('、') !== moduleNames.join('、')) fail('D4', `prose.${sec}.${fld}`, `G4 模块清单不一致：${list.join('、')} ≠ ${moduleNames.join('、')}`);
    }
  }
  const ms = proseAt('13.2', 'module_summary');
  if (ms) {
    const missing = moduleNames.filter(n => !String(ms).includes(n));
    if (missing.length) warns.push(`G4 模块综述参考：prose.13.2.module_summary 未覆盖 ${missing.join('、')}`);
  }
  const stNames = [...new Set((data.selftest ?? []).map(r => r?.name).filter(Boolean))];
  const uncovered = moduleNames.filter(n => !stNames.some(s => s.includes(n) || n.includes(s)));
  if (uncovered.length) warns.push(`G4 自测覆盖参考：${uncovered.join('、')} 未见同名自测项`);
}

// G6 阶段日期：prose.5.1.phase_names 序列 = phases[].name；actual_date 不晚于 check_date
const phaseNames = (data.phases ?? []).map(p => p?.name).filter(Boolean);
const pn = proseAt('5.1', 'phase_names');
if (phaseNames.length && pn) {
  const list = splitCn(pn);
  if (list.join('、') !== phaseNames.join('、')) fail('D4', 'prose.5.1.phase_names', `G6 阶段名序列不一致：${list.join('、')} ≠ ${phaseNames.join('、')}`);
}
(data.phases ?? []).forEach((p, i) => {
  const cn = /^(\d{4})年(\d{1,2})月(\d{1,2})日$/.exec(p?.check_date ?? '');
  if (cn && p?.actual_date) {
    const checkIso = `${cn[1]}-${cn[2].padStart(2, '0')}-${cn[3].padStart(2, '0')}`;
    if (p.actual_date > checkIso) warns.push(`G6 日期互洽参考：phases[${i}] actual_date ${p.actual_date} 晚于 check_date ${checkIso}`);
  }
});

// G7 交付软件：deliverables.software[].name 须在 software[].name 清单内
const swNames = new Set((data.software ?? []).map(r => r?.name).filter(Boolean));
(data.deliverables?.software ?? []).forEach((r, i) => {
  if (r?.name && !swNames.has(r.name)) fail('D4', `deliverables.software[${i}].name`, `G7 交付软件不在 software[] 清单内：${r.name}`);
});

// G3 文档编号：四段拼接一致，且任一段不得重复（防项目代号粘连系统简称）
{
  const segs = [data.org?.code_prefix, data.meta?.project?.code, data.meta?.system?.short, data.doc?.type_code]
    .map((v) => (typeof v === 'string' ? v.trim() : ''));
  const expected = segs.join('-');
  const actual = data.meta?.doc?.identifier;
  if (segs.some((v) => v === '')) {
    fail('D4', 'meta.doc.identifier', 'G3 编号四段不完整，无法拼接');
  } else if (actual !== expected) {
    fail('D4', 'meta.doc.identifier', `G3 文档编号不符：${JSON.stringify(actual)} ≠ ${expected}`);
  }
  if (typeof actual === 'string' && actual !== '') {
    const parts = actual.split('-');
    if (parts.length !== 4) fail('D4', 'meta.doc.identifier', `G3 编号应为 4 段，实际 ${parts.length} 段：${actual}`);
    const seen = new Set();
    for (const p of parts) {
      if (seen.has(p)) fail('D4', 'meta.doc.identifier', `G3 编号存在重复段「${p}」：${actual}`);
      seen.add(p);
    }
  }
}

// G7 引用文档表语义护栏：表2 仅收录外部研制依据（标准/合同附件类）
// ——项目自身文档不得入表；与 fixed_docs 固定行（招标/合同/技术协议）重复的文件不得入表
{
  const SELF_DOC_RE = /(需求规格|需求分析报告|设计说明|测试计划|测试说明|测试记录|测试报告|评审记录|评审汇编|归零台账|研制总结|交付清单|培训教材|操作手册|管理员手册|用户手册|安装部署手册)/;
  const fixedCodes = ['bid', 'contract', 'biz_tech']
    .map((k) => get(data, `fixed_docs.${k}.code`))
    .filter((v) => typeof v === 'string' && v.trim() !== '' && v !== '/');
  (data.references ?? []).forEach((r, i) => {
    if (typeof r?.name === 'string' && SELF_DOC_RE.test(r.name))
      fail('D4', `references[${i}].name`, `G7 引用文档表仅收录外部研制依据，项目自身文档不得入表：「${r.name}」`);
    if (typeof r?.code === 'string' && fixedCodes.includes(r.code))
      fail('D4', `references[${i}].code`, `G7 与研制依据文档表固定行重复：「${r.code}」`);
  });
}

// G5/G8 说明
notes.push('D4 G5 评审四表：派生/单源结构，数据内无重复存储可比对，跳过');
notes.push('D4 G8 指标映射：contract_metrics 与 metrics 语义比对需人工复核，跳过');

// D5 勾稽（等式 fail，参考 warn）
const stt = data.system_test;
if (stt) {
  const sum4 = ['func_cases', 'perf_cases', 'interface_cases', 'other_cases'].map(k => num(stt[k]));
  if (sum4.every(v => v !== null) && num(stt.total_cases) !== null && sum4.reduce((a, b) => a + b, 0) !== num(stt.total_cases))
    fail('D5', 'system_test.total_cases', `用例合计不符：func+perf+interface+other=${sum4.reduce((a, b) => a + b, 0)} ≠ total=${stt.total_cases}`);
  if (num(stt.completeness_cases) !== null && num(stt.total_cases) !== null && num(stt.completeness_cases) !== num(stt.total_cases))
    warns.push(`D5 完备性口径参考：completeness_cases ${stt.completeness_cases} ≠ total_cases ${stt.total_cases}`);
  const execParts = ['passed_cases', 'partial_cases', 'failed_cases'].map(k => num(stt[k]));
  if (execParts.every(v => v !== null) && num(stt.executed_cases) !== null && execParts.reduce((a, b) => a + b, 0) !== num(stt.executed_cases))
    fail('D5', 'system_test.executed_cases', `执行分解不符：passed+partial+failed=${execParts.reduce((a, b) => a + b, 0)} ≠ executed=${stt.executed_cases}`);
  if (num(stt.executed_cases) !== null && num(stt.not_executed_cases) !== null && num(stt.total_cases) !== null
    && num(stt.executed_cases) + num(stt.not_executed_cases) !== num(stt.total_cases))
    fail('D5', 'system_test.executed_cases', `executed ${stt.executed_cases} + not_executed ${stt.not_executed_cases} ≠ total ${stt.total_cases}`);
}
(data.selftest ?? []).forEach((r, i) => {
  const c = num(r?.case_count), p = num(r?.pass_count);
  if (c !== null && p !== null && p > c) fail('D5', `selftest[${i}].pass_count`, `通过数 ${p} 超过用例数 ${c}`);
});
(data.reviews ?? []).forEach((r, i) => {
  const f = leadNum(r?.found);
  if (f !== null && Array.isArray(r?.opinions) && f < r.opinions.length) warns.push(`D5 评审闭环参考：reviews[${i}] found=${f} 少于 opinions ${r.opinions.length} 条`);
});
const tic = num(proseAt('8.1', 'tech_issue_count'));
if (tic !== null && tic !== (data.tech_issues ?? []).length)
  fail('D5', 'prose.8.1.tech_issue_count', `问题计数不符：${tic} ≠ tech_issues ${(data.tech_issues ?? []).length} 条`);
const ic = num(proseAt('7.3', 'issue_count'));
const foundSum = (data.reviews ?? []).reduce((a, r) => a + (leadNum(r?.found) ?? 0), 0);
if (ic !== null && foundSum > 0 && ic !== foundSum)
  warns.push(`D5 问题计数参考：7.3 issue_count ${ic} 与 reviews found 汇总 ${foundSum} 不一致`);
// tasks_text 为表格安全引入的派生字段，必须与 tasks[].content 严格同步，防止两套口径漂移
(data.phases ?? []).forEach((p, i) => {
  if (p?.tasks_text === undefined || p?.tasks_text === '') return;
  const joined = (p.tasks ?? []).map(t => String(t?.content ?? '')).join('；');
  if (p.tasks_text !== joined)
    fail('D5', `phases[${i}].tasks_text`, `任务文本与 tasks[].content 不符：「${p.tasks_text}」 ≠ 「${joined}」`);
});

// D10 开关联动
const modelsRows = get(data, 'deliverables.models');
const modelsEmpty = !Array.isArray(modelsRows) || modelsRows.length === 0;
const modelsOn = get(data, 'switches.models') === true;
if (modelsOn && modelsEmpty) fail('D10', 'switches.models', '开关开但 deliverables.models[] 为空');
if (!modelsOn && !modelsEmpty) fail('D10', 'deliverables.models[]', '开关关但 deliverables.models[] 非空');
const condItems = [
  ...schema.scalars.filter(s => s.conditionalOn).map(s => ({ path: s.path, on: s.conditionalOn, getv: () => get(data, s.path) })),
  ...schema.arrays.filter(a => a.conditionalOn).map(a => ({ path: a.path.replace('[]', ''), on: a.conditionalOn, getv: () => get(data, a.path.replace('[]', '')) })),
  ...schema.objects.filter(o => o.conditionalOn).map(o => ({ path: o.path, on: o.conditionalOn, getv: () => get(data, o.path) })),
  ...schema.prose.filter(p => p.conditionalOn).map(p => ({ path: `prose.${p.section}`, on: p.conditionalOn, getv: () => data.prose?.[p.section] }))
];
const isEmptyVal = v => v === undefined || v === null
  || (typeof v === 'string' && v.trim() === '')
  || (Array.isArray(v) && v.length === 0)
  || (typeof v === 'object' && !Array.isArray(v) && Object.values(v).every(isEmptyVal));
for (const it of condItems) {
  if (switchOn(it.on)) continue;
  if (!isEmptyVal(it.getv())) fail('D10', it.path, `开关 ${it.on} 关闭但关联数据源非空`);
}

// ---- 汇总 ----
console.log(`数据文件：${dataFile}`);
console.log(`契约文件：extract-schema.json v${schema.version}`);
if (provenance) console.log(`溯源文件：${provFile}`);
console.log('');

if (notes.length) {
  console.log('提示：');
  for (const n of notes) console.log(`  - ${n}`);
  console.log('');
}

if (warns.length) {
  console.log('告警（不阻断）：');
  for (const w of warns) console.log(`  - ${w}`);
  console.log('');
}

const counts = { D1: 0, D2: 0, D3: 0, D4: 0, D5: 0, D6: 0, D7: 0, D8: 0, D10: 0 };
for (const e of errors) counts[e.rule]++;
console.log(`D1 schema 合规：${counts.D1 === 0 ? '通过' : `${counts.D1} 处失败`}`);
console.log(`D2 必填覆盖：${counts.D2 === 0 ? '通过' : `${counts.D2} 处失败`}`);
console.log(`D3 格式校验：${counts.D3 === 0 ? '通过' : `${counts.D3} 处失败`}`);
console.log(`D4 一致性组：${counts.D4 === 0 ? '通过' : `${counts.D4} 处失败`}`);
console.log(`D5 派生勾稽：${counts.D5 === 0 ? '通过' : `${counts.D5} 处失败`}${warns.length ? `（另 ${warns.length} 条参考级告警）` : ''}`);
console.log(`D6 行数约束：${counts.D6 === 0 ? '通过' : `${counts.D6} 处失败`}`);
if (provenance) {
  console.log(`D7 溯源完整：${counts.D7 === 0 ? '通过' : `${counts.D7} 处失败`}`);
  console.log(`D8 不可编造：${counts.D8 === 0 ? '通过' : `${counts.D8} 处失败`}`);
} else {
  console.log('D7 溯源完整：跳过（未提供溯源文件）');
  console.log('D8 不可编造：跳过（未提供溯源文件）');
}
console.log(`D10 开关联动：${counts.D10 === 0 ? '通过' : `${counts.D10} 处失败`}`);

if (errors.length) {
  console.log('\n失败明细：');
  for (const e of errors) console.log(`  [${e.rule}] ${e.path} — ${e.message}`);
  process.exit(1);
}
console.log(`\n结论：D1/D2/D3/D4/D5/D6${provenance ? '/D7/D8' : ''}/D10 全部通过`);
