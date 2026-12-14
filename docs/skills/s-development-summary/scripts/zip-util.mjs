/**
 * zip-util.mjs — Node 原生 docx 解压/打包（替代 PowerShell Expand-Archive / CreateFromDirectory）
 * 只处理 docx 兼容子集（deflate 压缩，不处理加密/分卷）。
 *
 *   import { unpackDocx, packDocx } from './zip-util.mjs';
 *   unpackDocx('in.docx', '/tmp/unz');    // 同步解压
 *   packDocx('/tmp/unz', 'out.docx');     // 同步打包（[Content_Types].xml 首位）
 *
 * 跨平台：Windows / macOS / Linux 纯 Node 内置模块，无依赖。
 * 所有函数同步，调用方无需 await。
 */
import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';

const { dirname, join } = path;

// ============ ZIP 常量 ============
const LOCAL_SIG     = 0x04034b50;
const CENTRAL_SIG   = 0x02014b50;
const EOCD_SIG      = 0x06054b50;
const METHOD_DEFLATE = 8;
const METHOD_STORE = 0;

// ============ CRC32 ============
const crcTable = (() => {
  const t = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
    t[n] = c >>> 0;
  }
  return t;
})();

function crc32(buf) {
  let c = 0xffffffff;
  for (let i = 0; i < buf.length; i++) c = crcTable[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}

function dosTime(date) {
  const sec = Math.floor(date.getSeconds() / 2);
  return ((date.getHours() & 0x1f) << 11) | ((date.getMinutes() & 0x3f) << 5) | sec;
}
function dosDate(date) {
  return (((date.getFullYear() - 1980) & 0x7f) << 9) | (((date.getMonth() + 1) & 0x0f) << 5) | (date.getDate() & 0x1f);
}

// ============ UNPACK ============

export function unpackDocx(zipPath, outDir) {
  const buf = fs.readFileSync(zipPath);
  if (buf.length < 22) throw new Error(`zip-util: 文件太小 ${zipPath}`);

  // 1. 找 EOCD（从尾部向前搜，注释最大 64KB）
  let eocd = null;
  const searchStart = Math.max(0, buf.length - 65557);
  for (let p = buf.length - 22; p >= searchStart; p--) {
    if (buf.readUInt32LE(p) === EOCD_SIG) { eocd = p; break; }
  }
  if (eocd === null) throw new Error('zip-util: 未找到 EOCD 签名');

  const cdOffset = buf.readUInt32LE(eocd + 16);
  const cdCount  = buf.readUInt16LE(eocd + 10);

  // 2. 遍历 central directory
  const entries = [];
  let pos = cdOffset;
  for (let i = 0; i < cdCount; i++) {
    if (pos + 46 > buf.length) break;
    if (buf.readUInt32LE(pos) !== CENTRAL_SIG) throw new Error(`zip-util: CD 签名错误 @${pos}`);
    const compression = buf.readUInt16LE(pos + 10);
    const compressedSize = buf.readUInt32LE(pos + 20);
    const uncompressedSize = buf.readUInt32LE(pos + 24);
    const fnameLen = buf.readUInt16LE(pos + 28);
    const extraLen = buf.readUInt16LE(pos + 30);
    const commentLen = buf.readUInt16LE(pos + 32);
    const localOffset = buf.readUInt32LE(pos + 42);
    const name = buf.slice(pos + 46, pos + 46 + fnameLen).toString('utf8');
    const cdCRC = buf.readUInt32LE(pos + 16);

    entries.push({
      name, compression, compressedSize, uncompressedSize,
      fnameLen, extraLen, commentLen, localOffset, crc: cdCRC,
    });
    pos += 46 + fnameLen + extraLen + commentLen;
  }

  // 3. 解压每个 entry
  fs.mkdirSync(outDir, { recursive: true });
  for (const e of entries) {
    if (e.name.endsWith('/')) {
      fs.mkdirSync(path.join(outDir, e.name), { recursive: true });
      continue;
    }
    fs.mkdirSync(path.dirname(path.join(outDir, e.name)), { recursive: true });

    const lh = e.localOffset;
    if (buf.readUInt32LE(lh) !== LOCAL_SIG) throw new Error(`zip-util: Local 签名错误 @${lh}`);
    const lhFnameLen = buf.readUInt16LE(lh + 26);
    const lhExtraLen = buf.readUInt16LE(lh + 28);
    const dataStart = lh + 30 + lhFnameLen + lhExtraLen;
    let dataEnd = dataStart + e.compressedSize;

    const flags = buf.readUInt16LE(lh + 6);
    if (flags & 0x02) dataEnd += 12; // data descriptor

    const compressed = buf.subarray(dataStart, dataEnd);
    let out;
    try {
      if (e.compression === METHOD_DEFLATE) {
        out = zlib.inflateRawSync(compressed);
      } else if (e.compression === METHOD_STORE) {
        out = compressed;
      } else {
        throw new Error(`不支持的压缩方法 ${e.compression}`);
      }
    } catch (err) {
      throw new Error(`zip-util: 解压失败 ${e.name}: ${err.message}`);
    }
    fs.writeFileSync(path.join(outDir, e.name), out);
  }
}

// ============ PACK ============

export function packDocx(unzDir, outDocx) {
  // 1. 递归收集文件（正斜杠），[Content_Types].xml 放首位
  const files = [];
  function walk(dir, prefix) {
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      const abs = path.join(dir, ent.name);
      const rel = prefix ? `${prefix}/${ent.name}` : ent.name;
      if (ent.isDirectory()) walk(abs, rel);
      else files.push({ abs, rel: rel.replace(/\\/g, '/') });
    }
  }
  walk(unzDir, '');
  files.sort((a, b) => {
    const ai = a.rel === '[Content_Types].xml' ? -1 : 1;
    const bi = b.rel === '[Content_Types].xml' ? -1 : 1;
    if (ai !== bi) return ai - bi;
    return a.rel < b.rel ? -1 : 1;
  });

  // 2. 构建 local parts
  const localParts = [];
  const centralParts = [];
  let localOffset = 0;
  const date = new Date();
  const time16 = dosTime(date);
  const date16 = dosDate(date);

  for (const f of files) {
    const data = fs.readFileSync(f.abs);
    const crc = crc32(data);
    let compressed, method;
    try {
      compressed = zlib.deflateRawSync(data, { level: 6 });
      method = METHOD_DEFLATE;
      if (compressed.length >= data.length) { compressed = data; method = METHOD_STORE; }
    } catch {
      compressed = data; method = METHOD_STORE;
    }
    const nameBuf = Buffer.from(f.rel, 'utf8');
    const hdr = Buffer.alloc(30);
    hdr.writeUInt32LE(LOCAL_SIG, 0);
    hdr.writeUInt16LE(20, 4);
    hdr.writeUInt16LE(0, 6);           // flags
    hdr.writeUInt16LE(method, 8);
    hdr.writeUInt16LE(time16, 10);
    hdr.writeUInt16LE(date16, 12);
    hdr.writeUInt32LE(crc, 14);
    hdr.writeUInt32LE(compressed.length, 18);
    hdr.writeUInt32LE(data.length, 22);
    hdr.writeUInt16LE(nameBuf.length, 26);
    hdr.writeUInt16LE(0, 28);
    localParts.push(hdr, nameBuf, compressed);

    const cd = Buffer.alloc(46);
    cd.writeUInt32LE(CENTRAL_SIG, 0);
    cd.writeUInt16LE(20, 4);
    cd.writeUInt16LE(20, 6);
    cd.writeUInt16LE(0, 8);
    cd.writeUInt16LE(method, 10);
    cd.writeUInt16LE(time16, 12);
    cd.writeUInt16LE(date16, 14);
    cd.writeUInt32LE(crc, 16);
    cd.writeUInt32LE(compressed.length, 20);
    cd.writeUInt32LE(data.length, 24);
    cd.writeUInt16LE(nameBuf.length, 28);
    cd.writeUInt16LE(0, 30);
    cd.writeUInt16LE(0, 32);
    cd.writeUInt16LE(0, 34);
    cd.writeUInt16LE(0, 36);
    cd.writeUInt32LE(0, 38);
    cd.writeUInt32LE(localOffset, 42);
    centralParts.push(cd, nameBuf);

    localOffset += 30 + nameBuf.length + compressed.length;
  }

  const cdOffset = localOffset;
  const cdBuf = Buffer.concat(centralParts);

  const eocd = Buffer.alloc(22);
  eocd.writeUInt32LE(EOCD_SIG, 0);
  eocd.writeUInt16LE(0, 4);
  eocd.writeUInt16LE(0, 6);
  eocd.writeUInt16LE(files.length, 8);
  eocd.writeUInt16LE(files.length, 10);
  eocd.writeUInt32LE(cdBuf.length, 12);
  eocd.writeUInt32LE(cdOffset, 16);
  eocd.writeUInt16LE(0, 20);

  const all = Buffer.concat([...localParts, cdBuf, eocd]);
  fs.writeFileSync(outDocx, all);
}
