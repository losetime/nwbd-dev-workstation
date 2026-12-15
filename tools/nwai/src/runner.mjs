import { spawn } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

function quoteArg(value) {
  const text = String(value);
  if (!/[\s"&|<>^]/.test(text)) return text;
  return `"${text.replace(/"/g, '\\"')}"`;
}

/**
 * 调 opencode run 执行任务。
 * @param {{cwd: string, command: string, promptFile: string, logFile: string, model?: string, shared?: boolean}} opts
 * @returns {Promise<number>} 退出码
 */
export function runOpencode(opts) {
  const args = ["run", "--auto", "--file", opts.promptFile];
  if (opts.model) args.push("--model", opts.model);
  args.push("每次只处理一个任务包，完成后按规则提交并推送代码，并更新任务包状态描述。");
  if (!opts.shared) args.unshift("--standalone");

  return new Promise((resolve, reject) => {
    fs.mkdirSync(path.dirname(opts.logFile), { recursive: true });
    const log = fs.createWriteStream(opts.logFile, { flags: "a" });
    log.write(`\n=== ${new Date().toISOString()} opencode ${args.join(" ")} ===\n`);

    const command = opts.command || "opencode";
    let child;
    if (process.platform === "win32") {
      const commandLine = [quoteArg(command), ...args.map(quoteArg)].join(" ");
      child = spawn(commandLine, { cwd: opts.cwd, shell: true, env: { ...process.env } });
    } else {
      child = spawn(command, args, { cwd: opts.cwd, env: { ...process.env } });
    }

    child.stdout.on("data", (chunk) => {
      process.stdout.write(chunk);
      log.write(chunk);
    });
    child.stderr.on("data", (chunk) => {
      process.stderr.write(chunk);
      log.write(chunk);
    });
    child.on("error", (err) => {
      log.write(`\n[error] ${err.message}\n`);
      log.end();
      reject(new Error(`无法启动 opencode：${err.message}`));
    });
    child.on("close", (code) => {
      log.write(`\n=== exit=${code} ===\n`);
      log.end();
      resolve(code ?? 1);
    });
  });
}
