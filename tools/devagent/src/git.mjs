import { spawnSync } from "node:child_process";
import fs from "node:fs";

export function git(args, cwd) {
  const result = spawnSync("git", args, { cwd, encoding: "utf8", maxBuffer: 32 * 1024 * 1024 });
  if (result.error) {
    throw new Error(`执行 git 失败：${result.error.message}`);
  }
  if (result.status !== 0 && !args.includes("--porcelain")) {
    const detail = (result.stderr || result.stdout || "").trim();
    throw new Error(`git ${args.join(" ")} 失败：${detail.slice(0, 500)}`);
  }
  return (result.stdout || "").toString();
}

export function isGitRepo(dir) {
  if (!dir || !fs.existsSync(dir)) return false;
  const r = spawnSync("git", ["rev-parse", "--show-toplevel"], {
    cwd: dir,
    encoding: "utf8",
  });
  return r.status === 0;
}

export function repoRoot(dir) {
  return git(["rev-parse", "--show-toplevel"], dir).trim();
}

export function branchExists(repo, branch) {
  const r = spawnSync("git", ["rev-parse", "--verify", "--quiet", `refs/heads/${branch}`], {
    cwd: repo,
    encoding: "utf8",
  });
  return r.status === 0;
}

export function addWorktree(repo, worktreePath, branch, base) {
  if (!branchExists(repo, base)) {
    throw new Error(`基线分支 ${base} 不存在，请先 git fetch 或调整 --base`);
  }
  const args = ["worktree", "add", "-b", branch, worktreePath, base];
  git(args, repo);
  return worktreePath;
}

export function removeWorktree(repo, worktreePath) {
  spawnSync("git", ["worktree", "remove", "--force", worktreePath], {
    cwd: repo,
    encoding: "utf8",
  });
  spawnSync("git", ["worktree", "prune"], { cwd: repo, encoding: "utf8" });
}

export function diff(worktree) {
  // 已跟踪改动的 diff（暂存 + 未暂存）
  const tracked = git(["diff", "HEAD"], worktree);
  const stat = git(["diff", "HEAD", "--stat"], worktree);
  return { diff: tracked, stat };
}

export function changedFiles(worktree) {
  const out = git(["status", "--porcelain"], worktree);
  const files = [];
  for (const line of out.split(/\r?\n/)) {
    if (!line.trim()) continue;
    let file = line.slice(3).trim();
    if (file.includes(" -> ")) file = file.split(" -> ").pop();
    file = file.replace(/^"|"$/g, "");
    if (file) files.push(file);
  }
  return [...new Set(files)];
}
