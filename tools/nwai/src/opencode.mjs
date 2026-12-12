import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

import { runtimeDir } from "./config.mjs";

export const MIN_OPENCODE = "2.0.30";

export function compareVersion(a, b) {
  const pa = String(a).replace(/^v/i, "").split(/[.-]/).map((x) => Number.parseInt(x, 10) || 0);
  const pb = String(b).replace(/^v/i, "").split(/[.-]/).map((x) => Number.parseInt(x, 10) || 0);
  const len = Math.max(pa.length, pb.length);
  for (let i = 0; i < len; i += 1) {
    const x = pa[i] || 0;
    const y = pb[i] || 0;
    if (x !== y) return x > y ? 1 : -1;
  }
  return 0;
}

function versionOf(command) {
  const isCmd = process.platform === "win32" && /\.(cmd|bat)$/i.test(command);
  const result = isCmd
    ? spawnSync("cmd", ["/d", "/s", "/c", `"${command}" --version`], {
        encoding: "utf8",
        windowsVerbatimArguments: true,
        timeout: 20000,
      })
    : spawnSync(command, ["--version"], { encoding: "utf8", timeout: 20000 });
  if (result.status !== 0) return "";
  const text = `${result.stdout || ""}${result.stderr || ""}`.trim();
  const match = text.match(/v?\d+\.\d+\.\d+/);
  return match ? match[0].replace(/^v/i, "") : "";
}

function findOnPath(name) {
  const result =
    process.platform === "win32"
      ? spawnSync("where", [name], { encoding: "utf8" })
      : spawnSync("which", [name], { encoding: "utf8" });
  if (result.status !== 0) return "";
  const lines = `${result.stdout || ""}`
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter(Boolean);
  if (process.platform === "win32") {
    const executable = lines.find((line) => /\.(cmd|exe|bat)$/i.test(line));
    if (executable) return executable;
  }
  return lines[0] || "";
}

/**
 * 按「环境变量 → PATH → 自带」顺序找可用的 opencode。
 * 返回 { command, version, source } 或 null。
 */
export function resolveOpencode(minVersion = MIN_OPENCODE) {
  const candidates = [];
  if (process.env.NWAI_OPENCODE) {
    candidates.push({ command: process.env.NWAI_OPENCODE, source: "env" });
  }
  const onPath = findOnPath("opencode");
  if (onPath) candidates.push({ command: onPath, source: "path" });

  const bin = process.platform === "win32" ? "opencode.cmd" : "opencode";
  const bundled = path.join(runtimeDir(), "opencode", "node_modules", ".bin", bin);
  if (fs.existsSync(bundled)) candidates.push({ command: bundled, source: "bundled" });

  for (const candidate of candidates) {
    if (!fs.existsSync(candidate.command) && candidate.source !== "path") continue;
    const version = versionOf(candidate.command);
    if (version && compareVersion(version, minVersion) >= 0) {
      return { ...candidate, version };
    }
  }
  return null;
}

function normalizeBase(base) {
  const trimmed = String(base || "").trim().replace(/\/+$/, "");
  if (!trimmed) return "";
  return /\/v1$/i.test(trimmed) ? trimmed : `${trimmed}/openai/v1`;
}

/**
 * 在 worktree 里写一份项目级 OpenCode 配置（含模型），返回恢复函数。
 * 写在 .opencode/opencode.json，优先于仓库根配置，不碰用户全局配置。
 */
export function injectModelConfig(worktree, model) {
  if (!model || !model.key || !model.base || !model.model) return () => {};
  const dir = path.join(worktree, ".opencode");
  fs.mkdirSync(dir, { recursive: true });
  const file = path.join(dir, "opencode.json");
  const backup = fs.existsSync(file) ? fs.readFileSync(file) : null;

  const config = {
    $schema: "https://opencode.ai/config.json",
    model: `nwai/${model.model}`,
    provider: {
      nwai: {
        npm: "@ai-sdk/openai-compatible",
        name: "NWBD Model",
        options: {
          baseURL: normalizeBase(model.base),
          apiKey: model.key,
        },
        models: {
          [model.model]: { name: model.model },
        },
      },
    },
  };
  fs.writeFileSync(file, JSON.stringify(config, null, 2), { encoding: "utf8" });

  return () => {
    try {
      if (backup) fs.writeFileSync(file, backup);
      else fs.rmSync(file, { force: true });
    } catch {
      // 忽略恢复失败
    }
  };
}
