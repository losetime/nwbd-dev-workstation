import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";

/** 本机默认工作区根目录：%USERPROFILE%\nwbd\workspaces */
export function defaultWorkspaceRoot() {
  const fromEnv = String(process.env.NWBD_WORKSPACE_ROOT || "").trim();
  if (fromEnv) return path.resolve(fromEnv);
  return path.join(os.homedir(), "nwbd", "workspaces");
}

/** 解析工作区根目录：显式配置 > 环境变量 > 默认目录。 */
export function resolveWorkspaceRoot(configured) {
  const value = String(configured || "").trim();
  if (!value) return defaultWorkspaceRoot();
  if (value === "~") return os.homedir();
  if (value.startsWith("~/") || value.startsWith("~\\")) {
    return path.resolve(path.join(os.homedir(), value.slice(2)));
  }
  return path.resolve(value);
}

/** 只保留安全字符，避免仓库名/项目编号带出路径穿越。 */
function safeSegment(value, fallback) {
  let text = String(value || "")
    .trim()
    .replace(/[^\w.-]+/g, "-")
    .replace(/-+/g, "-")
    .replace(/^[-.]+|[-.]+$/g, "");
  if (!text || text === "." || text === "..") text = fallback;
  return text.slice(0, 80);
}

/**
 * 从仓库地址解析仓库名，支持：
 *   git@host:group/exam.git / https://host/group/exam.git / ssh://git@host/group/exam.git
 * 去掉 .git 与末尾斜杠后再清洗。
 */
export function repoNameFromUrl(repoUrl) {
  let text = String(repoUrl || "").trim().replace(/[/\\]+$/, "");
  if (!text) return safeSegment("", "repo");
  // scp 风格没有 URL path，先按 :、/、\ 一起切（本地路径也兼容）
  const parts = text.split(/[\\/:]/).filter(Boolean);
  let name = parts[parts.length - 1] || "";
  name = name.replace(/\.git$/i, "");
  return safeSegment(name, "repo");
}

/** 项目编号目录名，保留 26HT112 这类编号。 */
export function projectDirName(projectCode, projectId = "") {
  return safeSegment(projectCode || projectId, "project");
}

/**
 * 目录规则：<workspace_root>/<项目编号>/<仓库名>。
 * 返回绝对路径；越界时抛错。
 */
export function workspacePathFor(workspaceRoot, projectCode, repoUrl, projectId = "") {
  const root = path.resolve(workspaceRoot);
  const target = path.resolve(root, projectDirName(projectCode, projectId), repoNameFromUrl(repoUrl));
  if (target !== root && !target.startsWith(root + path.sep)) {
    throw new WorkspaceError("WORKSPACE_INVALID", `工作区路径越界：${target}`, { root, target });
  }
  return target;
}

/**
 * 仓库地址归一化 key，用于比较平台地址与本地 origin。
 * 抹平 scp / ssh:// / https:// 差异，忽略协议、端口、用户和 .git 后缀。
 */
export function repoUrlKey(repoUrl) {
  const raw = String(repoUrl || "").trim().replace(/[/\\]+$/, "");
  if (!raw) return "";
  let host = "";
  let repoPath = "";
  const scp = raw.match(/^([^@/\s]+)@([^:/\s]+):(.+)$/);
  if (scp) {
    host = scp[2];
    repoPath = scp[3];
  } else {
    try {
      const parsed = new URL(raw);
      host = parsed.hostname;
      repoPath = parsed.pathname.replace(/^\/+/, "");
    } catch {
      return raw.toLowerCase().replace(/\.git$/i, "");
    }
  }
  return `${host.toLowerCase()}/${repoPath.replace(/^\/+/, "").replace(/\.git$/i, "").toLowerCase()}`;
}

