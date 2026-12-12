import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

import { PlatformApi } from "./api.mjs";
import {
  configDir,
  ensureTaskDir,
  loadConfig,
  projectByTask,
  requireConfig,
  saveConfig,
  taskDir,
  worktreeDir,
} from "./config.mjs";
import {
  addWorktree,
  changedFiles,
  diff as gitDiff,
  isGitRepo,
  removeWorktree,
  repoRoot,
} from "./git.mjs";
import { browserLogin } from "./login.mjs";
import { injectModelConfig, MIN_OPENCODE, resolveOpencode } from "./opencode.mjs";
import { buildPrompt } from "./prompt.mjs";
import { runOpencode } from "./runner.mjs";
import { collectFiles, writeZip } from "./zip.mjs";

const CODING_TYPES = new Set(["TT18", "TT19"]);
const PACKAGE_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

function version() {
  try {
    return JSON.parse(fs.readFileSync(path.join(PACKAGE_ROOT, "package.json"), "utf8")).version;
  } catch {
    return "0.0.0";
  }
}

function out(text = "") {
  process.stdout.write(`${text}\n`);
}

function short(id) {
  return String(id).slice(-8).toLowerCase();
}

function api() {
  const cfg = requireConfig();
  return { cfg, client: new PlatformApi(cfg.platform, cfg.token) };
}

function readJson(file) {
  return JSON.parse(fs.readFileSync(file, "utf8"));
}

function writeJson(file, value) {
  fs.writeFileSync(file, JSON.stringify(value, null, 2), "utf8");
}

function taskFiles(taskId) {
  const dir = taskDir(taskId);
  return {
    dir,
    task: path.join(dir, "task.json"),
    packages: path.join(dir, "packages.json"),
    prompt: path.join(dir, "PROMPT.md"),
    run: path.join(dir, "run.json"),
    diff: path.join(dir, "changes.diff"),
    zip: path.join(dir, "changes.zip"),
    log: path.join(dir, "run.log"),
    list: path.join(dir, "changed-files.txt"),
  };
}

function deviceName() {
  return os.hostname() || "windows-pc";
}

async function refreshModel(client, cfg) {
  try {
    cfg.model = await client.modelConfig();
  } catch (err) {
    cfg.model = null;
    out(`· 未获取到平台模型配置（${err.message}），将使用本机 OpenCode 配置`);
  }
  saveConfig(cfg);
  return cfg.model;
}

async function cmdLogin(args) {
  const { values } = parseArgs({
    args,
    options: {
      platform: { type: "string" },
      token: { type: "string" },
      device: { type: "string" },
    },
  });
  const cfg = loadConfig();
  const platform = (values.platform || cfg.platform || "").replace(/\/+$/, "");
  if (!platform) throw new Error("请用 --platform 指定平台地址，例如 https://devpm.workbench.nwbd.net");
  const device = values.device || deviceName();

  if (values.token) {
    const client = new PlatformApi(platform, values.token);
    const me = await client.me();
    cfg.platform = platform;
    cfg.token = values.token;
    cfg.user = me?.user || me || null;
    const { client: authed } = { client };
    await refreshModel(authed, cfg);
    out(`✓ 已登录：${cfg.user?.name || "未知用户"}`);
    out(`  平台：${platform}`);
    return;
  }

  out(`正在打开浏览器授权…（设备：${device}）`);
  const result = await browserLogin(platform, {
    device,
    onUrl: (url) => {
      out(`  如果没有自动打开，请访问：${url}`);
    },
  });
  cfg.platform = platform;
  cfg.token = result.token;
  cfg.user = result.user || null;
  saveConfig(cfg);
  const client = new PlatformApi(platform, result.token);
  await refreshModel(client, cfg);
  out(`✓ 已登录：${result.user?.name || "未知用户"}（设备：${device}）`);
  out(`  平台：${platform}`);
}

async function cmdProject(args) {
  const { values } = parseArgs({
    args,
    options: {
      code: { type: "string" },
      id: { type: "string" },
      name: { type: "string" },
      repo: { type: "string" },
      base: { type: "string", default: "main" },
    },
  });
  const code = values.code?.trim() || "";
  const projectId = values.id?.trim() || "";
  const repo = values.repo?.trim();
  if (!code && !projectId) {
    throw new Error("请用 --code 指定项目编号（或 --id 指定项目ID），例如 26HT112");
  }
  if (!repo) throw new Error("请用 --repo 指定本地仓库路径");

  const { cfg, client } = api();
  let project = null;
  if (code) {
    const list = await client.listProjects(code);
    project = (list?.items || []).find((p) => p.code === code) || null;
  }
  if (!project && projectId) {
    project = { id: projectId, code: code || projectId, name: values.name || "" };
  }
  if (!project) {
    throw new Error(
      `没有找到项目编号 ${code}。如果当前账号不是该项目成员，可以改用项目ID：nwai project --id <任务详情里的 project_id> --repo <路径>`,
    );
  }
  if (!isGitRepo(repo)) {
    throw new Error(`不是 git 仓库：${repo}`);
  }
  const root = repoRoot(repo);
  cfg.projects[project.id] = {
    code: project.code || code,
    name: project.name || values.name || "",
    repo: root,
    base: values.base,
  };
  saveConfig(cfg);
  out(`✓ 已绑定：${project.code || project.id} ${project.name || ""}`);
  out(`  仓库：${root}`);
  out(`  基线分支：${values.base}`);
}

