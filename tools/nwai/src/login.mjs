import crypto from "node:crypto";
import http from "node:http";
import { spawn } from "node:child_process";

import { exchangeToken } from "./api.mjs";

function base64url(buf) {
  return buf.toString("base64").replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
}

export function createPkce() {
  const verifier = base64url(crypto.randomBytes(32));
  const challenge = base64url(crypto.createHash("sha256").update(verifier).digest());
  return { verifier, challenge };
}

export function randomState() {
  return base64url(crypto.randomBytes(16));
}

export function openBrowser(url) {
  const platform = process.platform;
  let cmd;
  let args;
  if (platform === "win32") {
    // 不用 cmd start：URL 里的 & 会被 cmd 当命令分隔符，导致回调参数被截断。
    cmd = "rundll32.exe";
    args = ["url.dll,FileProtocolHandler", url];
  } else if (platform === "darwin") {
    cmd = "open";
    args = [url];
  } else {
    cmd = "xdg-open";
    args = [url];
  }
  const child = spawn(cmd, args, { stdio: "ignore", detached: true });
  child.on("error", () => {});
  child.unref();
}

const SUCCESS_PAGE = `<!doctype html><html><head><meta charset="utf-8"><title>nwai 授权成功</title>
<style>body{font-family:system-ui,-apple-system,"Segoe UI",sans-serif;background:#f6f5f2;color:#222;
display:flex;min-height:100vh;align-items:center;justify-content:center;margin:0}
.card{background:#fff;border:1px solid #e5e2dc;border-radius:12px;padding:28px 32px;max-width:420px;text-align:center}
h1{font-size:18px;margin:0 0 8px}p{font-size:13px;color:#666;margin:0}</style></head>
<body><div class="card"><h1>✓ 授权成功</h1><p>可以关闭这个页面，回到终端继续操作。</p></div></body></html>`;

const ERROR_PAGE = (message) => `<!doctype html><html><head><meta charset="utf-8"><title>nwai 授权失败</title>
<style>body{font-family:system-ui,-apple-system,"Segoe UI",sans-serif;background:#f6f5f2;color:#222;
display:flex;min-height:100vh;align-items:center;justify-content:center;margin:0}
.card{background:#fff;border:1px solid #e5e2dc;border-radius:12px;padding:28px 32px;max-width:420px;text-align:center}
h1{font-size:18px;margin:0 0 8px;color:#c0392b}p{font-size:13px;color:#666;margin:0}</style></head>
<body><div class="card"><h1>授权失败</h1><p>${message}</p></div></body></html>`;

/**
 * 浏览器自动回调登录：起一个只监听 127.0.0.1 的临时服务，打开平台授权页，
 * 用户点「允许」后浏览器回跳，拿到授权码并换设备 token。
 */
export function browserLogin(platform, { device, timeoutMs = 5 * 60 * 1000, onUrl } = {}) {
  return new Promise((resolve, reject) => {
    const { verifier, challenge } = createPkce();
    const state = randomState();
    let settled = false;
    let timer = null;

    const finish = (err, value) => {
      if (settled) return;
      settled = true;
      if (timer) clearTimeout(timer);
      server.close(() => {});
      if (err) reject(err);
      else resolve(value);
    };

    const server = http.createServer(async (req, res) => {
      const url = new URL(req.url, "http://127.0.0.1");
      if (url.pathname !== "/callback") {
        res.writeHead(404).end();
        return;
      }
      const error = url.searchParams.get("error");
      const code = url.searchParams.get("code");
      const gotState = url.searchParams.get("state");
      if (gotState !== state) {
        res.writeHead(400, { "Content-Type": "text/html; charset=utf-8" }).end(ERROR_PAGE("状态校验失败，请重新登录"));
        finish(new Error("state 校验失败"));
        return;
      }
      if (error || !code) {
        res.writeHead(400, { "Content-Type": "text/html; charset=utf-8" }).end(ERROR_PAGE("你在浏览器里拒绝了授权"));
        finish(new Error("授权被拒绝"));
        return;
      }
      try {
        const result = await exchangeToken(platform, {
          code,
          code_verifier: verifier,
          device,
        });
        res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" }).end(SUCCESS_PAGE);
        finish(null, result);
      } catch (err) {
        res.writeHead(500, { "Content-Type": "text/html; charset=utf-8" }).end(ERROR_PAGE("换取令牌失败，请回到终端重试"));
        finish(err);
      }
    });

    server.on("error", (err) => finish(new Error(`无法启动本地回调服务：${err.message}`)));

    server.listen(0, "127.0.0.1", () => {
      const port = server.address().port;
      const redirect = `http://127.0.0.1:${port}/callback`;
      const params = new URLSearchParams({
        state,
        code_challenge: challenge,
        redirect_uri: redirect,
        device: device || "",
      });
      const url = `${platform}/nwai/authorize?${params.toString()}`;
      if (onUrl) onUrl(url);
      openBrowser(url);
      timer = setTimeout(() => finish(new Error("等待浏览器授权超时，请重新执行 nwai login")), timeoutMs);
    });
  });
}
