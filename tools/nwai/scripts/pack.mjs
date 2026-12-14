// 打包 Windows 安装包：生成 dist/nwai-windows.zip
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const STAGE = path.join(ROOT, "dist", "stage");
const OUT = path.join(ROOT, "dist", "nwai-windows.zip");

fs.rmSync(path.join(ROOT, "dist"), { recursive: true, force: true });
fs.mkdirSync(STAGE, { recursive: true });

for (const item of ["package.json", "bin", "src", "README.md"]) {
  const from = path.join(ROOT, item);
  if (!fs.existsSync(from)) continue;
  fs.cpSync(from, path.join(STAGE, item), { recursive: true });
}

// bin/src 是整目录复制，新增的 bin/nwbd-mcp.mjs、src/mcp/ 会自动进包；
// 这里显式校验，避免以后调整打包清单时把 MCP 入口漏掉。
for (const required of [
  path.join("bin", "nwai.mjs"),
  path.join("bin", "nwbd-mcp.mjs"),
  path.join("src", "mcp", "server.mjs"),
  path.join("src", "mcp", "tools.mjs"),
  path.join("src", "mcp", "workspace.mjs"),
]) {
  if (!fs.existsSync(path.join(STAGE, required))) {
    throw new Error(`安装包缺少文件：${required}`);
  }
}

if (process.platform === "win32") {
  execFileSync(
    "powershell",
    ["-NoProfile", "-Command", `Compress-Archive -Path '${STAGE}\\*' -DestinationPath '${OUT}' -Force`],
    { stdio: "inherit" },
  );
} else {
  execFileSync("zip", ["-qr", OUT, "."], { cwd: STAGE, stdio: "inherit" });
}

fs.rmSync(STAGE, { recursive: true, force: true });
console.log(`✓ ${OUT}`);
