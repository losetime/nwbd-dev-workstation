import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const CONFIG_DIR = path.join(os.homedir(), ".nwai");
const CONFIG_FILE = path.join(CONFIG_DIR, "config.json");

export function configDir() {
  return CONFIG_DIR;
}

export function stateDir() {
  return path.join(CONFIG_DIR, "tasks");
}

export function worktreeDir() {
  return path.join(CONFIG_DIR, "worktrees");
}

export function runtimeDir() {
  return path.join(CONFIG_DIR, "runtime");
}

export function taskDir(taskId) {
  return path.join(stateDir(), taskId);
}

export function defaultConfig() {
  return { platform: "", token: "", user: null, model: null, workspace_root: "", projects: {} };
}

export function loadConfig() {
  if (!fs.existsSync(CONFIG_FILE)) return defaultConfig();
  const cfg = JSON.parse(fs.readFileSync(CONFIG_FILE, "utf8"));
  return {
    ...defaultConfig(),
    ...cfg,
    projects: cfg.projects || {},
  };
}

export function saveConfig(cfg) {
  fs.mkdirSync(CONFIG_DIR, { recursive: true });
  fs.writeFileSync(CONFIG_FILE, JSON.stringify(cfg, null, 2), { encoding: "utf8" });
  try {
    fs.chmodSync(CONFIG_FILE, 0o600);
  } catch {
    // Windows 下 chmod 无效，忽略
  }
}

export function requireConfig() {
  const cfg = loadConfig();
  if (!cfg.platform || !cfg.token) {
    throw new Error("还没有登录，请先执行：nwai login");
  }
  return cfg;
}

export function projectByTask(cfg, projectId) {
  const entry = cfg.projects[projectId];
  if (!entry || !entry.repo) {
    throw new Error(
      `项目 ${projectId} 还没有配置本地仓库，请执行：nwai project --code <项目编号> --repo <本地仓库路径>`,
    );
  }
  return entry;
}

export function ensureTaskDir(taskId) {
  const dir = taskDir(taskId);
  fs.mkdirSync(dir, { recursive: true });
  return dir;
}
