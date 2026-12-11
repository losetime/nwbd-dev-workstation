import fs from "node:fs";
import path from "node:path";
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
import { buildPrompt } from "./prompt.mjs";
import { runOpencode } from "./runner.mjs";
import { collectFiles, writeZip } from "./zip.mjs";

const CODING_TYPES = new Set(["TT18", "TT19"]);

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

async function loadRemoteTask(client, taskId) {
  const detail = await client.getTask(taskId);
  const exported = await client.exportPackages(taskId);
  return { detail, exported };
}

async function cmdLogin(args) {
  const { values } = parseArgs({
    args,
    options: {
      platform: { type: "string" },
      token: { type: "string" },
    },
  });
  const cfg = loadConfig();
  const platform = (values.platform || cfg.platform || "").replace(/\/+$/, "");
  const token = values.token || cfg.token;
  if (!platform) throw new Error("请用 --platform 指定平台地址，例如 https://devpm.workbench.nwbd.net");
  if (!token) throw new Error("请用 --token 指定访问令牌（网页登录后在浏览器里复制）");

  const client = new PlatformApi(platform, token);
  const me = await client.me();
  cfg.platform = platform;
  cfg.token = token;
  saveConfig(cfg);
  out(`✓ 已登录：${me?.name || me?.user?.name || "未知用户"}`);
  out(`  平台：${platform}`);
  out(`  配置：${path.join(configDir(), "config.json")}`);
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
      `没有找到项目编号 ${code}。如果当前账号不是该项目成员，可以改用项目ID：devagent project --id <任务详情里的 project_id> --repo <路径>`,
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
    out("还没有配置项目，请执行：devagent project --code <项目编号> --repo <本地仓库路径>");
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

async function cmdPull(args) {
  const taskId = args[0];
  if (!taskId) throw new Error("请指定任务ID：devagent pull <taskId>");
  const { client } = api();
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
  out(`✓ 已拉取任务：${task.name}`);
  out(`  模块数：${items.length}（已通过 ${exported.passed || 0}）`);
  items.forEach((pkg, i) => out(`  ${i + 1}. ${pkg.module_name}  [${pkg.status}]`));
  out(`  提示词：${files.prompt}`);
  out(`  下一步：devagent run ${taskId}`);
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
    },
  });
  const taskId = positionals[0];
  if (!taskId) throw new Error("请指定任务ID：devagent run <taskId>");

  const { cfg, client } = api();
  const files = taskFiles(taskId);
  if (!fs.existsSync(files.packages)) {
    await cmdPull([taskId]);
  }
  const exported = readJson(files.packages);
  const task = exported.task || {};
  const packages = exported.items || [];
  const entry = projectByTask(cfg, task.project_id);

  let attempt = Number(task.attempt || 0);
  if (!values["no-start"]) {
    const started = await client.startTask(taskId);
    attempt = Number(started?.attempt || attempt || 1);
    out(`✓ 任务已开始：第 ${attempt} 次执行`);
  }
  if (!attempt) attempt = 1;

  const wtPath = path.join(worktreeDir(), `${taskId}-r${attempt}`);
  const branch = `task/${short(taskId)}-r${attempt}`;
  let created = false;
  if (fs.existsSync(wtPath)) {
    if (!values.reuse) {
      throw new Error(`工作区已存在：${wtPath}\n如需继续上次工作请加 --reuse，或先执行 devagent clean ${taskId}`);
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

  const model = values.model || cfg.model || undefined;
  out(`▶ 开始执行${model ? `（模型 ${model}）` : ""}，日志：${files.log}`);
  const exitCode = await runOpencode({
    cwd: wtPath,
    promptFile: promptPath,
    logFile: files.log,
    model,
    shared: values.shared,
  });

  const { diff, stat } = gitDiff(wtPath);
  fs.writeFileSync(files.diff, diff || "", "utf8");
  const changed = changedFiles(wtPath).filter((rel) => rel !== "PROMPT.md");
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
    model: model || "",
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
  out(`下一步：devagent push ${taskId}${exitCode === 0 ? "" : "（执行失败，建议先本地检查）"}`);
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
  if (!taskId) throw new Error("请指定任务ID：devagent push <taskId>");
  const { client } = api();
  const files = taskFiles(taskId);
  if (!fs.existsSync(files.run)) {
    throw new Error("还没有本地执行记录，请先 devagent run");
  }
  const run = readJson(files.run);

  const uploads = [files.diff, files.zip, files.log, path.join(run.worktree || "", "CHANGES.md")];
  for (const file of uploads) {
    if (!file || !fs.existsSync(file)) continue;
    const stat = fs.statSync(file);
    if (!stat.size) continue;
    const art = await client.uploadArtifact(taskId, file);
    out(`↑ 已上传 ${path.basename(file)}（${(stat.size / 1024).toFixed(1)} KB）`);
    void art;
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
  if (!taskId) throw new Error("请指定任务ID：devagent clean <taskId>");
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

function printHelp() {
  out(`devagent - 诺维研发工作台本地执行端

用法：
  devagent login   --platform <平台地址> --token <访问令牌>
  devagent project --code <项目编号> --repo <本地仓库路径> [--base main]
                   （非项目成员时可用 --id <project_id> 代替 --code）
  devagent projects
  devagent list [--all]
  devagent pull <taskId>
  devagent run  <taskId> [--model provider/model] [--shared] [--reuse]
  devagent push <taskId> [--complete]
  devagent clean <taskId>

说明：
  - 本地状态目录：${configDir()}
  - run 会在独立 git worktree 执行，不碰当前工作区
  - 默认不 commit、不 push 远端`);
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
    case undefined:
    case "-h":
    case "--help":
    case "help":
      return printHelp();
    default:
      throw new Error(`未知命令：${command}\n运行 devagent --help 查看用法`);
  }
}
