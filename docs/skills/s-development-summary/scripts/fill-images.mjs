#!/usr/bin/env node
/**
 * fill-images.mjs — 图片槽填充（S5）
 * 用法：node fill-images.mjs <in.docx> <data.json> <out.docx>
 * 规则：status=filled 且文件存在 → 嵌入图片（word/media + 关系 + drawing）；
 *       否则占位「【待补图：题注】」，题注段保留。图片路径相对数据文件所在目录解析。
 */
import fs from 'node:fs';
import path from 'node:path';
import { unpackDocx, packDocx } from './zip-util.mjs';

const [SRC, DATA, OUT] = process.argv.slice(2);
if (!SRC || !DATA || !OUT) {
  console.error('用法: node fill-images.mjs <in.docx> <data.json> <out.docx>');
  process.exit(1);
}
const data = JSON.parse(fs.readFileSync(DATA, 'utf8'));
const dataDir = path.dirname(path.resolve(DATA));

const SLOTS = [
  { token: 'image.system_composition', key: 'image_system_composition', caption: '系统组成图' },
  { token: 'image.system_architecture', key: 'image_system_architecture', caption: '系统总体架构图' }
];

const escapeXml = (s) => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

// ---------- 解包 ----------
const tmp = path.join(process.env.TEMP || '/tmp', 'sds_img_' + Date.now());
fs.mkdirSync(tmp, { recursive: true });
const zip = path.join(tmp, 't.zip');
const unz = path.join(tmp, 'u');
fs.copyFileSync(SRC, zip);
unpackDocx(zip, unz);
const docPath = path.join(unz, 'word', 'document.xml');
const relsPath = path.join(unz, 'word', '_rels', 'document.xml.rels');
let xml = fs.readFileSync(docPath, 'utf8');
let rels = fs.readFileSync(relsPath, 'utf8');

const embedded = [], placeholders = [], errors = [];
let mediaSeq = 1;
while (fs.existsSync(path.join(unz, 'word', 'media', `image${mediaSeq}.png`))) mediaSeq++;
let ridSeq = 1000;
while (rels.includes(`rId${ridSeq}`)) ridSeq++;

for (const slot of SLOTS) {
  const rec = data.images?.[slot.key];
  const re = new RegExp(`\\{\\{(?:@\\w+ )?${slot.token.replace(/\./g, '\\.')}\\}\\}`, 'g');
  if (!re.test(xml)) { errors.push(`${slot.token}：占位符未找到`); continue; }

  const filePath = rec?.path ? path.resolve(dataDir, rec.path) : null;
  if (rec?.status === 'filled' && filePath && fs.existsSync(filePath)) {
    // 嵌入图片
    const ext = path.extname(filePath).slice(1).toLowerCase() || 'png';
    const mediaName = `image${mediaSeq++}.${ext}`;
    fs.mkdirSync(path.join(unz, 'word', 'media'), { recursive: true });
    fs.copyFileSync(filePath, path.join(unz, 'word', 'media', mediaName));
    const rid = `rId${ridSeq++}`;
    rels = rels.replace('</Relationships>',
      `<Relationship Id="${rid}" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/${mediaName}"/></Relationships>`);
    const cx = 5040000, cy = 3024000; // 约 14cm × 8.4cm，占位图统一尺寸
    const drawing =
      `<w:drawing><wp:inline distT="0" distB="0" distL="0" distR="0">` +
      `<wp:extent cx="${cx}" cy="${cy}"/><wp:docPr id="${ridSeq + 100}" name="${slot.caption}"/>` +
      `<a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
      `<a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture">` +
      `<pic:pic xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture">` +
      `<pic:nvPicPr><pic:cNvPr id="0" name="${mediaName}"/><pic:cNvPicPr/></pic:nvPicPr>` +
      `<pic:blipFill><a:blip r:embed="${rid}"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill>` +
      `<pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="${cx}" cy="${cy}"/></a:xfrm>` +
      `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr></pic:pic>` +
      `</a:graphicData></a:graphic></wp:inline></w:drawing>`;
    xml = xml.replace(re, drawing);
    embedded.push(slot.token);
  } else {
    const note = rec?.status === 'filled' ? '（文件缺失）' : '';
    xml = xml.replace(re, escapeXml(`【待补图：${slot.caption}】${note}`));
    placeholders.push(slot.token);
  }
}

// content types 补充图片扩展名
const ctPath = path.join(unz, '[Content_Types].xml');
let ct = fs.readFileSync(ctPath, 'utf8');
if (embedded.length && !ct.includes('Extension="png"')) {
  ct = ct.replace('</Types>', '<Default Extension="png" ContentType="image/png"/></Types>');
  fs.writeFileSync(ctPath, ct, 'utf8');
}

fs.writeFileSync(docPath, xml, 'utf8');
fs.writeFileSync(relsPath, rels, 'utf8');

// ---------- 打包 ----------
fs.mkdirSync(path.dirname(OUT), { recursive: true });
if (fs.existsSync(OUT)) fs.rmSync(OUT, { force: true });
const outZip = path.join(tmp, 'out.zip');
packDocx(unz, outZip);
fs.copyFileSync(outZip, OUT);
fs.rmSync(tmp, { recursive: true, force: true });

console.log(`嵌入：${embedded.length}（${embedded.join('、') || '无'}），占位：${placeholders.length}（${placeholders.join('、') || '无'}）`);
if (errors.length) { console.log('错误：' + errors.join('；')); process.exit(1); }
console.log(`产出：${OUT}`);
