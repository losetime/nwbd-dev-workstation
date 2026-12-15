// MCP stdio 冒烟测试：不需要第三方 SDK，也不访问平台接口。
// 覆盖 initialize / tools/list / tools/call(doctor) 三条主链路。
import assert from "node:assert/strict";
import path from "node:path";
import readline from "node:readline";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const ENTRY = path.join(ROOT, "bin", "nwbd-mcp.mjs");
const EXPECTED_TOOLS = [
  "auth_start",
  "auth_status",
  "project_list",
  "project_repo_bind",
  "project_bind",
  "task_list",
  "task_packages",
  "task_get",
  "task_pull",
  "task_package_update",
  "task_submit",
  "task_status",
  "doctor",
];

const child = spawn(process.execPath, [ENTRY], { stdio: ["pipe", "pipe", "pipe"] });
const rl = readline.createInterface({ input: child.stdout, crlfDelay: Infinity });

let nextId = 1;
const pending = new Map();
const stderr = [];

child.stderr.on("data", (chunk) => stderr.push(chunk.toString()));
rl.on("line", (line) => {
  const message = JSON.parse(line);
  if (message.id !== undefined && pending.has(message.id)) {
    const { resolve, reject } = pending.get(message.id);
    pending.delete(message.id);
    if (message.error) reject(new Error(`${message.error.code}: ${message.error.message}`));
    else resolve(message.result);
  }
});

function request(method, params, timeoutMs = 10000) {
  const id = nextId++;
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      pending.delete(id);
      reject(new Error(`请求超时：${method}`));
    }, timeoutMs);
    pending.set(id, {
      resolve: (value) => {
        clearTimeout(timer);
        resolve(value);
      },
      reject: (err) => {
        clearTimeout(timer);
        reject(err);
      },
    });
    child.stdin.write(`${JSON.stringify({ jsonrpc: "2.0", id, method, params })}\n`);
  });
}

function notify(method, params = {}) {
  child.stdin.write(`${JSON.stringify({ jsonrpc: "2.0", method, params })}\n`);
}

async function main() {
  const init = await request("initialize", {
    protocolVersion: "2024-11-05",
    capabilities: {},
    clientInfo: { name: "nwbd-smoke", version: "0.0.0" },
  });
  assert.equal(init.serverInfo.name, "nwbd");
  assert.ok(init.capabilities?.tools, "initialize 应声明 tools 能力");
  notify("notifications/initialized");

  const list = await request("tools/list", {});
  const names = list.tools.map((tool) => tool.name);
  for (const name of EXPECTED_TOOLS) {
    assert.ok(names.includes(name), `缺少工具：${name}`);
  }

  const doctor = await request("tools/call", { name: "doctor", arguments: {} });
  assert.ok(!doctor.isError, "doctor 不应返回 isError");
  const body = JSON.parse(doctor.content[0].text);
  assert.ok(body.node.startsWith("v"), "doctor 应返回 Node 版本");
  assert.ok(body.config_file.includes(".nwai"), "doctor 应返回配置路径");

  const bad = await request("tools/call", { name: "task_get", arguments: {} });
  assert.equal(bad.isError, true, "缺少 task_id 时应返回 isError");
  assert.equal(JSON.parse(bad.content[0].text).code, "INVALID_ARGUMENT");

  const badPackages = await request("tools/call", { name: "task_packages", arguments: {} });
  assert.equal(badPackages.isError, true, "task_packages 缺少 task_id 时应返回 isError");
  assert.equal(JSON.parse(badPackages.content[0].text).code, "INVALID_ARGUMENT");

  console.log(`✓ MCP 冒烟测试通过：${EXPECTED_TOOLS.length} 个工具，initialize/tools/call 正常`);
}

main()
  .catch((err) => {
    console.error(`✗ MCP 冒烟测试失败：${err.message}`);
    if (stderr.length) console.error(stderr.join(""));
    process.exitCode = 1;
  })
  .finally(() => {
    child.stdin.end();
    setTimeout(() => child.kill(), 100).unref();
  });
