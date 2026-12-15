// task_pull / task_package_update / task_submit 冒烟测试：本地假平台 + 临时 git 仓库，不接触真实平台。
// 覆盖：任务包落盘、.gitignore 只追加一次、单任务包状态描述更新、本地提交推送、不上传文件产出、默认不完成任务。
import assert from "node:assert/strict";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";

const TMP = fs.mkdtempSync(path.join(os.tmpdir(), "nwbd-mcp-test-"));
const HOME = path.join(TMP, "home");
const REPO = path.join(TMP, "repo");
const REMOTE = path.join(TMP, "remote.git");
const TASK_ID = "task-1";
const PROJECT_ID = "proj-1";
const PROJECT_CODE = "TEST-1";

fs.mkdirSync(path.join(HOME, ".nwai"), { recursive: true });
fs.mkdirSync(path.join(REPO, "src"), { recursive: true });

const calls = { artifacts: [], packagePatches: [], statusPatches: [] };
const packages = [
  {
    id: "p1",
    task_id: TASK_ID,
    seq: 1,
    module_name: "模块A",
    module_path: "src",
    status: "待执行",
    status_description: "",
    status_updated_at: "2026-12-15T02:00:00Z",
  },
  {
    id: "p2",
    task_id: TASK_ID,
    seq: 2,
    module_name: "模块B",
    module_path: "src",
    status: "已完成",
    status_description: "模块B已完成并通过构建。",
    status_updated_at: "2026-12-15T02:10:00Z",
  },
];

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
      repo_url: REMOTE,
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
          repo_url: REMOTE,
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
      items: packages,
      total: packages.length,
      completed: packages.filter((item) => item.status === "已完成").length,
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
      const id = url.pathname.split("/").pop();
      const payload = JSON.parse(body || "{}");
      calls.packagePatches.push({ id, body: payload });
      const pkg = packages.find((item) => item.id === id) || { id, module_name: "模块A" };
      const updated = {
        ...pkg,
        status: payload.status ?? pkg.status,
        status_description: payload.status_description ?? pkg.status_description ?? "",
        status_updated_at: "2026-12-15T03:00:00Z",
      };
      send(updated);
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
        repo_url: REMOTE,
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

fs.mkdirSync(REMOTE, { recursive: true });
assert.equal(spawnSync("git", ["init", "--bare", REMOTE], { encoding: "utf8" }).status, 0);
assert.equal(git("init", "-b", "main").status, 0);
assert.equal(git("config", "user.name", "test").status, 0);
assert.equal(git("config", "user.email", "test@example.com").status, 0);
assert.equal(git("remote", "add", "origin", REMOTE).status, 0);
fs.writeFileSync(path.join(REPO, "src", "init.js"), "export const init = 1;\n");
assert.equal(git("add", "-A").status, 0);
assert.equal(git("commit", "-m", "init").status, 0);
assert.equal(git("push", "-u", "origin", "main").status, 0);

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

  // 2. 更新当前任务包状态描述：只改这一个包，待执行自动变执行中
  const progress = await toolkit.callTool("task_package_update", {
    task_id: TASK_ID,
    package_id: "p1",
    status_description: "已完成接口设计，正在修改模块A代码并做本地自测。",
  });
  assert.equal(progress.status, "执行中");
  assert.equal(progress.status_description, "已完成接口设计，正在修改模块A代码并做本地自测。");
  assert.equal(calls.packagePatches.length, 1);
  assert.equal(calls.packagePatches[0].id, "p1");
  assert.deepEqual(calls.packagePatches[0].body, {
    status_description: "已完成接口设计，正在修改模块A代码并做本地自测。",
    status: "执行中",
  });

  // 3. 提交任务包必须指定 package_id 和状态描述
  await assert.rejects(
    toolkit.callTool("task_submit", {
      task_id: TASK_ID,
      status_description: "缺少任务包",
    }),
    (err) => err.code === "INVALID_ARGUMENT",
  );

  // 4. 有代码改动：提交当前任务包，本地自动 commit + push，只改 p1，不上传任何文件产出
  fs.writeFileSync(path.join(REPO, "src", "a.js"), "export const a = 1;\n");
  const submitted = await toolkit.callTool("task_submit", {
    task_id: TASK_ID,
    package_id: "p1",
    status_description: "模块A完成：新增 a.js 并完成构建验证。",
  });
  assert.equal(submitted.status, "已完成");
  assert.equal(submitted.git.committed, true);
  assert.equal(submitted.git.pushed, true);
  assert.equal(submitted.git.branch, "main");
  assert.equal(submitted.completed, false);
  assert.equal(calls.statusPatches.length, 0, "默认不应把任务标记完成");
  assert.equal(calls.artifacts.length, 0, "不应再上传 diff/zip/CHANGES.md 等文件产出");
  assert.equal(calls.packagePatches.length, 2);
  assert.equal(calls.packagePatches[1].id, "p1");
  assert.deepEqual(calls.packagePatches[1].body, {
    status: "已完成",
    status_description: "模块A完成：新增 a.js 并完成构建验证。",
  });
  assert.ok(
    git("status", "--porcelain").stdout.trim() === "",
    "提交后工作区应干净（代码已提交）",
  );
  const remoteLog = spawnSync("git", ["--git-dir", REMOTE, "log", "--oneline", "-1", "main"], {
    encoding: "utf8",
  });
  assert.ok(remoteLog.stdout.includes(`task(${TASK_ID}): 模块A`), "提交应已推送到远端");

  // 5. complete=true 才尝试完成任务
  const completed = await toolkit.callTool("task_submit", {
    task_id: TASK_ID,
    package_id: "p1",
    status_description: "模块A最终确认完成。",
    complete: true,
  });
  assert.equal(completed.completed, true);
  assert.equal(calls.statusPatches.length, 1);
  assert.equal(calls.artifacts.length, 0);

  console.log("✓ task_pull / task_package_update / task_submit 冒烟测试通过：状态描述、单包更新、提交推送、完成开关");
} finally {
  server.close();
  fs.rmSync(TMP, { recursive: true, force: true });
}
