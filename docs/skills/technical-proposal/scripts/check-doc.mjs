#!/usr/bin/env node
/**
 * 总体技术方案机械校验脚本（Node 版，无需 Python）
 * 用法：
 *   node <技能根目录>/scripts/check-doc.mjs --project generated-projects/<项目名> --mode=generate
 *   node <技能根目录>/scripts/check-doc.mjs --project generated-projects/<项目名> --mode=update --snapshot generated-projects/<项目名>/overall-technical-proposal_<时间戳>.md
 *   node <技能根目录>/scripts/check-doc.mjs --project generated-projects/<项目名> --mode=generate --ledger=generated-projects/<项目名>/work/fact-ledger.md
 *   node <技能根目录>/scripts/check-doc.mjs --project generated-projects/<项目名> --doc=generated-projects/<项目名>/other.md
 * 未指定 --ledger 时自动探测 <项目目录>/work/fact-ledger.md；不存在则跳过台账校验。
 * 只报告，不修改文件。硬性问题存在时退出码为 1。
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = process.cwd();
// 技能根目录按脚本自身位置解析，避免技能安装到全局目录后找不到 references
const SKILL_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const args = process.argv.slice(2);
const opt = { project: '', mode: 'generate', snapshot: '', ledger: '', doc: '', json: false };
// 同时支持 --key=value 与 --key value 两种写法
for (let i = 0; i < args.length; i++) {
  const a = args[i];
  const eq = a.indexOf('=');
  const key = eq >= 0 ? a.slice(0, eq) : a;
  const val = eq >= 0 ? a.slice(eq + 1) : undefined;
  if (key === '--json') opt.json = true;
  else if (key === '--project') opt.project = val ?? (args[++i] || '');
  else if (key === '--mode') opt.mode = val ?? (args[++i] || '');
  else if (key === '--snapshot') opt.snapshot = val ?? (args[++i] || '');
  else if (key === '--ledger') opt.ledger = val ?? (args[++i] || '');
  else if (key === '--doc') opt.doc = val ?? (args[++i] || '');
}
if (!opt.project) {
  console.log('缺少 --project 参数，例如 --project=generated-projects/<项目名>');
  process.exit(2);
}

const errors = [];
const warnings = [];
const infos = [];
const add = (list, file, line, msg) => list.push({ file, line, msg });

const read = (p) => fs.readFileSync(p, 'utf8');

// ---------- 1. 定位主文档 ----------
const projDir = path.resolve(ROOT, opt.project);
const docPath = opt.doc ? path.resolve(ROOT, opt.doc) : path.join(projDir, 'overall-technical-proposal.md');
if (!fs.existsSync(docPath)) {
  console.log(`未找到主文档：${docPath}`);
  process.exit(2);
}
const doc = read(docPath);
const lines = doc.split(/\r?\n/);
const rel = (p) => path.relative(ROOT, p).replace(/\\/g, '/');

// ---------- 2. 结构：空标题、编号重复 ----------
const headings = [];
lines.forEach((l, i) => {
  const m = l.match(/^(#{2,5})\s+(\d+(?:\.\d+)*)\s+(.+)$/);
  if (m) headings.push({ line: i + 1, level: m[1].length, num: m[2], title: m[3], raw: l });
});

for (let i = 0; i < headings.length; i++) {
  const h = headings[i];
  const next = headings[i + 1];
  const body = lines.slice(h.line, (next ? next.line - 1 : lines.length)).filter((x) => x.trim() !== '');
  const noChild = !next || next.level <= h.level;
  if (body.length === 0 && noChild) add(errors, rel(docPath), h.line, `空章节：${h.num} ${h.title}`);
}

const seen = new Map();
for (const h of headings) {
  if (seen.has(h.num)) add(errors, rel(docPath), h.line, `章节号重复：${h.num}（首次出现在第 ${seen.get(h.num)} 行）`);
  else seen.set(h.num, h.line);
}

// ---------- 3. 结构比例：按所用版本模板逐章比对直接子节数（缺节才报错，合法展开不计） ----------
const ledgerForBase = opt.ledger ? path.resolve(ROOT, opt.ledger) : path.join(projDir, 'work', 'fact-ledger.md');
let baseVersion = '';
if (fs.existsSync(ledgerForBase)) {
  const lm = read(ledgerForBase).match(/\|\s*模板版本 BASE\s*\|\s*([^|]+?)\s*\|/);
  if (lm) baseVersion = lm[1].trim();
}
const tplPath = baseVersion ? path.join(SKILL_ROOT, 'references', baseVersion, 'template.md') : '';
const tplTxt = tplPath && fs.existsSync(tplPath) ? read(tplPath) : '';
const tplHeadings = [];
tplTxt.split(/\r?\n/).forEach((l) => {
  const m = l.match(/^(#{2,5})\s+(\d+(?:\.\d+)*)\s+(.+)$/);
  if (m) tplHeadings.push({ level: m[1].length, num: m[2], title: m[3].trim() });
});
const directChildren = (list, h) => list.filter((x) => x.level === h.level + 1 && x.num.startsWith(h.num + '.'));
// 章节身份优先按标题匹配（跳过/重编号后编号会变），标题匹配不到再退回编号匹配
const normTitle = (s) => s.replace(/[\s（）()【】\[\]]/g, '');
const docChapterOf = (t) => headings.find((h) => h.level === t.level && normTitle(h.title) === normTitle(t.title))
  || headings.find((h) => h.level === t.level && h.num === t.num);
if (tplTxt) {
  for (const t of tplHeadings.filter((h) => h.level === 2)) {
    const tplKids = directChildren(tplHeadings, t);
    if (tplKids.length < 2) continue;
    const d = docChapterOf(t);
    if (!d) continue;
    const docKids = directChildren(headings, d);
    if (docKids.length < tplKids.length) {
      add(errors, rel(docPath), d.line, `${d.num} ${d.title} 子节缺 ${tplKids.length - docKids.length} 节（模板 ${tplKids.length} 节，成稿 ${docKids.length} 节）`);
    }
  }
}

// ---------- 4. 占位符 ----------
const placeholderRules = [
  [/\[[^\]]{0,40}(说明|示例|填写|待填|填入|替换|技术实现)[^\]]{0,40}\]/g, '方括号占位说明'],
  [/\[n\]/gi, '[n] 占位符'],
  [/title-replace/gi, 'title-replace 占位符'],
  [/TODO/g, 'TODO 标记'],
  [/（待填）/g, '（待填）'],
];
lines.forEach((l, i) => {
  if (/^\s*```/.test(l)) return;
  for (const [re, name] of placeholderRules) {
    const m = l.match(re);
    if (m) add(errors, rel(docPath), i + 1, `${name}：${m[0].slice(0, 40)}`);
  }
});

const pendingCount = (doc.match(/【待填】/g) || []).length;
const pendingList = path.join(projDir, 'pending-data-checklist.md');
if (pendingCount && fs.existsSync(pendingList)) {
  infos.push(`【待填】 ${pendingCount} 处，已登记 pending-data-checklist.md`);
} else if (pendingCount) {
  add(warnings, rel(docPath), 0, `【待填】 ${pendingCount} 处，但未生成待补数据清单`);
}

// ---------- 5. 交叉引用有效性 ----------
const nums = new Set(headings.map((h) => h.num));
lines.forEach((l, i) => {
  if (/^\s*```/.test(l)) return;
  for (const re of [/详见\s*(\d+(?:\.\d+){1,3})/g, /见第\s*(\d+(?:\.\d+){1,3})\s*节/g]) {
    let m;
    while ((m = re.exec(l))) {
      if (!nums.has(m[1])) add(errors, rel(docPath), i + 1, `交叉引用指向不存在的章节：${m[1]}`);
    }
  }
});

// ---------- 6. AI 味：硬禁用词 ----------
const hardRules = [
  [/(本章|本节|下面|接下来|本部分)(将|给出|介绍|说明)/g, '章节导航句'],
  [/(综上所述|综上|由此可见|不难看出|总的来说|总而言之)/g, '总结套语'],
  [/(本项目落点为|本要求的设计落实详见|具体详见|如前述|不再赘述|此处不再展开)/g, '自指提醒'],
  [/(赋能|抓手|打通|沉淀|全方位|多维度|深层次|颗粒度)/g, '互联网腔'],
  [/(不仅[^。；]{0,20}(而且|更是)|既[^。；]{0,20}又[^。；]{0,20}|从[^。；]{0,12}到[^。；]{0,12}再到)/g, '模板腔句式'],
  [/(也就是说|换言之|简单来说)/g, '冗余解释'],
];
const softRules = [
  [/(显著提升|大幅提高|极大增强|有效保障|有力支撑|全面提升|持续优化)/g, '空泛评价（缺量化依据）'],
  [/具体而言/g, '冗余解释（低频可留）'],
];
const textLines = lines.map((l, i) => ({ l, i })).filter(({ l }) => !/^\s*```/.test(l));
for (const { l, i } of textLines) {
  const probe = l.replace(/闭环(控制|校验|回路|链路)/g, '闭环__OK__');
  for (const [re, name] of hardRules) {
    re.lastIndex = 0;
    let m;
    while ((m = re.exec(probe))) add(errors, rel(docPath), i + 1, `${name}：${m[0]}`);
  }
  for (const [re, name] of softRules) {
    re.lastIndex = 0;
    let m;
    while ((m = re.exec(l))) add(warnings, rel(docPath), i + 1, `${name}：${m[0]}`);
  }
}

// ---------- 7. 软提示：连接词密度与长句 ----------
const connectorCount = (doc.match(/首先|其次|最后|一方面|另一方面/g) || []).length;
const perK = Math.round((connectorCount / Math.max(doc.length, 1)) * 1000 * 10) / 10;
if (perK > 3) add(warnings, rel(docPath), 0, `连接词密度 ${perK}/千字，超过阈值 3`);
const longSentences = (doc.match(/[^。！？\n]{60,}[。！？]/g) || []).length;
if (longSentences > 0) infos.push(`超长句 ${longSentences} 处（>60 字），供人工判断是否拆分`);

// ---------- 8. 三版条数声明一致性 ----------
const refRoot = path.join(SKILL_ROOT, 'references');
if (fs.existsSync(refRoot)) {
  for (const name of fs.readdirSync(refRoot)) {
    const dir = path.join(refRoot, name);
    if (!fs.statSync(dir).isDirectory() || name.startsWith('_') || name.startsWith('.')) continue;
    const tpl = path.join(dir, 'template.md');
    const guide = path.join(dir, 'filling-guide.md');
    if (!fs.existsSync(tpl) || !fs.existsSync(guide)) continue;
    const t = read(tpl);
    const items = (t.match(/^\s*-\s*[A-H]\d*\s*(\[|［|【|验证动作)/gm) || []).length;
    const g = read(guide);
    const dm = g.match(/共\s*(\d+)\s*条/) || g.match(/\b(\d+)\s*条(?:（A~H|（A[~-]H)/);
    if (dm && Number(dm[1]) !== items) {
      add(errors, rel(guide), 0, `条数声明 ${dm[1]} 与 template 实际 ${items} 条不一致`);
    } else if (dm) {
      infos.push(`${name}：template ${items} 条，声明 ${dm[1]} 条，一致`);
    }
  }
}

// ---------- 9. update 模式：与快照对比 ----------
if (opt.mode === 'update' && opt.snapshot) {
  const snapPath = path.resolve(ROOT, opt.snapshot);
  if (!fs.existsSync(snapPath)) add(warnings, rel(snapPath), 0, '快照文件不存在，跳过对比');
  else {
    const before = read(snapPath).split(/\r?\n/);
    let changed = 0;
    for (let i = 0; i < Math.max(before.length, lines.length); i++) {
      if ((before[i] ?? '') !== (lines[i] ?? '')) changed++;
    }
    infos.push(`与快照 ${path.basename(snapPath)} 对比：差异行 ${changed}`);
  }
}

// ---------- 10. 台账一致性（可选，--ledger 或自动探测 work/fact-ledger.md） ----------
const autoLedger = path.join(projDir, 'work', 'fact-ledger.md');
const ledgerPath = opt.ledger
  ? path.resolve(ROOT, opt.ledger)
  : (fs.existsSync(autoLedger) ? autoLedger : '');

// 归一化：去掉反引号与加粗星号、压缩空白，用于跨排版比对
const norm = (s) => String(s).replace(/[`*]/g, '').replace(/\s+/g, '');

const parseSections = (text) => {
  const out = [];
  let cur = { name: '', lines: [] };
  for (const l of text.split(/\r?\n/)) {
    const m = l.match(/^##\s+(.*)$/);
    if (m) { out.push(cur); cur = { name: m[1], lines: [] }; }
    else cur.lines.push(l);
  }
  out.push(cur);
  return out;
};

// 跳过围栏代码块（示例表放在 ``` 内，避免被当成真实数据）
const stripFences = (ls) => {
  let inFence = false;
  return ls.map((l) => {
    if (/^\s*```/.test(l)) { inFence = !inFence; return ''; }
    return inFence ? '' : l;
  });
};

const parseTables = (sectionLines) => {
  const tables = [];
  let i = 0;
  while (i < sectionLines.length) {
    const isRow = /^\s*\|/.test(sectionLines[i]);
    const isSep = /^\s*\|[\s:|-]+\|\s*$/.test(sectionLines[i + 1] || '');
    if (isRow && isSep) {
      let ctx = '';
      for (let k = i - 1; k >= 0; k--) {
        if (sectionLines[k].trim() !== '' && !/^\s*\|/.test(sectionLines[k])) { ctx = sectionLines[k]; break; }
      }
      const split = (l) => l.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map((c) => c.trim());
      const header = split(sectionLines[i]);
      const rows = [];
      i += 2;
      while (i < sectionLines.length && /^\s*\|/.test(sectionLines[i])) {
        rows.push(split(sectionLines[i]));
        i++;
      }
      if (!/示例/.test(ctx)) tables.push({ header, rows });
    } else i++;
  }
  return tables;
};

if (ledgerPath && fs.existsSync(ledgerPath)) {
  const ledgerText = read(ledgerPath);
  const sections = parseSections(ledgerText).map((s) => ({ name: s.name, lines: stripFences(s.lines) }));
  const findSec = (kw) => sections.find((s) => s.name.includes(kw));
  const docNorm = norm(doc);
  const counts = { F: 0, C: 0, P: 0, D: 0, unfrozen: 0 };

  // F 类：数值与指标
  const fSec = findSec('F 类');
  if (fSec) {
    for (const t of parseTables(fSec.lines)) {
      const at = (name) => t.header.findIndex((h) => h.includes(name));
      const [iId, iName, iStd, iChk, iStatus] = [at('ID'), at('事实名称'), at('正文标准写法'), at('校验方式'), at('状态')];
      if (iId < 0 || iStd < 0) continue;
      for (const r of t.rows) {
        const id = r[iId] || '';
        if (!/^F-\d+/.test(id)) continue;
        counts.F++;
        const status = iStatus >= 0 ? r[iStatus] : '冻结';
        if (status !== '冻结') {
          counts.unfrozen++;
          add(warnings, rel(ledgerPath), 0, `${id} 状态为"${status}"，未冻结条目不得作为正文取值依据`);
          continue;
        }
        const std = r[iStd] || '';
        const core = norm(std);
        if (!core) continue;
        if (!docNorm.includes(core)) {
          add(errors, rel(docPath), 0, `台账 ${id}（${r[iName] || ''}）的正文标准写法未出现：${std}`);
        }
        if (iChk >= 0 && (r[iChk] || '').includes('加粗')) {
          const bolds = [...doc.matchAll(/\*\*([^*\n]+)\*\*/g)].map((m) => norm(m[1]));
          const hit = bolds.some((b) => b.includes(core) || core.includes(b));
          if (!hit) add(errors, rel(docPath), 0, `台账 ${id} 要求加粗，正文未见对应加粗片段：${std}`);
        }
        const numM = core.match(/\d+(?:\.\d+)?/);
        if (numM && (iChk >= 0 && (r[iChk] || '').includes('数值'))) {
          const n = numM[0];
          if (!docNorm.includes(n)) add(warnings, rel(docPath), 0, `台账 ${id} 的数值 ${n} 未在正文出现`);
          // 变体须与标准写法同数值同单位，避免把"不少于1h"这类无关测试条件算成本指标的变体；
          // 单位识别的优先级：取标准写法中第一个带单位的数值（"1PPS 精度 ≤50ns"取 50ns 而非 1）
          const unitRe = /^(?:小时|分钟|毫秒|微秒|纳秒|千米|公里|天|年|台|套|个|次|米|℃|dB|bit|bps|GHz|MHz|min|ms|ns|GB|TB|kg|Hz|W|s|h|m)?/;
          let pick = { n, unit: '' };
          for (const m of core.matchAll(/\d+(?:\.\d+)?/g)) {
            const u = (core.slice(m.index + m[0].length).match(unitRe) || [''])[0];
            if (u) { pick = { n: m[0], unit: u }; break; }
          }
          const variant = [`${pick.n}以上`, `不少于${pick.n}`, `不低于${pick.n}`, `约${pick.n}`, `${pick.n}左右`, `超过${pick.n}`]
            .find((v) => docNorm.includes(v + pick.unit));
          if (variant) add(warnings, rel(docPath), 0, `台账 ${id} 出现口径变体"${variant}${pick.unit}"，标准写法为 ${std}`);
        }
      }
    }
  }

  // C 类：口径与表述（禁止写法命中即错；唯一写法缺失给警告，结构类口径不一定以原句出现）
  const cSec = findSec('C 类');
  if (cSec) {
    for (const t of parseTables(cSec.lines)) {
      const at = (name) => t.header.findIndex((h) => h.includes(name));
      const [iId, iOk, iBan, iStatus] = [at('ID'), at('唯一写法'), at('禁止写法'), at('状态')];
      if (iId < 0) continue;
      for (const r of t.rows) {
        const id = r[iId] || '';
        if (!/^C-\d+/.test(id)) continue;
        counts.C++;
        const status = iStatus >= 0 ? r[iStatus] : '冻结';
        if (status !== '冻结') { counts.unfrozen++; continue; }
        const ok = norm(iOk >= 0 ? r[iOk] || '' : '');
        if (ok && ok.length >= 4 && !docNorm.includes(ok)) {
          add(warnings, rel(docPath), 0, `台账 ${id} 的唯一写法未出现：${r[iOk]}`);
        }
        const bans = (iBan >= 0 ? r[iBan] || '' : '').split(/[；;]/).map(norm).filter((x) => x.length >= 2);
        for (const ban of bans) {
          if (docNorm.includes(ban)) add(errors, rel(docPath), 0, `台账 ${id} 的禁止写法命中：${ban}`);
        }
      }
    }
  }

  // P 类：设计原则编号（选型必须按 ID 引用，禁用"第 N 条原则"）
  const pSec = findSec('P 类');
  const pIds = [];
  if (pSec) {
    for (const t of parseTables(pSec.lines)) {
      const at = (name) => t.header.findIndex((h) => h.includes(name));
      const [iId, iStatus] = [at('ID'), at('状态')];
      if (iId < 0) continue;
      for (const r of t.rows) {
        const id = r[iId] || '';
        if (!/^P-\d+/.test(id)) continue;
        counts.P++;
        if (iStatus >= 0 && r[iStatus] !== '冻结') { counts.unfrozen++; continue; }
        pIds.push(id);
      }
    }
  }
  if (pIds.length) {
    const missAll = pIds.every((id) => !doc.includes(id));
    if (missAll) add(errors, rel(docPath), 0, `台账 P 类 ${pIds.length} 条均未被正文引用，选型理由须写"呼应原则 P-xx"`);
    else {
      for (const id of pIds) {
        if (!doc.includes(id)) add(warnings, rel(docPath), 0, `台账 ${id} 未被正文引用`);
      }
    }
    const legacy = [...doc.matchAll(/第\s*\d+\s*条(?:设计)?原则/g)].map((m) => m[0]);
    if (legacy.length) add(errors, rel(docPath), 0, `选型理由使用序号引用原则"${legacy[0]}"，应改为 P-xx 编号`);
  }

  // D 类：裁决前提（影响章节必须真实存在）
  const dSec = findSec('D 类');
  if (dSec) {
    for (const t of parseTables(dSec.lines)) {
      const at = (name) => t.header.findIndex((h) => h.includes(name));
      const [iId, iChap, iStatus] = [at('ID'), at('影响章节'), at('状态')];
      if (iId < 0 || iChap < 0) continue;
      for (const r of t.rows) {
        const id = r[iId] || '';
        if (!/^D-\d+/.test(id)) continue;
        counts.D++;
        if (iStatus >= 0 && r[iStatus] !== '冻结') { counts.unfrozen++; continue; }
        const nums_ = (r[iChap] || '').match(/\d+(?:\.\d+){0,3}/g) || [];
        for (const n of nums_) {
          if (!nums.has(n)) add(warnings, rel(ledgerPath), 0, `${id} 的影响章节 ${n} 在正文中不存在`);
        }
      }
    }
  }

  infos.push(`台账 ${path.basename(ledgerPath)}：F ${counts.F} / C ${counts.C} / P ${counts.P} / D ${counts.D} 条，未冻结 ${counts.unfrozen} 条`);
} else if (opt.ledger) {
  add(warnings, rel(path.resolve(ROOT, opt.ledger)), 0, '指定的台账文件不存在，已跳过台账校验');
} else {
  infos.push('未发现 work/fact-ledger.md，跳过台账校验');
}

// ---------- 输出 ----------
const show = (list, tag) => {
  for (const e of list) console.log(`${tag} ${e.file}${e.line ? ':' + e.line : ''} ${e.msg}`);
};
if (opt.json) {
  console.log(JSON.stringify({ errors, warnings, infos }, null, 2));
} else {
  console.log(`\n=== 机械校验结果（${opt.project} / ${opt.mode}）===`);
  infos.forEach((x) => console.log(`INFO ${x}`));
  show(warnings, 'WARN');
  show(errors, 'FAIL');
  console.log(`\n汇总：错误 ${errors.length} 条，提示 ${warnings.length} 条`);
}
process.exit(errors.length ? 1 : 0);
