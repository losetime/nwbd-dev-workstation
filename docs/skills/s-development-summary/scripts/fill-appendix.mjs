#!/usr/bin/env node
/**
 * fill-appendix.mjs — 追加“附录A 阶段执行情况”（S6）
 * 用法：node fill-appendix.mjs <in.docx> <data.json> <out.docx>
 * 数据来源：project-extract.json 的 skipped_inputs[]（由平台 INPUT_PLAN.json 的 skipped 状态生成）。
 * 没有 skipped_inputs 时原样复制，不增加附录。
 */
import fs from 'node:fs';
import path from 'node:path';
import { unpackDocx, packDocx } from './zip-util.mjs';
import { skippedInputList, STAGE_SKIPPED_TEXT } from './skip-util.mjs';

const [SRC, DATA, OUT] = process.argv.slice(2);
if (!SRC || !DATA || !OUT) {
  console.error('用法: node fill-appendix.mjs <in.docx> <data.json> <out.docx>');
  process.exit(1);
}
const data = JSON.parse(fs.readFileSync(DATA, 'utf8'));
const skipped = skippedInputList(data).filter((item) => item && String(item.key || '').trim());

const escapeXml = (s) => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

const tmp = path.join(process.env.TEMP || '/tmp', 'sds_appendix_' + Date.now());
fs.mkdirSync(tmp, { recursive: true });
const unz = path.join(tmp, 'u');

if (!skipped.length) {
  fs.mkdirSync(path.dirname(OUT), { recursive: true });
  fs.copyFileSync(SRC, OUT);
  fs.rmSync(tmp, { recursive: true, force: true });
  console.log('无跳过输入，未追加附录');
  process.exit(0);
}

const zip = path.join(tmp, 't.zip');
const outZip = path.join(tmp, 'out.zip');
fs.copyFileSync(SRC, zip);
unpackDocx(zip, unz);
const docPath = path.join(unz, 'word', 'document.xml');
let xml = fs.readFileSync(docPath, 'utf8');

function headingPara(text) {
  return `<w:p><w:pPr><w:keepNext/><w:keepLines/><w:jc w:val="left"/><w:outlineLvl w:val="0"/><w:rPr><w:rFonts w:ascii="黑体" w:eastAsia="黑体" w:hAnsi="黑体"/><w:sz w:val="32"/><w:szCs w:val="32"/></w:rPr></w:pPr><w:r><w:rPr><w:rFonts w:ascii="黑体" w:eastAsia="黑体" w:hAnsi="黑体"/><w:sz w:val="32"/><w:szCs w:val="32"/></w:rPr><w:t xml:space="preserve">${escapeXml(text)}</w:t></w:r></w:p>`;
}

function bodyPara(text, opts = {}) {
  const ind = opts.indent === false ? '' : '<w:ind w:firstLineChars="200" w:firstLine="560"/>';
  const style = opts.bold ? '<w:b/>' : '';
  return `<w:p><w:pPr>${ind}<w:rPr>${style}<w:rFonts w:ascii="仿宋" w:eastAsia="仿宋" w:hAnsi="仿宋"/><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr></w:pPr><w:r><w:rPr>${style}<w:rFonts w:ascii="仿宋" w:eastAsia="仿宋" w:hAnsi="仿宋"/><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t xml:space="preserve">${escapeXml(text)}</w:t></w:r></w:p>`;
}

const pageBreak = '<w:p><w:r><w:br w:type="page"/></w:r></w:p>';
const parts = [
  pageBreak,
  headingPara('附录A 阶段执行情况'),
  bodyPara('本附录根据平台传入的输入状态动态生成，汇总项目中因任务跳过而未形成上游产出的阶段；正文章节保留原有结构，并统一标注“阶段跳过”，未编造相关数据。')
];
skipped.forEach((item, idx) => {
  const title = String(item.title || item.key || '').trim();
  const key = String(item.key || '').trim();
  const from = String(item.from_task_type || '').trim();
  const note = String(item.note || '').trim();
  const sections = String(item.sections || '').trim();
  const sourceText = from ? `上游任务 ${from} 已按项目配置跳过` : '上游任务已按项目配置跳过';
  const noteText = note && note !== `上游任务已按项目配置跳过：${from}` ? `；${note}` : '';
  const sectionText = sections ? `；对应正文章节 ${sections} 已标注“阶段跳过”` : '';
  parts.push(bodyPara(`${idx + 1}. ${title}（${key}）：${sourceText}${noteText}${sectionText}。${STAGE_SKIPPED_TEXT}`, { indent: false }));
});
parts.push(bodyPara('说明：被跳过阶段仅说明未开展事实，不据此推断测试结论、质量结论或指标满足情况。'));

const insertion = parts.join('');
const sect = xml.lastIndexOf('<w:sectPr');
if (sect > -1 && xml.indexOf('</w:body>') > sect) {
  xml = xml.slice(0, sect) + insertion + xml.slice(sect);
} else {
  const bodyEnd = xml.lastIndexOf('</w:body>');
  xml = xml.slice(0, bodyEnd) + insertion + xml.slice(bodyEnd);
}
fs.writeFileSync(docPath, xml, 'utf8');

fs.mkdirSync(path.dirname(OUT), { recursive: true });
if (fs.existsSync(OUT)) fs.rmSync(OUT, { force: true });
packDocx(unz, outZip);
fs.copyFileSync(outZip, OUT);
fs.rmSync(tmp, { recursive: true, force: true });
console.log(`已追加附录A，汇总跳过输入 ${skipped.length} 项`);
