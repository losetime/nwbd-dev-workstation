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