function cmdProjects() {
  const cfg = loadConfig();
  const entries = Object.entries(cfg.projects);
  if (!entries.length) {
    out("还没有配置项目，请执行：nwai project --code <项目编号> --repo <本地仓库路径>");
    return;
  }
  for (const [id, entry] of entries) {
    out(`${entry.code || "-"}\t${entry.name || ""}\t${entry.repo}\tbase=${entry.base || "main"}\t(${id})`);
  }
}

async function cmdList(args) {
  const { values } = parseArgs({
    args,
    options: { all: { type: "boolean", default: false } },
  });
  const { client } = api();
  const data = await client.listMyTasks();
  const items = (data?.items || []).filter((t) => CODING_TYPES.has(t.task_type_code));
  const shown = values.all ? items : items.filter((t) => t.status !== "已完成" && t.status !== "已取消");
  if (!shown.length) {
    out("没有待执行的编码/自测试任务。");
    return;
  }
  out("任务ID\t状态\t项目\t任务");
  for (const t of shown) {
    out(`${t.id}\t${t.status}\t${t.project_name}\t${t.name}`);
  }
}

async function loadRemoteTask(client, taskId) {
  const detail = await client.getTask(taskId);
  const exported = await client.exportPackages(taskId);
  return { detail, exported };
}

async function cmdPull(args) {
  const taskId = args[0];
  if (!taskId) throw new Error("请指定任务ID：nwai pull <taskId>");
  const { cfg, client } = api();
  const { detail, exported } = await loadRemoteTask(client, taskId);
  const task = exported?.task || {};
  if (!CODING_TYPES.has(task.task_type_code)) {
    throw new Error(`任务 ${taskId} 不是编码/自测试任务（${task.task_type_code}）`);
  }
  const items = exported?.items || [];
  if (!items.length) {
    throw new Error("该任务还没有开发任务包，请先在平台上「按设计文档拆解」");
  }

  const files = taskFiles(taskId);
  ensureTaskDir(taskId);
  writeJson(files.task, { ...detail?.task, ...task, packages: items.length });
  writeJson(files.packages, exported);
  fs.writeFileSync(files.prompt, buildPrompt(task, items), "utf8");
  await refreshModel(client, cfg);
  out(`✓ 已拉取任务：${task.name}`);
  out(`  模块数：${items.length}（已通过 ${exported.passed || 0}）`);
  items.forEach((pkg, i) => out(`  ${i + 1}. ${pkg.module_name}  [${pkg.status}]`));
  out(`  提示词：${files.prompt}`);
  out(`  下一步：nwai run ${taskId}`);
}

