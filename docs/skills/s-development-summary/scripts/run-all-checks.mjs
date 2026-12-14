#!/usr/bin/env node
/**
 * run-all-checks.mjs — 一键校验（模板级 V / 数据契约级 D / 产物级 F）
 * 用法：
 *   node run-all-checks.mjs <template.docx> <tables.json> <data.json> <provenance.json> [filled.docx]
 *   node run-all-checks.mjs --mock           # 用 fixtures/mock 默认跑一遍（含 fill-all → filled.docx）
 *   node run-all-checks.mjs --variant        # 用 fixtures/mock-variant 默认跑一遍
 * 退出码：全部通过=0，任一失败=1
 */
import fs from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
function dirname(p) { return path.dirname(p); }
const join = (...a) => path.join(...a);
const resolve = path.resolve;

function argValue(name) {
  const hit = process.argv.slice(2).find(a => a.startsWith(`--${name}=`));
  return hit ? hit.slice(hit.indexOf('=') + 1) : null;
}
function hasFlag(name) { return process.argv.slice(2).includes(`--${name}`); }

const isMock = hasFlag('mock');
const isVariant = hasFlag('variant');

let TPL, TABLES, DATA, PROV, FILLED;

if (isMock || isVariant) {
  const base = resolve(here, '..');
  const fixtures = join(base, 'fixtures');
  TPL = join(base, 'template', 'template.docx');
  TABLES = join(base, 'template', 'tables.json');
  const suffix = isVariant ? '-variant' : '';
  DATA = join(fixtures, `mock-extract${suffix}.json`);
  PROV = join(fixtures, `mock-provenance${suffix}.json`);
  // 先跑 fill-all 得到 filled.docx
  const work = join(base, '_work', `run-check-${suffix || 'mock'}`);
  fs.mkdirSync(work, { recursive: true });
  FILLED = join(work, 'filled.docx');
  console.log(`===== fill-all（${isVariant ? 'variant' : 'mock'}） =====`);
  try {
    execFileSync('node', [join(here, 'fill-all.mjs'), TPL, DATA, PROV, FILLED], { stdio: 'pipe' })
      .toString().trim().split('\n').forEach(l => console.log('  ' + l));
  } catch (e) {
    console.error('fill-all 失败：');
    console.error(String(e.stderr ?? e.stdout ?? '').trim());
    process.exit(1);
  }
} else {
  const args = process.argv.slice(2).filter(a => !a.startsWith('--'));
  [TPL, TABLES, DATA, PROV, FILLED] = args;
}

const base = resolve(here, '..');
const tmpDir = join(base, '_work', 'check-all');
fs.mkdirSync(tmpDir, { recursive: true });
// check-closure ???????? tables.json ? chapter-contract.json?
for (const [src, name] of [[TABLES, 'tables.json'], [join(base, 'template', 'chapter-contract.json'), 'chapter-contract.json']]) {
  if (src && fs.existsSync(src)) fs.copyFileSync(src, join(tmpDir, name));
}

const results = [];
function run(label, script, args) {
  const fullScript = join(here, script);
  if (!fs.existsSync(fullScript)) {
    console.log(`⚠ 跳过（脚本不存在）：${label}`);
    results.push({ label, pass: null, detail: '脚本不存在' });
    return null;
  }
  console.log(`\n===== ${label} =====`);
  try {
    const out = execFileSync('node', [fullScript, ...args], { stdio: 'pipe' }).toString().trim();
    console.log(out);
    results.push({ label, pass: true, detail: out.slice(-500) });
    return true;
  } catch (e) {
    const detail = String(e.stdout ?? '').trim() + '\n' + String(e.stderr ?? '').trim();
    console.error(`✗ ${label} 失败：`);
    console.error(detail.slice(-1000));
    results.push({ label, pass: false, detail: detail.slice(-500) });
    return false;
  }
}

// ===== 模板级校验 =====
run('V 模板蓝图完整性', 'check-tables.mjs', [TABLES]);
run('V token 双向闭合', 'check-closure.mjs', [TPL, tmpDir]);

// ===== 数据契约级 =====
run('D 抽取数据合规', 'check-extract.mjs', [`--data=${DATA}`, `--provenance=${PROV}`]);

// ===== 产物级（有 filled.docx 才跑）=====
if (FILLED && fs.existsSync(FILLED)) {
  run('F 产物填充正确性', 'check-fill.mjs', [FILLED, DATA, PROV]);
} else {
  console.log('\n⚠ 跳过 F 级校验（未提供 filled.docx）');
}

// ===== 汇总 =====
console.log('\n\n========== 汇总 ==========');
const pass = results.filter(r => r.pass === true).length;
const fail = results.filter(r => r.pass === false).length;
const skip = results.filter(r => r.pass === null).length;
console.log(`模板级 + 数据契约级 + 产物级：通过 ${pass} / 失败 ${fail} / 跳过 ${skip}`);
if (fail > 0) {
  console.log('\n失败项：');
  results.filter(r => r.pass === false).forEach(r => console.log(`  ✗ ${r.label}`));
  process.exit(1);
} else {
  console.log('\n✅ 全部通过');
  process.exit(0);
}
