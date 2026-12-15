import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { PlatformApi } from "../api.mjs";
import {
  configDir,
  loadConfig,
  saveConfig,
} from "../config.mjs";
import { git as runGit, isGitRepo, repoRoot } from "../git.mjs";
import { startBrowserLogin } from "../login.mjs";
import { buildPrompt } from "../prompt.mjs";
import {
  WorkspaceError,
  isGitRepository,
  prepareWorkspace,
  resolveWorkspaceRoot,
  workspacePathFor,
} from "./workspace.mjs";

const PACKAGE_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const PENDING_TIMEOUT_MS = 5 * 60 * 1000;
const CANCELED_STATUSES = new Set(["已完成", "已取消", "已废弃"]);
// 只有编码/自测试任务才进入 Agent 的任务列表与任务包视图。
const CODING_TASK_TYPES = new Set(["TT18", "TT19"]);
const PACKAGE_STATUS = {
  pending: "待执行",
  executing: "执行中",
  completed: "已完成",
};
const PACKAGE_FETCH_CONCURRENCY = 4;

/** 是否编码/自测试任务。 */
export function isCodingTaskType(code) {
  return CODING_TASK_TYPES.has(String(code || "").trim());
}

export class McpError extends Error {
  constructor(code, message, detail) {
    super(message);
    this.name = "McpError";
    this.code = code;
    this.detail = detail;
  }
}

export function packageVersion() {
  try {
    return JSON.parse(fs.readFileSync(path.join(PACKAGE_ROOT, "package.json"), "utf8")).version;
  } catch {
    return "0.0.0";
  }
}

function trimPlatform(value) {
  return String(value || "").trim().replace(/\/+$/, "");
}

function errorDetail(err) {
  if (!err) return undefined;
  return {
    code: err.code || err.cause?.code,
    status: err.status,
  };
}

function notLoggedIn(platform) {
  return new McpError(
    "NOT_LOGGED_IN",
    "还没有登录。请先调用 auth_start 完成浏览器授权，再用 auth_status 确认登录结果。",
    { platform: platform || null },
  );
}

function taskNotFound(taskId, err) {
  return new McpError(
    "TASK_NOT_FOUND",
    `任务 ${taskId} 不存在，或当前账号无权访问。`,
    { task_id: taskId, status: err?.status },
  );
}

function normalizeTask(detail) {
  return detail?.task || detail || {};
}

function selectTaskFields(task) {
  return {
    id: task.id,
    name: task.name,
    task_type_code: task.task_type_code,
    task_type: task.task_type,
    status: task.status,
    project_id: task.project_id,
    project_name: task.project_name,
    stage: task.stage,
    owner: { id: task.owner_id, name: task.owner_name },
    execution_mode: task.execution_mode || "",
    attempt_count: task.attempt_count,
    plan_start: task.plan_start,
    plan_due: task.plan_due,
    updated_at: task.updated_at,
    description: task.description || "",
    review_status: task.review_status || "",
  };
}

function summarizePackages(exported) {
  const items = Array.isArray(exported?.items) ? exported.items : [];
  const counts = {};
  for (const item of items) {
    const status = item.status || "未知";
    counts[status] = (counts[status] || 0) + 1;
  }
  return {
    total: items.length,
    completed: Number(exported?.completed || 0),
    counts,
  };
}

function packageModules(exported) {
  return (exported?.items || []).map((item) => ({
    id: item.id,
    seq: item.seq,
    module_name: item.module_name,
    module_path: item.module_path || "",
    status: item.status,
    status_description: item.status_description || "",
    status_updated_at: item.status_updated_at || "",
  }));
}

function repoNotConfigured(projectCode, projectName) {
  return new McpError(
    "REPO_NOT_CONFIGURED",
    `项目 ${projectName || projectCode || ""} 还没有在平台绑定代码仓库。请先调用 project_repo_bind，或到平台「项目设置 → 代码仓库」填写仓库地址。`,
    { project_code: projectCode || null, project_name: projectName || null },
  );
}

/** 平台项目返回的仓库信息。 */
export function repoInfoFromProject(project) {
  const repoUrl = String(project?.repo_url || "").trim();
  return {
    repo_url: repoUrl,
    default_branch: String(project?.default_branch || "").trim() || "main",
    repo_configured: Boolean(repoUrl),
  };
}

function packageCounts(items) {
  const counts = { total: items.length, completed: 0, executing: 0, pending: 0 };
  for (const item of items) {
    if (item.status === PACKAGE_STATUS.completed) counts.completed += 1;
    else if (item.status === PACKAGE_STATUS.executing) counts.executing += 1;
    else if (item.status === PACKAGE_STATUS.pending) counts.pending += 1;
  }
  return counts;
}

/**
 * 当前该做的任务包：
 * 执行中 > 第一个待执行；全部已完成返回 null。
 */
export function selectCurrentPackage(items) {
  const list = Array.isArray(items) ? items : [];
  const byStatus = (status) => list.find((item) => item.status === status) || null;
  return byStatus(PACKAGE_STATUS.executing) || byStatus(PACKAGE_STATUS.pending) || null;
}

/** 单个任务包当前建议动作。 */
export function packageAction(status, isCurrent) {
  if (status === PACKAGE_STATUS.completed) return "无需处理";
  if (status === PACKAGE_STATUS.executing) return isCurrent ? "继续执行" : "执行中";
  return isCurrent ? "开始执行" : "待执行";
}

function displayWidth(text) {
  let width = 0;
  for (const ch of String(text || "")) {
    width += /[\u1100-\u115f\u2e80-\ua4cf\ua960-\ua97f\uac00-\ud7a3\uf900-\ufaff\ufe10-\ufe19\ufe30-\ufe6f\uff00-\uff60\uffe0-\uffe6]/.test(ch)
      ? 2
      : 1;
  }
  return width;
}

function padDisplay(text, width) {
  const value = String(text || "");
  return value + " ".repeat(Math.max(0, width - displayWidth(value)));
}

/** 多行中文任务包摘要，当前项带 ← 当前 标记。 */
export function buildPackageSummaryText(items) {
  const list = Array.isArray(items) ? items : [];
  if (!list.length) return "该任务还没有开发任务包。";
  const sorted = list.slice().sort((a, b) => Number(a.seq || 0) - Number(b.seq || 0));
  const current = selectCurrentPackage(sorted);
  return sorted
    .map((item) => {
      const mark =
        item.status === PACKAGE_STATUS.completed
          ? "✓"
          : item.status === PACKAGE_STATUS.executing
            ? "▶"
            : "○";
      const label = padDisplay(`${item.seq}. ${item.module_name}`, 18);
      const isCurrent = current && current.id === item.id;
      return `${mark} ${label} ${item.status}${isCurrent ? "   ← 当前" : ""}`;
    })
    .join("\n");
}