async function cmdRun(args) {
  const { values, positionals } = parseArgs({
    args,
    allowPositionals: true,
    options: {
      model: { type: "string" },
      shared: { type: "boolean", default: false },
      "no-start": { type: "boolean", default: false },
      reuse: { type: "boolean", default: false },
      opencode: { type: "string" },
    },
  });
  const taskId = positionals[0];
  if (!taskId) throw new Error("请指定任务ID：nwai run <taskId>");

  const { cfg, client } = api();
  const files = taskFiles(taskId);
  if (!fs.existsSync(files.packages)) {
    await cmdPull([taskId]);
  }
  const exported = readJson(files.packages);
  const task = exported.task || {};
  const packages = exported.items || [];
  const entry = projectByTask(cfg, task.project_id);

  const opener = resolveOpencode(MIN_OPENCODE);
  if (!opener) {
    throw new Error(
      `没有找到可用的 opencode（要求 >= ${MIN_OPENCODE}）。\n` +
        `可以用 --opencode 指定路径，或运行安装脚本补装：irm <平台>/install/install-nwai.ps1 | iex`,
    );
  }
  out(`· 使用 opencode ${opener.version}（${opener.source}）`);

  let attempt = Number(task.attempt || 0);
  if (!values["no-start"]) {
    const started = await client.startTask(taskId);
    attempt = Number(started?.attempt || attempt || 1);
    out(`✓ 任务已开始：第 ${attempt} 次执行`);
  }
  if (!attempt) attempt = 1;

  if (!cfg.model) await refreshModel(client, cfg);

  const wtPath = path.join(worktreeDir(), `${taskId}-r${attempt}`);
  const branch = `task/${short(taskId)}-r${attempt}`;
  let created = false;
  if (fs.existsSync(wtPath)) {
    if (!values.reuse) {
      throw new Error(`工作区已存在：${wtPath}\n如需继续上次工作请加 --reuse，或先执行 nwai clean ${taskId}`);
    }
    out(`· 复用工作区：${wtPath}`);
  } else {
    fs.mkdirSync(worktreeDir(), { recursive: true });
    addWorktree(entry.repo, wtPath, branch, entry.base || "main");
    created = true;
    out(`✓ 已创建隔离工作区：${wtPath}`);
    out(`  分支：${branch}（基线 ${entry.base || "main"}）`);
  }

  const promptPath = path.join(wtPath, "PROMPT.md");
  fs.writeFileSync(promptPath, buildPrompt(task, packages), "utf8");

  const restoreConfig = injectModelConfig(wtPath, cfg.model);
  const modelArg = values.model || (cfg.model ? `nwai/${cfg.model.model}` : undefined);
  out(`▶ 开始执行${modelArg ? `（模型 ${modelArg}）` : ""}，日志：${files.log}`);

  let exitCode = 1;
  try {
    exitCode = await runOpencode({
      cwd: wtPath,
      command: values.opencode || opener.command,
      promptFile: promptPath,
      logFile: files.log,
      model: modelArg,
      shared: values.shared,
    });
  } finally {
    restoreConfig();
  }

  const { diff, stat } = gitDiff(wtPath);
  fs.writeFileSync(files.diff, diff || "", "utf8");
  const changed = changedFiles(wtPath).filter((rel) => !rel.startsWith(".opencode/") && rel !== "PROMPT.md");
  fs.writeFileSync(files.list, changed.join("\n"), "utf8");
  const entries = collectFiles(wtPath, changed);
  if (fs.existsSync(path.join(wtPath, "CHANGES.md"))) {
    entries.push({ name: "CHANGES.md", data: fs.readFileSync(path.join(wtPath, "CHANGES.md")) });
  }
  writeZip(files.zip, entries);

  writeJson(files.run, {
    taskId,
    taskName: task.name,
    projectId: task.project_id,
    repo: entry.repo,
    worktree: wtPath,
    branch,
    attempt,
    model: modelArg || "",
    opencode: `${opener.command} (${opener.version})`,
    exitCode,
    changedFiles: changed.length,
    finishedAt: new Date().toISOString(),
    created,
  });

  out("");
  out(`执行结束：exit=${exitCode}，改动文件 ${changed.length} 个`);
  if (stat.trim()) out(stat.trim());
  out(`产出：${files.diff}`);
  out(`      ${files.zip}`);
  out(`下一步：nwai push ${taskId}${exitCode === 0 ? "" : "（执行失败，建议先本地检查）"}`);
  if (exitCode !== 0) process.exitCode = 1;
}

async function cmdPush(args) {
  const { values, positionals } = parseArgs({
    args,
    allowPositionals: true,
    options: {
      complete: { type: "boolean", default: false },
      "skip-packages": { type: "boolean", default: false },
    },
  });
  const taskId = positionals[0];
  if (!taskId) throw new Error("请指定任务ID：nwai push <taskId>");
  const { client } = api();
  const files = taskFiles(taskId);
  if (!fs.existsSync(files.run)) {
    throw new Error("还没有本地执行记录，请先 nwai run");
  }
  const run = readJson(files.run);

  const uploads = [files.diff, files.zip, files.log, path.join(run.worktree || "", "CHANGES.md")];
  for (const file of uploads) {
    if (!file || !fs.existsSync(file)) continue;
    const stat = fs.statSync(file);
    if (!stat.size) continue;
    await client.uploadArtifact(taskId, file);
    out(`↑ 已上传 ${path.basename(file)}（${(stat.size / 1024).toFixed(1)} KB）`);
  }

  if (!values["skip-packages"]) {
    const exported = await client.exportPackages(taskId);
    for (const pkg of exported?.items || []) {
      if (pkg.status === "待执行" || pkg.status === "执行中") {
        await client.updatePackage(taskId, pkg.id, { status: "待复核" });
        out(`· 任务包「${pkg.module_name}」→ 待复核`);
      }
    }
  }

  if (values.complete) {
    try {
      await client.updateTaskStatus(taskId, "已完成");
      out("✓ 任务已标记完成");
    } catch (err) {
      out(`! 未能完成任务：${err.message}`);
    }
  }

  const cfg = loadConfig();
  out(`任务地址：${cfg.platform}/tasks/${taskId}`);
}