/** 本地 git 仓库的 origin 地址；不是仓库或没有 origin 时返回空串。 */
export function remoteUrlOf(repo) {
  const result = spawnSync("git", ["remote", "get-url", "origin"], {
    cwd: repo,
    encoding: "utf8",
    maxBuffer: 4 * 1024 * 1024,
  });
  if (result.status !== 0) return "";
  return (result.stdout || "").trim();
}

export function isGitRepository(dir) {
  if (!dir || !fs.existsSync(dir)) return false;
  const result = spawnSync("git", ["rev-parse", "--show-toplevel"], {
    cwd: dir,
    encoding: "utf8",
  });
  return result.status === 0;
}

/** 分支名安全校验：不允许被 git 当成命令行参数。 */
export function safeBranchName(raw) {
  const branch = String(raw || "").trim() || "main";
  if (branch.length > 100 || branch.startsWith("-") || /[\s~^:?*[\\]/.test(branch) || branch.includes("..")) {
    throw new WorkspaceError("INVALID_BRANCH", `默认分支名不合法：${branch}`);
  }
  return branch;
}

export class WorkspaceError extends Error {
  constructor(code, message, detail) {
    super(message);
    this.name = "WorkspaceError";
    this.code = code;
    this.detail = detail;
  }
}

function trimDetail(text) {
  return String(text || "").trim().slice(0, 500);
}

function cloneFailure(stderr, repoUrl, target) {
  const detail = trimDetail(stderr);
  const lower = detail.toLowerCase();
  if (/permission denied|authentication failed|could not read username|access denied/.test(lower)) {
    return new WorkspaceError(
      "CLONE_AUTH_FAILED",
      `没有权限 clone 仓库 ${repoUrl}：请确认本机已配置 SSH key 或仓库访问凭证。${detail ? `（${detail}）` : ""}`,
      { repo_url: repoUrl, path: target },
    );
  }
  if (/could not resolve host|unable to access|connection timed out|network is unreachable|connection refused/.test(lower)) {
    return new WorkspaceError(
      "CLONE_NETWORK_FAILED",
      `clone 仓库失败，网络不可达：${repoUrl}。${detail ? `（${detail}）` : ""}`,
      { repo_url: repoUrl, path: target },
    );
  }
  return new WorkspaceError(
    "CLONE_FAILED",
    `clone 仓库失败：${repoUrl}${detail ? `（${detail}）` : ""}`,
    { repo_url: repoUrl, path: target },
  );
}

/** 校验已存在目录的 origin 与平台地址是否一致。 */
function assertRemoteMatches(repoPath, repoUrl) {
  const remote = remoteUrlOf(repoPath);
  if (!remote) {
    throw new WorkspaceError(
      "REPO_NO_ORIGIN",
      `目录 ${repoPath} 是 git 仓库，但没有 origin 远程地址，无法确认是否对应平台仓库。`,
      { repo: repoPath, repo_url: repoUrl },
    );
  }
  if (repoUrlKey(remote) !== repoUrlKey(repoUrl)) {
    throw new WorkspaceError(
      "REPO_MISMATCH",
      `本地仓库 ${repoPath} 的 origin（${remote}）与平台仓库（${repoUrl}）不一致，已停止操作，避免覆盖本地代码。`,
      { repo: repoPath, remote, repo_url: repoUrl },
    );
  }
  return remote;
}

/**
 * 准备本地工作区：已存在则校验 origin，不存在则 clone 并切到默认分支。
 * 平台 repo_url 是事实来源，repoPath 只是本机缓存/覆盖路径。
 */
export function prepareWorkspace({
  projectCode = "",
  projectId = "",
  repoUrl,
  defaultBranch = "main",
  repoPath = "",
  workspaceRoot = "",
} = {}) {
  const url = String(repoUrl || "").trim();
  if (!url) {
    throw new WorkspaceError("REPO_NOT_CONFIGURED", "项目还没有绑定代码仓库，请先调用 project_repo_bind。", {
      project_code: projectCode || undefined,
    });
  }
  const branch = safeBranchName(defaultBranch);

  if (repoPath) {
    const target = path.resolve(String(repoPath));
    if (!fs.existsSync(target)) {
      throw new WorkspaceError("REPO_NOT_FOUND", `本地仓库路径不存在：${target}`, { repo: target });
    }
    if (!isGitRepository(target)) {
      throw new WorkspaceError("NOT_A_GIT_REPO", `不是 git 仓库：${target}`, { repo: target });
    }
    const root = spawnSync("git", ["rev-parse", "--show-toplevel"], { cwd: target, encoding: "utf8" });
    const resolved = (root.stdout || "").trim() || target;
    const remote = assertRemoteMatches(resolved, url);
    return { path: resolved, cloned: false, existing: true, branch, remote };
  }

  const root = resolveWorkspaceRoot(workspaceRoot);
  const target = workspacePathFor(root, projectCode, url, projectId);

  if (fs.existsSync(target)) {
    if (!isGitRepository(target)) {
      throw new WorkspaceError(
        "WORKSPACE_NOT_GIT_REPO",
        `工作区目录已存在但不是 git 仓库：${target}。请手动清理或通过 project_bind 指定其他本地路径。`,
        { path: target },
      );
    }
    const remote = assertRemoteMatches(target, url);
    return { path: target, cloned: false, existing: true, branch, remote };
  }

  fs.mkdirSync(path.dirname(target), { recursive: true });
  const clone = spawnSync("git", ["clone", url, target], {
    encoding: "utf8",
    maxBuffer: 32 * 1024 * 1024,
    timeout: 10 * 60 * 1000,
  });
  if (clone.error) {
    throw new WorkspaceError("CLONE_FAILED", `执行 git clone 失败：${clone.error.message}`, {
      repo_url: url,
      path: target,
    });
  }
  if (clone.status !== 0) {
    try {
      fs.rmSync(target, { recursive: true, force: true });
    } catch {
      // 清理失败不覆盖原始 clone 错误
    }
    throw cloneFailure(clone.stderr || clone.stdout, url, target);
  }

  const checkout = spawnSync("git", ["checkout", branch], {
    cwd: target,
    encoding: "utf8",
    maxBuffer: 4 * 1024 * 1024,
  });
  if (checkout.status !== 0) {
    // Empty repositories have no HEAD; create the initial branch instead of failing.
    const head = spawnSync("git", ["rev-parse", "--verify", "HEAD"], {
      cwd: target,
      encoding: "utf8",
    });
    if (head.status !== 0) {
      const createBranch = spawnSync("git", ["checkout", "-b", branch], {
        cwd: target,
        encoding: "utf8",
        maxBuffer: 4 * 1024 * 1024,
      });
      if (createBranch.status !== 0) {
        const detail = trimDetail(createBranch.stderr || createBranch.stdout);
        throw new WorkspaceError(
          "BRANCH_NOT_FOUND",
          `\u4ed3\u5e93\u5df2 clone \u5230 ${target}\uff0c\u4f46\u521b\u5efa\u9ed8\u8ba4\u5206\u652f ${branch} \u5931\u8d25\uff1a${detail || "\u5206\u652f\u4e0d\u5b58\u5728"}`,
          { repo_url: url, path: target, branch },
        );
      }
      return { path: target, cloned: true, existing: false, branch, remote: url, empty: true };
    }
    const detail = trimDetail(checkout.stderr || checkout.stdout);
    throw new WorkspaceError(
      "BRANCH_NOT_FOUND",
      `\u4ed3\u5e93\u5df2 clone \u5230 ${target}\uff0c\u4f46\u5207\u6362\u9ed8\u8ba4\u5206\u652f ${branch} \u5931\u8d25\uff1a${detail || "\u5206\u652f\u4e0d\u5b58\u5728"}`,
      { repo_url: url, path: target, branch },
    );
  }

  return { path: target, cloned: true, existing: false, branch, remote: url };
}
