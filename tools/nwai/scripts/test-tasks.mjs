// task_pull / task_submit 冒烟测试：本地假平台 + 临时 git 仓库，不接触真实平台。
// 覆盖：任务包落盘、.gitignore 只追加一次、上传清单、任务包状态更新、默认不完成任务。
import assert from "node:assert/strict";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";

const TMP = fs.mkdtempSync(path.join(os.tmpdir(), "nwbd-mcp-test-"));
const HOME = path.join(TMP, "home");
const REPO = path.join(TMP, "repo");
const TASK_ID = "task-1";
const PROJECT_ID = "proj-1";
const PROJECT_CODE = "TEST-1";
const REPO_URL = "git@git.example.com:test/repo.git";

fs.mkdirSync(path.join(HOME, ".nwai"), { recursive: true });
fs.mkdirSync(path.join(REPO, "src"), { recursive: true });

const calls = { artifacts: [], packagePatches: [], statusPatches: [] };

const server = http.createServer((req, res) => {
  const url = new URL(req.url, "http://127.0.0.1");
  const send = (data) => {
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ code: "OK", data }));
  };
  const readBody = () =>
    new Promise((resolve) => {
      let body = "";
      req.on("data", (chunk) => (body += chunk));
      req.on("end", () => resolve(body));
    });

  if (req.method === "GET" && url.pathname === `/api/my/tasks/${TASK_ID}`) {
    send({
      task: {
        id: TASK_ID,
        name: "测试任务",
        project_id: PROJECT_ID,
        project_name: "测试项目",
        status: "执行中",
        owner_id: "u1",
        owner_name: "测试用户",
        task_type_code: "TT18",
        execution_mode: "human",
      },
      project_code: PROJECT_CODE,
      repo_url: REPO_URL,
      default_branch: "main",
    });
    return;
  }
  if (req.method === "GET" && url.pathname === "/api/projects") {
    send({
      items: [
        {
          id: PROJECT_ID,
          code: PROJECT_CODE,
          name: "测试项目",
          repo_url: REPO_URL,
          default_branch: "main",
        },
      ],
      total: 1,
    });
    return;
  }
  if (req.method === "GET" && url.pathname === `/api/my/tasks/${TASK_ID}/packages/export`) {
    send({
      task: { id: TASK_ID, name: "测试任务", project_id: PROJECT_ID, owner: "测试用户" },
      items: [
        { id: "p1", module_name: "模块A", module_path: "src", status: "待执行" },
        { id: "p2", module_name: "模块B", module_path: "src", status: "已通过" },
      ],
      total: 2,
      passed: 1,
    });
    return;
  }
  if (req.method === "POST" && url.pathname === `/api/my/tasks/${TASK_ID}/artifacts`) {
    calls.artifacts.push(req.headers["content-length"] || "0");
    readBody().then(send({ id: "artifact" }));
    return;
  }
  if (req.method === "PATCH" && url.pathname.startsWith(`/api/my/tasks/${TASK_ID}/packages/`)) {
    readBody().then((body) => {
      calls.packagePatches.push({ id: url.pathname.split("/").pop(), body });
      send({ id: url.pathname.split("/").pop(), status: "待复核" });
    });
    return;
  }
  if (req.method === "PATCH" && url.pathname === `/api/my/tasks/${TASK_ID}/status`) {
    readBody().then((body) => {
      calls.statusPatches.push(body);
      send({ ok: true });
    });
    return;
  }
  res.writeHead(404, { "Content-Type": "application/json" });
  res.end(JSON.stringify({ code: "NOT_FOUND", message: `mock 未实现：${req.method} ${url.pathname}` }));
});

await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
const platform = `http://127.0.0.1:${server.address().port}`;

// config.mjs 在导入时确定配置目录，必须先改 HOME 再动态导入。
process.env.USERPROFILE = HOME;
process.env.HOME = HOME;
fs.writeFileSync(
  path.join(HOME, ".nwai", "config.json"),
  JSON.stringify({
    platform,
    token: "test-token",
    user: { id: "u1", name: "测试用户" },
    model: null,
    projects: {
      [PROJECT_ID]: {
        code: PROJECT_CODE,
        name: "测试项目",
        repo: REPO,
        base: "main",
        repo_url: REPO_URL,
        default_branch: "main",
      },
    },
  }),
  "utf8",
);

const git = (...args) =>
  spawnSync("git", ["-c", "user.name=test", "-c", "user.email=test@example.com", ...args], {
    cwd: REPO,
    encoding: "utf8",
  });
assert.equal(git("init").status, 0);
assert.equal(git("remote", "add", "origin", REPO_URL).status, 0);
assert.equal(git("commit", "--allow-empty", "-m", "init").status, 0);

const { createToolkit } = await import("../src/mcp/tools.mjs");
const toolkit = createToolkit({ platform, cwd: REPO });

try {
  // 1. task_pull：任务包落盘 + .gitignore 追加一次
  const pulled = await toolkit.callTool("task_pull", { task_id: TASK_ID });
  assert.equal(pulled.package_count, 2);
  for (const name of ["task.json", "packages.json", "PROMPT.md"]) {
    assert.ok(fs.existsSync(path.join(pulled.task_dir, name)), `缺少 ${name}`);
  }
  assert.equal(pulled.gitignore_updated, true);
  const secondPull = await toolkit.callTool("task_pull", { task_id: TASK_ID });
  assert.equal(secondPull.gitignore_updated, false, "第二次拉取不应重复追加 .gitignore");
  const ignoreLines = fs
    .readFileSync(path.join(REPO, ".gitignore"), "utf8")
    .split(/\r?\n/)
    .filter((line) => line.trim() === ".nwbd/");
  assert.equal(ignoreLines.length, 1);

  // 2. 只有 .gitignore 变化时：NO_CHANGES，不上传、不改任务包
  await assert.rejects(
    toolkit.callTool("task_submit", { task_id: TASK_ID }),
    (err) => err.code === "NO_CHANGES",
  );
  assert.equal(calls.artifacts.length, 0);
  assert.equal(calls.packagePatches.length, 0);

  // 3. 有代码改动：上传 diff/zip/CHANGES.md，任务包改为待复核，默认不完成任务
  fs.writeFileSync(path.join(REPO, "src", "a.js"), "export const a = 1;\n");
  fs.writeFileSync(path.join(REPO, "CHANGES.md"), "# 改动\n\n- 新增 a.js\n");
  assert.equal(git("add", "-A").status, 0);
  const submitted = await toolkit.callTool("task_submit", {
    task_id: TASK_ID,
    summary: "测试提交",
  });
  const names = submitted.uploaded.map((item) => item.name).sort();
  assert.deepEqual(names, ["CHANGES.md", "SUMMARY.md", "changes.diff", "changes.zip"]);
  assert.equal(submitted.packages_updated, 1);
  assert.equal(submitted.completed, false);
  assert.equal(calls.statusPatches.length, 0, "默认不应把任务标记完成");
  assert.equal(calls.packagePatches.length, 1);
  assert.deepEqual(JSON.parse(calls.packagePatches[0].body), { status: "待复核" });
  assert.ok(calls.artifacts.length >= 3, "应上传多个产物");

  // 4. complete=true 才尝试完成任务
  const completed = await toolkit.callTool("task_submit", { task_id: TASK_ID, complete: true });
  assert.equal(completed.completed, true);
  assert.equal(calls.statusPatches.length, 1);

  console.log("✓ task_pull / task_submit 冒烟测试通过：落盘、.gitignore、上传、状态更新、完成开关");
} finally {
  server.close();
  fs.rmSync(TMP, { recursive: true, force: true });
}