function cmdClean(args) {
  const taskId = args[0];
  if (!taskId) throw new Error("请指定任务ID：nwai clean <taskId>");
  const files = taskFiles(taskId);
  const cfg = loadConfig();
  if (fs.existsSync(files.run)) {
    const run = readJson(files.run);
    const entry = run.projectId ? cfg.projects[run.projectId] : null;
    if (entry?.repo) removeWorktree(entry.repo, run.worktree);
    out(`✓ 已移除工作区：${run.worktree}`);
  }
  fs.rmSync(files.dir, { recursive: true, force: true });
  out(`✓ 已清理本地任务目录：${files.dir}`);
}

async function cmdUpdate() {
  const cfg = loadConfig();
  if (!cfg.platform) throw new Error("还没有登录，请先执行 nwai login");
  const client = new PlatformApi(cfg.platform, cfg.token);
  const info = await client.version();
  const current = version();
  if (!info?.version) throw new Error("平台没有返回版本信息");
  if (info.version === current) {
    out(`✓ 已是最新版本 ${current}`);
    return;
  }
  if (!info.windows?.package) throw new Error("平台没有提供安装包地址");

  const installed = PACKAGE_ROOT.toLowerCase().includes(`${path.sep}nwbd${path.sep}`) ||
    PACKAGE_ROOT.toLowerCase().includes(`${path.sep}node_modules${path.sep}`);
  if (!installed) {
    out(`当前是开发目录（${PACKAGE_ROOT}），请用 git pull 更新；自动更新只对安装目录生效。`);
    return;
  }

  const tmp = path.join(os.tmpdir(), `nwai-${info.version}.zip`);
  out(`↓ 下载 ${info.version}…`);
  const resp = await fetch(info.windows.package);
  if (!resp.ok) throw new Error(`下载安装包失败（HTTP ${resp.status}）`);
  fs.writeFileSync(tmp, Buffer.from(await resp.arrayBuffer()));

  const { spawnSync } = await import("node:child_process");
  const result = spawnSync("tar", ["-xf", tmp, "-C", PACKAGE_ROOT], { encoding: "utf8" });
  if (result.status !== 0) {
    throw new Error(`解压失败：${(result.stderr || result.stdout || "").slice(0, 300)}`);
  }
  fs.rmSync(tmp, { force: true });
  out(`✓ 已更新到 ${info.version}（重新运行命令生效）`);
}

function cmdStatus() {
  const cfg = loadConfig();
  const oc = resolveOpencode(MIN_OPENCODE);
  out(`nwai ${version()}`);
  out(`平台：${cfg.platform || "未登录"}`);
  out(`用户：${cfg.user?.name || "-"}`);
  out(`模型：${cfg.model?.model ? `${cfg.model.model}（平台下发）` : "未获取（使用本机配置）"}`);
  out(`opencode：${oc ? `${oc.version}（${oc.source}）` : `未找到（要求 >= ${MIN_OPENCODE}）`}`);
  out(`配置目录：${configDir()}`);
}

function printHelp() {
  out(`nwai - 诺维 AI 本地执行端

用法：
  nwai login   [--platform <平台地址>] [--token <访问令牌>] [--device <设备名>]
  nwai project --code <项目编号> --repo <本地仓库路径> [--base main]
  nwai projects
  nwai list [--all]
  nwai pull <taskId>
  nwai run  <taskId> [--model nwai/<模型>] [--shared] [--reuse] [--opencode <路径>]
  nwai push <taskId> [--complete]
  nwai clean <taskId>
  nwai status
  nwai update

说明：
  - login 会打开浏览器授权，无需手动复制令牌；--token 作为兜底
  - run 在独立 git worktree 执行，不碰当前工作区
  - 默认不 commit、不 push 远端
  - 本地状态目录：${configDir()}`);
}

export async function main(argv) {
  const [command, ...rest] = argv;
  switch (command) {
    case "login":
      return cmdLogin(rest);
    case "project":
      return cmdProject(rest);
    case "projects":
      return cmdProjects();
    case "list":
      return cmdList(rest);
    case "pull":
      return cmdPull(rest);
    case "run":
      return cmdRun(rest);
    case "push":
      return cmdPush(rest);
    case "clean":
      return cmdClean(rest);
    case "status":
      return cmdStatus();
    case "update":
      return cmdUpdate();
    case undefined:
    case "-h":
    case "--help":
    case "help":
      return printHelp();
    case "version":
    case "-v":
    case "--version":
      out(version());
      return;
    default:
      throw new Error(`未知命令：${command}\n运行 nwai --help 查看用法`);
  }
}
