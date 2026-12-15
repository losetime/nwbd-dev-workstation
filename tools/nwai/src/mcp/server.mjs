import readline from "node:readline";

import {
  createToolkit,
  packageVersion,
  toolError,
  toolResult,
} from "./tools.mjs";

const SUPPORTED_PROTOCOLS = ["2025-06-18", "2025-03-26", "2024-11-05"];

const SERVER_INSTRUCTIONS = `nwbd 是诺维研发工作台的本地 MCP 服务。推荐使用顺序：
1. 首次使用：auth_start -> 用户在浏览器点「允许」-> auth_status 确认登录。
2. 平台未绑定代码仓库时，先 project_repo_bind 保存仓库地址（项目编号 + repo_url + 默认分支）；已绑定可跳过。
   平台仓库地址是事实来源，本地目录只是这台机器上的 clone，未 clone 会自动准备。
3. task_list 只看编码任务（TT18/TT19），按项目展示。未绑定代码仓库的任务会提示，且不展示任务包。
4. task_packages 查看任务包哪些已完成、哪些执行中、每个任务包最新状态描述与更新时间、当前该做哪个。
5. task_pull 自动准备本地工作区（必要时 clone），把任务包和 PROMPT.md 拉到 .nwbd/tasks/<taskId>/。
6. 由你（宿主 Agent）按 PROMPT.md 在本地工作区逐包实现代码；开始/推进任务包时用 task_package_update 更新当前任务包状态描述（覆盖旧内容，待执行会自动变为执行中）。
7. 代码改完必须在本地 git add/commit/push 到远端当前分支；完成后用 task_submit 指定 task_id、package_id 和 status_description 提交当前任务包，只把该任务包改为已完成，不再上传 diff/zip/CHANGES.md 等文件。默认不完成整个任务。
注意：任务执行由宿主 Agent 自己完成，MCP 不启动子 Agent；不要提交 .nwbd/ 目录。`;

function log(...args) {
  if (process.env.NWAI_DEBUG) process.stderr.write(`[nwbd-mcp] ${args.join(" ")}\n`);
}

function writeMessage(message) {
  try {
    process.stdout.write(`${JSON.stringify(message)}\n`);
  } catch (err) {
    log(`写 stdout 失败：${err.message}`);
  }
}

function respond(id, result) {
  if (id === undefined || id === null) return;
  writeMessage({ jsonrpc: "2.0", id, result });
}

function respondError(id, code, message, data) {
  const error = { code, message };
  if (data !== undefined) error.data = data;
  writeMessage({ jsonrpc: "2.0", id: id ?? null, error });
}

/** 解析启动参数：--platform <地址> / --platform=<地址> / --help / --version。 */
export function parseLaunchArgs(argv) {
  const options = { platform: "", help: false, version: false };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === "--help" || arg === "-h") {
      options.help = true;
    } else if (arg === "--version" || arg === "-v") {
      options.version = true;
    } else if (arg === "--platform") {
      options.platform = argv[i + 1] || "";
      i += 1;
    } else if (arg.startsWith("--platform=")) {
      options.platform = arg.slice("--platform=".length);
    }
  }
  return options;
}

function printHelp() {
  const text = `nwbd-mcp ${packageVersion()} - 诺维研发工作台本地 MCP Server（stdio）

用法：
  nwbd-mcp [--platform <平台地址>]

说明：
  - 使用 stdio 传输，由 MCP Agent 启动，不需要手动运行
  - --platform 可省略，此时读取 ~/.nwai/config.json 里的 platform
  - 首次使用在 Agent 里调用 auth_start 完成浏览器授权`;
  process.stderr.write(`${text}\n`);
}

/**
 * 启动 stdio MCP Server。JSON-RPC 消息按行分隔，stdout 只写协议消息，
 * 日志一律走 stderr，避免污染协议流。
 */
export function runServer({ platform = "", cwd = process.cwd() } = {}) {
  const toolkit = createToolkit({ platform, cwd });
  const version = packageVersion();

  function handleToolCall(id, params = {}) {
    const name = params.name;
    const args = params.arguments || {};
    toolkit
      .callTool(name, args)
      .then((value) => respond(id, toolResult(value)))
      .catch((err) => {
        log(`工具 ${name} 失败：${err.message}`);
        respond(id, toolError(err));
      });
  }

  function handleMessage(message) {
    if (!message || typeof message !== "object") {
      respondError(null, -32600, "Invalid Request");
      return;
    }
    const { id, method, params } = message;
    const isNotification = id === undefined || id === null;

    switch (method) {
      case "initialize": {
        const requested = params?.protocolVersion;
        const protocolVersion = SUPPORTED_PROTOCOLS.includes(requested)
          ? requested
          : SUPPORTED_PROTOCOLS[0];
        respond(id, {
          protocolVersion,
          capabilities: { tools: { listChanged: false } },
          serverInfo: { name: "nwbd", version },
          instructions: SERVER_INSTRUCTIONS,
        });
        return;
      }
      case "notifications/initialized":
      case "notifications/cancelled":
      case "notifications/roots/list_changed":
        return;
      case "ping":
        respond(id, {});
        return;
      case "tools/list":
        respond(id, { tools: toolkit.listTools() });
        return;
      case "tools/call":
        if (isNotification) return;
        handleToolCall(id, params);
        return;
      case "logging/setLevel":
        respond(id, {});
        return;
      default:
        if (isNotification) return;
        respondError(id, -32601, `Method not found: ${method}`);
    }
  }

  const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
  rl.on("line", (line) => {
    const text = line.trim();
    if (!text) return;
    let message;
    try {
      message = JSON.parse(text);
    } catch (err) {
      respondError(null, -32700, "Parse error", { message: err.message });
      return;
    }
    try {
      handleMessage(message);
    } catch (err) {
      log(`处理消息失败：${err.stack || err.message}`);
      respondError(message?.id ?? null, -32603, "Internal error", { message: err.message });
    }
  });

  rl.on("close", () => {
    process.exit(0);
  });

  process.on("uncaughtException", (err) => {
    process.stderr.write(`[nwbd-mcp] 未捕获异常：${err?.stack || err}\n`);
  });
  process.on("unhandledRejection", (err) => {
    process.stderr.write(`[nwbd-mcp] 未处理 Promise：${err?.stack || err}\n`);
  });
  process.stdout.on("error", (err) => {
    if (err.code === "EPIPE") process.exit(0);
  });

  log(`nwbd-mcp ${version} 已启动，platform=${platform || "(读取配置)"}`);
  return rl;
}

export function main(argv = process.argv.slice(2)) {
  const options = parseLaunchArgs(argv);
  if (options.help) {
    printHelp();
    return;
  }
  if (options.version) {
    process.stdout.write(`${packageVersion()}\n`);
    return;
  }
  runServer({ platform: options.platform });
}