/** task_list 单行中文摘要。 */
export function taskListDisplay({
  projectCode = "",
  projectName = "",
  taskTypeName = "",
  status = "",
  repoConfigured = false,
  total = 0,
  completed = 0,
  current = null,
} = {}) {
  const head = [projectCode, projectName].filter(Boolean).join(" ") || "未知项目";
  const parts = [head, taskTypeName || "编码", status || "未开始"];
  if (!repoConfigured) {
    parts.push("未绑定代码仓库");
  } else if (current) {
    parts.push(`${completed}/${total} 已完成`);
    parts.push(`当前：${current.seq}. ${current.module_name}（${current.status}）`);
  } else if (total > 0) {
    parts.push(`${completed}/${total} 已完成`);
    parts.push("全部已完成");
  } else {
    parts.push("暂无任务包");
  }
  return parts.join(" — ");
}

function workspaceRootFor(cfg) {
  return resolveWorkspaceRoot(cfg?.workspace_root || "");
}

/** 本地工作区是否存在且是 git 仓库（不访问远程）。 */
export function workspaceStatus(root, projectCode, repoUrl, projectId = "") {
  if (!repoUrl) return { workspace_path: "", workspace_ready: false };
  let workspacePath = "";
  try {
    workspacePath = workspacePathFor(root, projectCode, repoUrl, projectId);
  } catch {
    return { workspace_path: "", workspace_ready: false };
  }
  return {
    workspace_path: workspacePath,
    workspace_ready: fs.existsSync(workspacePath) && isGitRepository(workspacePath),
  };
}

async function mapLimit(items, limit, worker) {
  const list = Array.isArray(items) ? items : [];
  const out = new Array(list.length);
  let index = 0;
  const runners = Array.from({ length: Math.min(Math.max(limit, 1), list.length || 1) }, async () => {
    while (index < list.length) {
      const current = index;
      index += 1;
      out[current] = await worker(list[current], current);
    }
  });
  await Promise.all(runners);
  return out;
}

function projectEntry(project, repoPath, branch) {
  return {
    code: project.code || "",
    name: project.name || "",
    repo: repoPath || "",
    base: branch || "main",
    repo_url: project.repo_url || "",
    default_branch: branch || "main",
  };
}

function localRepoForBinding(cfg, projectId, repoUrl) {
  const entry = cfg.projects?.[projectId];
  if (!repoUrl || !entry?.repo) return "";
  return entry.repo;
}

/** 任务详情里的项目仓库信息（详情接口已带回，缺省时查项目列表）。 */
async function taskRepoInfo(client, detail, task) {
  const fromDetail = repoInfoFromProject(detail);
  if (fromDetail.repo_configured) {
    return { ...fromDetail, project_code: detail?.project_code || "" };
  }
  try {
    const data = await client.listProjects();
    const project = (data?.items || []).find((item) => item.id === task.project_id);
    if (project) {
      return { ...repoInfoFromProject(project), project_code: project.code || "" };
    }
  } catch {
    // 项目列表失败时按未配置处理，避免把任务包误当成可用
  }
  return { repo_url: "", default_branch: "main", repo_configured: false, project_code: detail?.project_code || "" };
}

/** 校验仓库地址与本地配置，准备本地工作区（必要时 clone）。 */
function prepareTaskWorkspace({ cfg, repoInfo, projectId, repoPath = "" }) {
  const override = String(repoPath || "").trim();
  const cached = override || localRepoForBinding(cfg, projectId, repoInfo.repo_url);
  return prepareWorkspace({
    projectId,
    projectCode: repoInfo.project_code,
    repoUrl: repoInfo.repo_url,
    defaultBranch: repoInfo.default_branch,
    repoPath: cached,
    workspaceRoot: workspaceRootFor(cfg),
  });
}

function logDebug(...args) {
  if (process.env.NWAI_DEBUG) process.stderr.write(`[nwbd-mcp] ${args.join(" ")}\n`);
}

/**
 * 把 .nwbd/ 加入仓库 .gitignore，只追加一次。
 * 返回值表示本次是否真的写入了内容。
 */
export function ensureNwbdIgnored(repo) {
  const file = path.join(repo, ".gitignore");
  let text = "";
  if (fs.existsSync(file)) text = fs.readFileSync(file, "utf8");
  const ignored = text
    .split(/\r?\n/)
    .map((line) => line.trim())
    .some((line) => line === ".nwbd" || line === ".nwbd/" || line === "/.nwbd" || line === "/.nwbd/");
  if (ignored) return false;

  let addition = "";
  if (text && !/\r?\n$/.test(text)) addition += "\n";
  if (text) addition += "\n";
  addition += ".nwbd/\n";
  fs.writeFileSync(file, text + addition, "utf8");
  return true;
}

function readTaskId(args) {
  const taskId = String(args?.task_id || "").trim();
  if (!taskId) {
    throw new McpError("INVALID_ARGUMENT", "缺少参数 task_id。");
  }
  return taskId;
}

function readPackageId(args) {
  const packageId = String(args?.package_id || "").trim();
  if (!packageId) {
    throw new McpError("INVALID_ARGUMENT", "缺少参数 package_id；请传当前要更新/提交的任务包 ID。");
  }
  return packageId;
}

function readStatusDescription(args) {
  const description = String(args?.status_description || "").trim();
  if (!description) {
    throw new McpError("INVALID_ARGUMENT", "缺少参数 status_description；请写清楚当前任务包的整体进展。");
  }
  if ([...description].length > 2000) {
    throw new McpError("INVALID_ARGUMENT", "status_description 不能超过 2000 字。");
  }
  return description;
}

function gitCommitAndPush(repo, message) {
  let committed = false;
  try {
    const dirty = runGit(["status", "--porcelain"], repo).trim();
    if (dirty) {
      runGit(["add", "-A"], repo);
      runGit(["commit", "-m", message], repo);
      committed = true;
    }
  } catch (err) {
    throw new McpError("GIT_COMMIT_FAILED", `代码提交失败：${err.message}`, { repo });
  }
  let commit = "";
  let branch = "";
  try {
    commit = runGit(["rev-parse", "HEAD"], repo).trim();
    branch = runGit(["rev-parse", "--abbrev-ref", "HEAD"], repo).trim();
    if (!branch || branch === "HEAD") {
      throw new Error("当前仓库处于 detached HEAD 状态，无法推送");
    }
    runGit(["push", "-u", "origin", branch], repo);
  } catch (err) {
    throw new McpError("GIT_PUSH_FAILED", `代码推送失败：${err.message}`, { repo, branch });
  }
  return { committed, commit, branch, pushed: true };
}

