#!/usr/bin/env node
/**
 * fill-all.mjs — 产物填充全链路编排（S21）
 * 用法：node fill-all.mjs <template.docx> <data.json> <provenance.json> <out.docx> [--keep-work]
 * 顺序：fill-instances → apply-switches → fill-tables → fill-text → fill-images
 * 中间产物落 verify/_work/，任一步失败即终止并报告步骤号。
 */
import fs from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { dirname, join, resolve } from 'node:path';

const here = dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2).filter(a => a !== '--keep-work');
const [TPL, DATA, PROV, OUT] = args;
if (!TPL || !DATA || !PROV || !OUT) {
  console.error('用法: node fill-all.mjs <template.docx> <data.json> <provenance.json> <out.docx> [--keep-work]');
  process.exit(1);
}

const work = join(here, '..', 'verify', '_work');
fs.mkdirSync(work, { recursive: true });
const tables = join(here, '..', 'template', 'tables.json');

const steps = [
  { id: 'S1', name: 'fill-instances', script: 'fill-instances.mjs', args: (i, o) => [i, DATA, o] },
  { id: 'S2', name: 'apply-switches', script: 'apply-switches.mjs', args: (i, o) => [i, DATA, o] },
  // S3 依赖 S2 的删除节清单（<S2产物>.removed.json）跳过被删节蓝图，避免顺序对齐错位
  { id: 'S3', name: 'fill-tables', script: 'fill-tables.mjs', args: (i, o) => [i, tables, DATA, o, outs[1] + '.removed.json', PROV] },
  { id: 'S4', name: 'fill-text', script: 'fill-text.mjs', args: (i, o) => [i, DATA, PROV, o, outs[1] + '.removed.json'] },
  { id: 'S5', name: 'fill-images', script: 'fill-images.mjs', args: (i, o) => [i, DATA, o] },
  { id: 'S6', name: 'fill-appendix', script: 'fill-appendix.mjs', args: (i, o) => [i, DATA, o] }
];
const outs = steps.map((s) => join(work, `${s.id}_${s.name}.docx`));
outs[steps.length - 1] = resolve(OUT);

let current = resolve(TPL);
for (let si = 0; si < steps.length; si++) {
  const s = steps[si];
  const out = outs[si];
  console.log(`===== ${s.id} ${s.name} =====`);
  try {
    execFileSync('node', [join(here, s.script), ...s.args(current, out)], { stdio: ['ignore', 'pipe', 'pipe'] })
      .toString().trim().split('\n').forEach(l => console.log('  ' + l));
  } catch (e) {
    console.error(`步骤 ${s.id} ${s.name} 失败：`);
    console.error(String(e.stdout ?? '').trim());
    console.error(String(e.stderr ?? '').trim());
    process.exit(1);
  }
  current = out;
}
console.log(`终态产物：${resolve(OUT)}`);
if (!process.argv.includes('--keep-work')) {
  // 中间产物保留在 verify/_work 供审计，仅提示不删除
}
console.log('中间产物目录：' + work);
