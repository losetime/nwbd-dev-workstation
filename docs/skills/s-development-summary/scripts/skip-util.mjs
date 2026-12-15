// 平台输入状态为 skipped 时的通用处理：技能只按输入状态渲染，不写死具体任务编号。
export const STAGE_SKIPPED_TEXT = '本阶段任务已跳过，未开展，无相关记录。';

export function skippedInputList(data) {
  return Array.isArray(data?.skipped_inputs) ? data.skipped_inputs : [];
}

export function skippedInputKeys(data) {
  return new Set(skippedInputList(data).map((item) => String(item?.key ?? '').trim()).filter(Boolean));
}

export function skippedSections(data) {
  const out = new Set();
  for (const item of skippedInputList(data)) {
    const raw = String(item?.sections ?? '');
    for (const part of raw.split(/[\s,，、;；]+/)) {
      const sec = part.trim();
      if (/^\d+(?:\.\d+)*$/.test(sec)) out.add(sec);
    }
  }
  return out;
}

export function inSkippedSection(data, section) {
  if (typeof section !== 'string' || !section) return false;
  for (const skipped of skippedSections(data)) {
    if (section === skipped || section.startsWith(`${skipped}.`)) return true;
  }
  return false;
}

export function inputSkipped(data, key) {
  if (!key) return false;
  return skippedInputKeys(data).has(String(key));
}