function resolveRepo(args, fallback) {
  const raw = args?.repo ? String(args.repo) : fallback || process.cwd();
  const target = path.resolve(raw);
  if (!fs.existsSync(target)) {
    throw new McpError("REPO_NOT_FOUND", `仓库路径不存在：${target}`, { repo: target });
  }
  if (!isGitRepo(target)) {
    throw new McpError("NOT_A_GIT_REPO", `不是 git 仓库：${target}`, { repo: target });
  }
  return repoRoot(target);
}

function bindProject(cfg, projectId, entry) {
  cfg.projects[projectId] = entry;
  saveConfig(cfg);
}

function taskLink(platform, taskId) {
  return `${trimPlatform(platform)}/tasks/${taskId}`;
}

function jsonText(value) {
  return JSON.stringify(value, null, 2);
}

/**
 * 构造 MCP 工具集。所有工具共享一个登录会话与平台地址。
 * @param {{platform?: string, cwd?: string}} options
 */
export function createToolkit({ platform: launchPlatform, cwd = process.cwd() } = {}) {
  const pendingAuth = {
    session: null,
    url: "",
    platform: "",
    status: "idle",
    result: null,
    error: null,
    startedAt: 0,
    expiresAt: 0,
  };

  function currentPlatform() {
    const cfg = loadConfig();
    return trimPlatform(launchPlatform || process.env.NWBD_PLATFORM || cfg.platform || "");
  }

  function authContext() {
    const cfg = loadConfig();
    const platform = currentPlatform();
    if (!platform) {
      throw new McpError(
        "PLATFORM_NOT_CONFIGURED",
        "没有配置平台地址。启动 MCP 时传 --platform，或先调用 auth_start。",
      );
    }
    const samePlatform = !cfg.platform || trimPlatform(cfg.platform) === platform;
    if (!cfg.token || !samePlatform) {
      throw notLoggedIn(platform);
    }
    return { cfg, platform, client: new PlatformApi(platform, cfg.token) };
  }

  function resetPending(reason) {
    if (pendingAuth.session) {
      try {
        pendingAuth.session.cancel();
      } catch {
        // 已结束的会话取消失败可忽略
      }
    }
    pendingAuth.session = null;
    pendingAuth.status = reason || "idle";
    pendingAuth.result = null;
    pendingAuth.error = null;
    pendingAuth.url = "";
  }

  function rememberAuthResult(session, platform) {
    session.done
      .then((result) => {
        if (pendingAuth.session !== session) return;
        pendingAuth.status = "done";
        pendingAuth.result = result;
      })
      .catch((err) => {
        if (pendingAuth.session !== session) return;
        pendingAuth.status = "failed";
        pendingAuth.error = err?.message || String(err);
      });
  }

  async function fetchTask(client, taskId) {
    try {
      return await client.getTask(taskId);
    } catch (err) {
      if (err.status === 404 || err.status === 403) throw taskNotFound(taskId, err);
      throw err;
    }
  }

  async function fetchPackages(client, taskId) {
    try {
      return await client.exportPackages(taskId);
    } catch (err) {
      if (err.code === "PACKAGE_NOT_SUPPORTED") return { items: [], total: 0, completed: 0 };
      if (err.status === 404 || err.status === 403) throw taskNotFound(taskId, err);
      throw err;
    }
  }

  const tools = {};

  tools.auth_start = {
    description:
      "第一步：开始浏览器授权登录。立即返回授权地址，不会阻塞等待。拿到 url 后请提示用户在浏览器中打开并点「允许」，然后调用 auth_status 查询结果。已有登录态时直接返回 already_logged_in。首次使用 nwbd MCP 必须先完成这一步。",
    inputSchema: {
      type: "object",
      properties: {
        device: { type: "string", description: "设备名，默认取主机名，便于在平台上区分登录设备" },
      },
      additionalProperties: false,
    },
    async handler(args = {}) {
      const cfg = loadConfig();
      const platform = currentPlatform();
      if (!platform) {
        throw new McpError(
          "PLATFORM_NOT_CONFIGURED",
          "没有配置平台地址。请用 --platform 启动 nwbd-mcp，或先设置配置里的 platform。",
        );
      }
      if (cfg.token && (!cfg.platform || trimPlatform(cfg.platform) === platform)) {
        const client = new PlatformApi(platform, cfg.token);
        try {
          const me = await client.me();
          const user = me?.user || me || cfg.user || null;
          cfg.platform = platform;
          cfg.user = user;
          saveConfig(cfg);
          return { status: "already_logged_in", platform, user };
        } catch (err) {
          if (err.status !== 401) throw err;
          // token 失效，清掉旧登录态后继续走浏览器授权
          logDebug("已有 token 失效，重新授权");
          cfg.token = "";
          cfg.user = null;
          saveConfig(cfg);
        }
      }

      if (pendingAuth.session && pendingAuth.status === "pending" && Date.now() < pendingAuth.expiresAt) {
        return {
          status: "pending",
          url: pendingAuth.url,
          platform: pendingAuth.platform,
          expires_in_seconds: Math.max(0, Math.ceil((pendingAuth.expiresAt - Date.now()) / 1000)),
        };
      }

      resetPending("idle");
      const device = String(args.device || "").trim() || os.hostname() || "windows-pc";
      const session = await startBrowserLogin(platform, { device, timeoutMs: PENDING_TIMEOUT_MS });
      pendingAuth.session = session;
      pendingAuth.url = session.url;
      pendingAuth.platform = platform;
      pendingAuth.status = "pending";
      pendingAuth.startedAt = Date.now();
      pendingAuth.expiresAt = pendingAuth.startedAt + PENDING_TIMEOUT_MS;
      rememberAuthResult(session, platform);
      return {
        status: "pending",
        url: session.url,
        platform,
        expires_in_seconds: Math.floor(PENDING_TIMEOUT_MS / 1000),
      };
    },
  };

  tools.auth_status = {
    description:
      "查询登录状态。在 auth_start 之后轮询调用：用户完成浏览器授权后，本工具会保存 token 与用户信息到本地配置并返回 logged_in=true。已登录时可直接调用，用于确认当前身份。",
    inputSchema: { type: "object", properties: {}, additionalProperties: false },
    async handler() {
      const cfg = loadConfig();
      const platform = currentPlatform();

      if (pendingAuth.session) {
        if (pendingAuth.status === "done" && pendingAuth.result?.token) {
          cfg.platform = pendingAuth.platform || platform;
          cfg.token = pendingAuth.result.token;
          cfg.user = pendingAuth.result.user || null;
          saveConfig(cfg);
          const session = pendingAuth.session;
          pendingAuth.session = null;
          pendingAuth.status = "idle";
          pendingAuth.result = null;
          pendingAuth.url = "";
          try {
            session.cancel();
          } catch {
            // 已自然结束
          }
          return {
            logged_in: true,
            user: cfg.user,
            platform: cfg.platform,
            pending: false,
          };
        }
        if (pendingAuth.status === "failed") {
          const message = pendingAuth.error || "授权失败";
          pendingAuth.session = null;
          pendingAuth.status = "idle";
          pendingAuth.error = null;
          pendingAuth.url = "";
          return {
            logged_in: Boolean(cfg.token),
            user: cfg.user,
            platform,
            pending: false,
            error: { code: "AUTH_FAILED", message },
          };
        }
        return {
          logged_in: Boolean(cfg.token && cfg.user),
          user: cfg.user || null,
          platform: platform || pendingAuth.platform,
          pending: true,
          auth_url: pendingAuth.url,
          expires_in_seconds: Math.max(0, Math.ceil((pendingAuth.expiresAt - Date.now()) / 1000)),
        };
      }

      if (!cfg.token || !platform || (cfg.platform && trimPlatform(cfg.platform) !== platform)) {
        return { logged_in: false, user: null, platform: platform || null, pending: false };
      }

      let user = cfg.user || null;
      try {
        const me = await new PlatformApi(platform, cfg.token).me();
        user = me?.user || me || null;
        if (user) {
          cfg.user = user;
          saveConfig(cfg);
        }
      } catch (err) {
        if (err.status === 401) {
          cfg.token = "";
          cfg.user = null;
          saveConfig(cfg);
          return { logged_in: false, user: null, platform, pending: false };
        }
        // 网络故障时保留本地登录态，附带提示，避免把用户误判为未登录。
        return {
          logged_in: true,
          user,
          platform,
          pending: false,
          warning: `无法校验登录态：${err.message}`,
        };
      }
      return { logged_in: true, user, platform, pending: false };
    },
  };

  tools.project_list = {
    description:
      "列出已绑定的本地项目。每个项目包含项目编号、名称、本地仓库路径、基线分支和平台登记的仓库地址。任务拉取、产出提交都依赖项目绑定关系。",
    inputSchema: { type: "object", properties: {}, additionalProperties: false },
    async handler() {
      const cfg = loadConfig();
      const items = Object.entries(cfg.projects || {}).map(([id, entry]) => ({
        id,
        code: entry.code || "",
        name: entry.name || "",
        repo: entry.repo || "",
        base: entry.base || "main",
        repo_url: entry.repo_url || "",
        default_branch: entry.default_branch || entry.base || "main",
      }));
      return {
        count: items.length,
        platform: trimPlatform(cfg.platform),
        workspace_root: workspaceRootFor(cfg),
        items,
      };
    },
  };

  tools.project_repo_bind = {
    description:
      "绑定项目的代码仓库（推荐首先调用）。参数 project_code 是项目编号（例如 26HT112），repo_url 是平台事实来源的仓库地址，default_branch 默认 main。会先保存到平台项目设置，再准备本地工作区：给了 repo 就校验 origin 是否匹配；没给 repo 就自动 clone 到 %USERPROFILE%\\nwbd\\workspaces\\<项目编号>\\<仓库名>。无权限时会明确报错。未绑定仓库的编码任务无法开始，也不会返回任务包。",
    inputSchema: {
      type: "object",
      properties: {
        project_code: { type: "string", description: "平台项目编号，例如 26HT112" },
        task_id: { type: "string", description: "\u53ef\u9009\uff0c\u7f16\u7801\u4efb\u52a1 ID\uff1b\u5f00\u53d1\u4eba\u5458\u53ef\u901a\u8fc7\u81ea\u5df1\u7684\u4efb\u52a1\u7ed1\u5b9a\u9879\u76ee\u4ed3\u5e93" },
        repo_url: {
          type: "string",
          description: "仓库地址，支持 git@host:group/repo.git、https://host/group/repo.git、ssh://git@host/group/repo.git",
        },
        default_branch: { type: "string", description: "默认分支，默认 main" },
        repo: { type: "string", description: "可选，本地已有仓库路径；不填则自动 clone 到默认目录" },
      },
      required: ["project_code", "repo_url"],
      additionalProperties: false,
    },
    async handler(args = {}) {
      const code = String(args.project_code || "").trim();
      if (!code) throw new McpError("INVALID_ARGUMENT", "缺少参数 project_code。");
      const repoUrl = String(args.repo_url || "").trim();
      if (!repoUrl) throw new McpError("INVALID_ARGUMENT", "缺少参数 repo_url。");
      const branch = String(args.default_branch || "main").trim() || "main";
      const { cfg, client } = authContext();
      const list = await client.listProjects(code);
      const project = (list?.items || []).find((item) => item.code === code);
      if (!project) {
        throw new McpError(
          "PROJECT_NOT_FOUND",
          `没有找到项目编号 ${code}。请确认编号是否正确、当前账号是否为该项目成员。`,
          { project_code: code },
        );
      }

      // Prefer task-level binding when the developer owns a coding task.
      let bindTaskId = String(args.task_id || "").trim();
      if (bindTaskId) {
        const detail = await client.getTask(bindTaskId);
        const bindTask = normalizeTask(detail);
        if (bindTask.project_id !== project.id) {
          throw new McpError(
            "TASK_PROJECT_MISMATCH",
            `\u4efb\u52a1 ${bindTaskId} \u4e0d\u5c5e\u4e8e\u9879\u76ee ${code}\uff0c\u8bf7\u68c0\u67e5\u53c2\u6570\u3002`,
            { task_id: bindTaskId, project_code: code },
          );
        }
      } else {
        try {
          const mine = await client.listMyTasks();
          const candidate = (mine?.items || []).find(
            (item) => item.project_id === project.id && isCodingTaskType(item.task_type_code),
          );
          if (candidate) bindTaskId = candidate.id;
        } catch (err) {
          logDebug("\u8bfb\u53d6\u6211\u7684\u4efb\u52a1\u5931\u8d25\uff0c\u5c1d\u8bd5\u9879\u76ee\u7ea7\u7ed1\u5b9a", err.message);
        }
      }

      try {
        if (bindTaskId) {
          await client.updateMyTaskRepo(bindTaskId, { repo_url: repoUrl, default_branch: branch });
        } else {
          await client.updateProjectRepo(project.id, { repo_url: repoUrl, default_branch: branch });
        }
      } catch (err) {
        if (err.status === 403) {
          throw new McpError(
            "FORBIDDEN",
            `\u6ca1\u6709\u6743\u9650\u4e3a\u9879\u76ee ${code} \u7ed1\u5b9a\u4ee3\u7801\u4ed3\u5e93\u3002\u8bf7\u7528\u7f16\u7801\u4efb\u52a1\u8d1f\u8d23\u4eba\u7684\u8d26\u53f7\u64cd\u4f5c\uff0c\u6216\u8054\u7cfb\u9879\u76ee\u7ecf\u7406\u3002`,
            { project_code: code, task_id: bindTaskId || null, status: err.status },
          );
        }
        throw err;
      }

      const saved = { ...project, repo_url: repoUrl, default_branch: branch };
      let workspace;
      try {
        workspace = prepareWorkspace({
          projectId: project.id,
          projectCode: project.code || code,
          repoUrl,
          defaultBranch: branch,
          repoPath: String(args.repo || "").trim(),
          workspaceRoot: workspaceRootFor(cfg),
        });
      } catch (err) {
        if (err instanceof WorkspaceError) {
          throw new McpError(err.code, `${err.message}（平台仓库地址已保存，可修复本地问题后重试）`, {
            ...err.detail,
            repo_saved: true,
          });
        }
        throw err;
      }

      const entry = projectEntry(saved, workspace.path, branch);
      cfg.projects[project.id] = entry;
      saveConfig(cfg);

      return {
        id: project.id,
        code: entry.code,
        name: entry.name,
        repo_url: repoUrl,
        default_branch: branch,
        bound_via_task_id: bindTaskId || null,
        workspace_path: workspace.path,
        cloned: workspace.cloned,
        workspace_root: workspaceRootFor(cfg),
        display: `${entry.code} ${entry.name} — 仓库已绑定 — ${workspace.cloned ? "已自动 clone" : "使用本地目录"}`,
      };
    },
  };

  tools.project_bind = {
    description:
      "本地工作区绑定（兼容入口）：把项目编号绑定到本机已有的 git 仓库目录。平台仓库地址是事实来源；如果平台还没配置 repo_url，请优先调用 project_repo_bind，本工具会返回提醒。绑定后 task_pull/task_submit 会优先使用该目录，但会校验 origin 与平台仓库地址一致。",
    inputSchema: {
      type: "object",
      properties: {
        project_code: { type: "string", description: "平台项目编号，例如 26HT066" },
        repo: { type: "string", description: "本地 git 仓库路径，默认当前工作目录" },
        base: { type: "string", description: "基线分支，默认 main" },
      },
      required: ["project_code"],
      additionalProperties: false,
    },
    async handler(args = {}) {
      const code = String(args.project_code || "").trim();
      if (!code) throw new McpError("INVALID_ARGUMENT", "缺少参数 project_code。");
      const { cfg, client } = authContext();
      const repo = resolveRepo(args, cwd);
      const list = await client.listProjects(code);
      const project = (list?.items || []).find((item) => item.code === code);
      if (!project) {
        throw new McpError(
          "PROJECT_NOT_FOUND",
          `没有找到项目编号 ${code}。请确认编号是否正确、当前账号是否为该项目成员。`,
          { project_code: code },
        );
      }
      const repoInfo = repoInfoFromProject(project);
      const base = String(args.base || repoInfo.default_branch || "main").trim() || "main";
      if (repoInfo.repo_configured) {
        try {
          prepareWorkspace({
            projectId: project.id,
            projectCode: project.code || code,
            repoUrl: repoInfo.repo_url,
            defaultBranch: base,
            repoPath: repo,
            workspaceRoot: workspaceRootFor(cfg),
          });
        } catch (err) {
          if (err instanceof WorkspaceError) {
            throw new McpError(err.code, err.message, err.detail);
          }
          throw err;
        }
      }
      const entry = projectEntry({ ...project, ...repoInfo }, repo, base);
      bindProject(cfg, project.id, entry);
      const warning = repoInfo.repo_configured
        ? ""
        : "平台尚未配置代码仓库，请先调用 project_repo_bind 绑定仓库地址，否则编码任务无法开始、也不会展示任务包。";
      return {
        id: project.id,
        code: entry.code,
        name: entry.name,
        repo,
        base,
        repo_url: repoInfo.repo_url,
        default_branch: repoInfo.default_branch,
        warning: warning || undefined,
      };
    },
  };

  tools.task_list = {
    description:
      "列出当前登录用户名下的编码任务（TT18 编码、TT19 自测试），按项目分组展示。默认隐藏已完成/已废弃任务；include_done=true 可包含。每条任务带平台仓库配置状态、本机工作区状态和任务包进度；未绑定代码仓库时只提醒、不展示任务包。建议顺序：project_repo_bind（如未绑定）→ task_list → task_packages → task_pull。",
    inputSchema: {
      type: "object",
      properties: {
        status: { type: "string", description: "按任务状态精确过滤，例如 进行中" },
        include_done: { type: "boolean", description: "是否包含已完成/已废弃任务，默认 false" },
        limit: { type: "integer", description: "最多返回多少条，默认 50，上限 200" },
        project_code: { type: "string", description: "只看某个项目编号，例如 26HT112" },
      },
      additionalProperties: false,
    },
    async handler(args = {}) {
      const { client, platform, cfg } = authContext();
      const data = await client.listMyTasks();
      const status = String(args.status || "").trim();
      const includeDone = Boolean(args.include_done);
      const limit = Math.min(Math.max(Number(args.limit) || 50, 1), 200);
      const projectCodeFilter = String(args.project_code || "").trim();

      let tasks = (data?.items || []).filter((task) => isCodingTaskType(task.task_type_code));
      if (status) tasks = tasks.filter((task) => task.status === status);
      if (!includeDone) tasks = tasks.filter((task) => !CANCELED_STATUSES.has(task.status));

      // 一次拉取可见项目，拿到 project_code / repo_url / default_branch，避免逐任务查询。
      let projects = [];
      try {
        const listData = await client.listProjects();
        projects = listData?.items || [];
      } catch (err) {
        logDebug("读取项目列表失败，任务列表按未绑定仓库展示", err.message);
      }
      const projectById = new Map(projects.map((item) => [item.id, item]));

      if (projectCodeFilter) {
        tasks = tasks.filter((task) => {
          const project = projectById.get(task.project_id);
          return (project?.code || "") === projectCodeFilter;
        });
      }

      const total = tasks.length;
      tasks = tasks.slice(0, limit);
      const root = workspaceRootFor(cfg);

      // 只为已绑定仓库的任务拉任务包，限制并发，控制请求量。
      const packageByTask = new Map();
      const withRepo = tasks.filter((task) => repoInfoFromProject(projectById.get(task.project_id)).repo_configured);
      const fetched = await mapLimit(withRepo, PACKAGE_FETCH_CONCURRENCY, async (task) => {
        try {
          return { id: task.id, exported: await client.exportPackages(task.id) };
        } catch (err) {
          if (err.status === 403 || err.status === 404) return { id: task.id, exported: null };
          logDebug(`读取任务 ${task.id} 任务包失败`, err.message);
          return { id: task.id, exported: null };
        }
      });
      for (const item of fetched) packageByTask.set(item.id, item.exported);

      const items = tasks.map((task) => {
        const project = projectById.get(task.project_id) || {};
        const repoInfo = repoInfoFromProject(project);
        const projectCode = project.code || "";
        const workspace = workspaceStatus(root, projectCode, repoInfo.repo_url, task.project_id);
        const exported = packageByTask.get(task.id);
        const modules = packageModules(exported);
        const counts = packageCounts(modules);
        const current = repoInfo.repo_configured ? selectCurrentPackage(modules) : null;
        const packagesAvailable = repoInfo.repo_configured && modules.length > 0;
        const base = {
          project_code: projectCode,
          project_name: project.name || task.project_name || "",
          task_id: task.id,
          task_type_code: task.task_type_code,
          task_type_name: task.task_type || "",
          status: task.status,
          name: task.name,
          plan_due: task.plan_due,
          repo_url: repoInfo.repo_url,
          default_branch: repoInfo.default_branch,
          repo_configured: repoInfo.repo_configured,
          workspace_path: workspace.workspace_path,
          workspace_ready: workspace.workspace_ready,
          packages_available: packagesAvailable,
        };
        if (!repoInfo.repo_configured) {
          return {
            ...base,
            message: "请先在平台绑定代码仓库，或把仓库地址告诉我。",
            display: taskListDisplay({
              projectCode,
              projectName: base.project_name,
              taskTypeName: base.task_type_name,
              status: task.status,
              repoConfigured: false,
            }),
          };
        }
        return {
          ...base,
          total: counts.total,
          completed: counts.completed,
          executing: counts.executing,
          pending: counts.pending,
          current: current
            ? { id: current.id, seq: current.seq, module_name: current.module_name, status: current.status }
            : null,
          display: taskListDisplay({
            projectCode,
            projectName: base.project_name,
            taskTypeName: base.task_type_name,
            status: task.status,
            repoConfigured: true,
            total: counts.total,
            completed: counts.completed,
            current,
          }),
        };
      });

      // 按项目编号、计划完成日、任务 ID 稳定排序，多任务时按项目聚在一起。
      items.sort((a, b) => {
        const byProject = String(a.project_code).localeCompare(String(b.project_code), "zh-CN");
        if (byProject !== 0) return byProject;
        const byDue = String(a.plan_due || "9999-12-31").localeCompare(String(b.plan_due || "9999-12-31"));
        if (byDue !== 0) return byDue;
        return String(a.task_id).localeCompare(String(b.task_id));
      });

      return {
        platform,
        workspace_root: root,
        total,
        count: items.length,
        truncated: total > items.length,
        items,
        display: items.map((item) => item.display).join("\n"),
      };
    },
  };

  tools.task_packages = {
    description:
      "查看单个编码任务的全部开发任务包：哪些已完成、哪些执行中、每个任务包最新状态描述与更新时间、当前该做哪个。按 seq 排序，返回计数与多行中文摘要（当前项标记 ← 当前）。平台未绑定代码仓库时返回 REPO_NOT_CONFIGURED，不返回空列表；先调用 project_repo_bind。不返回完整需求/设计长文本。",
    inputSchema: {
      type: "object",
      properties: { task_id: { type: "string", description: "任务 ID" } },
      required: ["task_id"],
      additionalProperties: false,
    },
    async handler(args = {}) {
      const taskId = readTaskId(args);
      const { client, cfg } = authContext();
      const detail = await fetchTask(client, taskId);
      const task = normalizeTask(detail);
      const repoInfo = await taskRepoInfo(client, detail, task);
      if (!repoInfo.repo_configured) {
        throw repoNotConfigured(repoInfo.project_code, task.project_name);
      }
      const exported = await fetchPackages(client, taskId);
      const modules = packageModules(exported).sort((a, b) => Number(a.seq || 0) - Number(b.seq || 0));
      const counts = packageCounts(modules);
      const current = selectCurrentPackage(modules);
      const root = workspaceRootFor(cfg);
      const workspace = workspaceStatus(root, repoInfo.project_code, repoInfo.repo_url, task.project_id);
      const items = modules.map((item) => ({
        id: item.id,
        seq: item.seq,
        module_name: item.module_name,
        module_path: item.module_path,
        status: item.status,
        completed: item.status === PACKAGE_STATUS.completed,
        status_description: item.status_description,
        status_updated_at: item.status_updated_at,
        current: Boolean(current && current.id === item.id),
        action: packageAction(item.status, Boolean(current && current.id === item.id)),
      }));
      return {
        task: {
          id: task.id,
          name: task.name,
          task_type_code: task.task_type_code,
          task_type_name: task.task_type || "",
          status: task.status,
        },
        project: {
          id: task.project_id,
          code: repoInfo.project_code,
          name: task.project_name || "",
        },
        repo: {
          repo_url: repoInfo.repo_url,
          default_branch: repoInfo.default_branch,
          workspace_path: workspace.workspace_path,
          workspace_ready: workspace.workspace_ready,
        },
        counts,
        current: current
          ? {
              id: current.id,
              seq: current.seq,
              module_name: current.module_name,
              status: current.status,
              status_description: current.status_description,
              status_updated_at: current.status_updated_at,
            }
          : null,
        items,
        summary_text: buildPackageSummaryText(modules),
      };
    },
  };

  tools.task_get = {
    description:
      "读取单个编码任务详情、平台仓库配置、本机工作区状态与任务包摘要。平台未绑定代码仓库时不返回 modules，只提示先 project_repo_bind。需要完整任务包时调用 task_pull 拉取到本地。",
    inputSchema: {
      type: "object",
      properties: { task_id: { type: "string", description: "任务 ID" } },
      required: ["task_id"],
      additionalProperties: false,
    },
    async handler(args = {}) {
      const taskId = readTaskId(args);
      const { client, platform, cfg } = authContext();
      const detail = await fetchTask(client, taskId);
      const task = normalizeTask(detail);
      const repoInfo = await taskRepoInfo(client, detail, task);
      const root = workspaceRootFor(cfg);
      const workspace = workspaceStatus(root, repoInfo.project_code, repoInfo.repo_url, task.project_id);

      let packages;
      if (!repoInfo.repo_configured) {
        packages = {
          available: false,
          total: 0,
          completed: 0,
          message: "请先在平台绑定代码仓库，或把仓库地址告诉我。",
        };
      } else {
        const exported = await fetchPackages(client, taskId);
        const modules = packageModules(exported);
        const counts = packageCounts(modules);
        const current = selectCurrentPackage(modules);
        packages = {
          available: true,
          ...counts,
          current: current
            ? {
                id: current.id,
                seq: current.seq,
                module_name: current.module_name,
                status: current.status,
                status_description: current.status_description,
                status_updated_at: current.status_updated_at,
              }
            : null,
          modules,
        };
      }

      return {
        task: selectTaskFields(task),
        repo: {
          repo_url: repoInfo.repo_url,
          default_branch: repoInfo.default_branch,
          repo_configured: repoInfo.repo_configured,
          workspace_path: workspace.workspace_path,
          workspace_ready: workspace.workspace_ready,
        },
        packages,
        packages_available: Boolean(packages.available),
        project_bound: Boolean(workspace.workspace_path),
        project_repo: workspace.workspace_path,
        task_url: taskLink(platform, taskId),
      };
    },
  };

  tools.task_pull = {
    description:
      "把编码任务详情与全部开发任务包拉到本地工作区：自动按平台仓库地址 clone（未 clone 时）并切到默认分支，然后写入 <workspace>/.nwbd/tasks/<taskId>/：task.json、packages.json、PROMPT.md。会确保 .nwbd/ 已加入 .gitignore。平台未绑定仓库返回 REPO_NOT_CONFIGURED，任务没有任务包返回 PACKAGE_EMPTY。宿主 Agent 自己按 PROMPT.md 执行，MCP 不启动子 Agent。",
    inputSchema: {
      type: "object",
      properties: {
        task_id: { type: "string", description: "任务 ID" },
        repo: { type: "string", description: "覆盖本地仓库路径（可选），默认使用配置缓存或自动 clone 目录" },
        dest: {
          type: "string",
          description: "自定义输出目录（相对仓库根目录或绝对路径），默认 .nwbd/tasks/<taskId>",
        },
      },
      required: ["task_id"],
      additionalProperties: false,
    },
    async handler(args = {}) {
      const taskId = readTaskId(args);
      const { client, cfg } = authContext();
      const detail = await fetchTask(client, taskId);
      const task = normalizeTask(detail);
      const repoInfo = await taskRepoInfo(client, detail, task);
      if (!repoInfo.repo_configured) throw repoNotConfigured(repoInfo.project_code, task.project_name);

      const exported = await fetchPackages(client, taskId);
      const items = exported?.items || [];
      if (!items.length) {
        throw new McpError(
          "PACKAGE_EMPTY",
          "该任务还没有开发任务包。请先在平台上「按设计文档拆解」生成任务包。",
          { task_id: taskId },
        );
      }

      const workspace = prepareTaskWorkspace({
        cfg,
        repoInfo,
        projectId: task.project_id,
        repoPath: args.repo,
      });
      const repo = workspace.path;

      const destArg = String(args.dest || "").trim();
      const taskDirPath = destArg
        ? path.resolve(path.isAbsolute(destArg) ? destArg : path.join(repo, destArg))
        : path.join(repo, ".nwbd", "tasks", taskId);
      fs.mkdirSync(taskDirPath, { recursive: true });

      const taskFile = path.join(taskDirPath, "task.json");
      const packagesFile = path.join(taskDirPath, "packages.json");
      const promptFile = path.join(taskDirPath, "PROMPT.md");

      const mergedTask = { ...task, ...(exported?.task || {}), packages: items.length };
      fs.writeFileSync(taskFile, jsonText({ ...detail?.task, ...mergedTask }), "utf8");
      fs.writeFileSync(packagesFile, jsonText(exported), "utf8");
      fs.writeFileSync(promptFile, buildPrompt(mergedTask, items), "utf8");

      const gitignoreUpdated = ensureNwbdIgnored(repo);

      // 记录本机工作区映射（只是缓存，平台 repo_url 仍是事实来源）。
      cfg.projects[task.project_id] = {
        code: repoInfo.project_code || cfg.projects[task.project_id]?.code || "",
        name: task.project_name || cfg.projects[task.project_id]?.name || "",
        repo,
        base: repoInfo.default_branch,
        repo_url: repoInfo.repo_url,
        default_branch: repoInfo.default_branch,
      };
      saveConfig(cfg);

      return {
        task_id: taskId,
        task_name: task.name,
        project_code: repoInfo.project_code,
        repo,
        repo_url: repoInfo.repo_url,
        default_branch: repoInfo.default_branch,
        cloned: workspace.cloned,
        task_dir: taskDirPath,
        prompt_path: promptFile,
        package_count: items.length,
        modules: packageModules(exported).map((item) => ({
          id: item.id,
          seq: item.seq,
          module_name: item.module_name,
          module_path: item.module_path,
          status: item.status,
          status_description: item.status_description,
          status_updated_at: item.status_updated_at,
        })),
        gitignore_updated: gitignoreUpdated,
      };
    },
  };

  tools.task_package_update = {
    description:
      "更新当前任务包的最新状态描述（覆盖旧内容），返回更新后的状态、描述与更新时间。只更新指定的一个任务包；任务包原为「待执行」时会自动变为「执行中」。状态描述要稍详细，写清楚当前做到哪、已完成什么、下一步或阻塞点。",
    inputSchema: {
      type: "object",
      properties: {
        task_id: { type: "string", description: "任务 ID" },
        package_id: { type: "string", description: "任务包 ID" },
        status_description: { type: "string", description: "当前任务包的整体状态描述，覆盖旧内容（不超过 2000 字）" },
      },
      required: ["task_id", "package_id", "status_description"],
      additionalProperties: false,
    },
    async handler(args = {}) {
      const taskId = readTaskId(args);
      const packageId = readPackageId(args);
      const description = readStatusDescription(args);
      const { client } = authContext();
      const exported = await fetchPackages(client, taskId);
      const items = Array.isArray(exported?.items) ? exported.items : [];
      if (!items.length) {
        throw new McpError("PACKAGE_EMPTY", "该任务还没有开发任务包。请先在平台上拆解或新增任务包。", {
          task_id: taskId,
        });
      }
      const pkg = items.find((item) => item.id === packageId);
      if (!pkg) {
        throw new McpError("PACKAGE_NOT_FOUND", `任务包 ${packageId} 不存在或不属于当前任务。`, {
          task_id: taskId,
          package_id: packageId,
        });
      }
      const patch = { status_description: description };
      if (pkg.status === PACKAGE_STATUS.pending) {
        patch.status = PACKAGE_STATUS.executing;
      }
      const updated = await client.updatePackage(taskId, packageId, patch);
      return {
        task_id: taskId,
        package_id: packageId,
        module_name: updated?.module_name || pkg.module_name,
        status: updated?.status || patch.status || pkg.status,
        status_description: updated?.status_description || description,
        status_updated_at: updated?.status_updated_at || "",
      };
    },
  };

  tools.task_submit = {
    description:
      "完成并提交当前任务包：确保本地代码已 commit 并 push 到远端，然后把指定的这一个任务包改为「已完成」并写入最新状态描述。必须传 task_id、package_id 和 status_description；只更新当前任务包，不会改动其他任务包，也不上传 diff / zip / CHANGES.md 等文件产出。默认不完成整个任务；只有显式传 complete=true 才会尝试把任务标记为「已完成」。",
    inputSchema: {
      type: "object",
      properties: {
        task_id: { type: "string", description: "任务 ID" },
        package_id: { type: "string", description: "当前提交的任务包 ID" },
        status_description: { type: "string", description: "当前任务包完成时的整体状态描述，覆盖旧内容（不超过 2000 字）" },
        complete: {
          type: "boolean",
          description: "是否尝试把整个任务标记为已完成，默认 false",
        },
      },
      required: ["task_id", "package_id", "status_description"],
      additionalProperties: false,
    },
    async handler(args = {}) {
      const taskId = readTaskId(args);
      const packageId = readPackageId(args);
      const description = readStatusDescription(args);
      const { client, cfg, platform } = authContext();
      const detail = await fetchTask(client, taskId);
      const task = normalizeTask(detail);
      const exported = await fetchPackages(client, taskId);
      const items = Array.isArray(exported?.items) ? exported.items : [];
      if (!items.length) {
        throw new McpError("PACKAGE_EMPTY", "该任务还没有开发任务包。请先在平台上拆解或新增任务包。", {
          task_id: taskId,
        });
      }
      const pkg = items.find((item) => item.id === packageId);
      if (!pkg) {
        throw new McpError("PACKAGE_NOT_FOUND", `任务包 ${packageId} 不存在或不属于当前任务。`, {
          task_id: taskId,
          package_id: packageId,
        });
      }
      const repoInfo = await taskRepoInfo(client, detail, task);
      if (!repoInfo.repo_configured) throw repoNotConfigured(repoInfo.project_code, task.project_name);
      const workspace = prepareTaskWorkspace({ cfg, repoInfo, projectId: task.project_id });
      const repo = workspace.path;
      ensureNwbdIgnored(repo);
      const gitInfo = gitCommitAndPush(repo, `task(${taskId}): ${pkg.module_name}`);

      const updated = await client.updatePackage(taskId, packageId, {
        status: PACKAGE_STATUS.completed,
        status_description: description,
      });

      let completed = false;
      let completeError = "";
      if (args.complete === true) {
        try {
          await client.updateTaskStatus(taskId, "已完成");
          completed = true;
        } catch (err) {
          completeError = err.message;
        }
      }

      return {
        task_id: taskId,
        package_id: packageId,
        module_name: updated?.module_name || pkg.module_name,
        status: updated?.status || PACKAGE_STATUS.completed,
        status_description: updated?.status_description || description,
        status_updated_at: updated?.status_updated_at || "",
        git: gitInfo,
        completed,
        complete_error: completeError || undefined,
        task_url: taskLink(platform, taskId),
      };
    },
  };

  tools.task_status = {
    description:
      "查询任务当前状态、执行方式、负责人与任务包状态统计。用于确认哪些任务包已完成、哪些待执行或执行中。",
    inputSchema: {
      type: "object",
      properties: { task_id: { type: "string", description: "任务 ID" } },
      required: ["task_id"],
      additionalProperties: false,
    },
    async handler(args = {}) {
      const taskId = readTaskId(args);
      const { client, platform } = authContext();
      const detail = await fetchTask(client, taskId);
      const task = normalizeTask(detail);
      const exported = await fetchPackages(client, taskId);
      return {
        task_id: task.id,
        name: task.name,
        status: task.status,
        execution_mode: task.execution_mode || "",
        owner: { id: task.owner_id, name: task.owner_name },
        project_id: task.project_id,
        project_name: task.project_name,
        packages: summarizePackages(exported),
        task_url: taskLink(platform, taskId),
      };
    },
  };

  tools.doctor = {
    description:
      "环境自检：返回 Node 版本、平台地址、登录状态、配置文件路径、当前目录与 git 仓库识别结果。排查连接问题时使用。",
    inputSchema: { type: "object", properties: {}, additionalProperties: false },
    async handler() {
      const cfg = loadConfig();
      const platform = currentPlatform();
      let repo = "";
      try {
        if (isGitRepo(cwd)) repo = repoRoot(cwd);
      } catch {
        repo = "";
      }
      return {
        node: process.version,
        platform: platform || null,
        config_dir: configDir(),
        config_file: path.join(configDir(), "config.json"),
        logged_in: Boolean(cfg.token && platform),
        user: cfg.user || null,
        cwd,
        repo,
        workspace_root: workspaceRootFor(cfg),
        projects: Object.keys(cfg.projects || {}).length,
        server_version: packageVersion(),
      };
    },
  };

  function listTools() {
    return Object.entries(tools).map(([name, tool]) => ({
      name,
      description: tool.description,
      inputSchema: tool.inputSchema,
    }));
  }

  async function callTool(name, args = {}) {
    const tool = tools[name];
    if (!tool) {
      throw new McpError("UNKNOWN_TOOL", `未知工具：${name}`);
    }
    try {
      return await tool.handler(args || {});
    } catch (err) {
      if (err instanceof McpError) throw err;
      if (err.status === 401) {
        throw new McpError(
          "NOT_LOGGED_IN",
          "登录已失效，请重新调用 auth_start 完成浏览器授权。",
          errorDetail(err),
        );
      }
      const wrapped = new McpError(
        err.code || "TOOL_ERROR",
        err.message || String(err),
        { ...(err.detail || {}), ...errorDetail(err) },
      );
      throw wrapped;
    }
  }

  return { listTools, callTool, tools };
}

/** 把工具结果/错误转成 MCP 的 CallToolResult 结构。 */
export function toolResult(value) {
  return {
    content: [{ type: "text", text: jsonText(value) }],
    structuredContent: value,
  };
}

export function toolError(err) {
  const body = {
    ok: false,
    code: err?.code || "TOOL_ERROR",
    message: err?.message || String(err),
  };
  if (err?.detail) body.detail = err.detail;
  return {
    content: [{ type: "text", text: jsonText(body) }],
    isError: true,
  };
}

export { PENDING_TIMEOUT_MS };
