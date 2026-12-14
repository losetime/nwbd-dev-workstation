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
 * 启动浏览器授权（两阶段）：起一个只监听 127.0.0.1 的临时服务并立即返回授权地址，
 * 不阻塞等待用户在浏览器点「允许」。调用方通过 done 等待授权结果，或稍后用
 * 会话状态轮询（MCP 的 auth_start / auth_status 就是这种用法）。
 *
 * @returns {Promise<{url: string, done: Promise<any>, cancel: () => void}>}
 */
export async function startBrowserLogin(
  platform,
  { device, timeoutMs = 5 * 60 * 1000, onUrl, open = true } = {},
) {
  const { verifier, challenge } = createPkce();
  const state = randomState();
  let settled = false;
  let timer = null;
  let server = null;

  let resolveDone;
  let rejectDone;
  const done = new Promise((resolve, reject) => {
    resolveDone = resolve;
    rejectDone = reject;
  });
  // 调用方可能只关心 done 成功、由 cancel/超时主动收尾，避免未处理的 rejection。
  done.catch(() => {});

  const finish = (err, value) => {
    if (settled) return;
    settled = true;
    if (timer) clearTimeout(timer);
    if (server) server.close(() => {});
    if (err) rejectDone(err);
    else resolveDone(value);
  };

  const cancel = () => finish(new Error("授权已取消，请重新发起 auth_start"));

  const url = await new Promise((resolveReady, rejectReady) => {
    server = http.createServer(async (req, res) => {
      const reqUrl = new URL(req.url, "http://127.0.0.1");
      if (reqUrl.pathname !== "/callback") {
        res.writeHead(404).end();
        return;
      }
      const error = reqUrl.searchParams.get("error");
      const code = reqUrl.searchParams.get("code");
      const gotState = reqUrl.searchParams.get("state");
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

    server.on("error", (err) => {
      const wrapped = new Error(`无法启动本地回调服务：${err.message}`);
      finish(wrapped);
      rejectReady(wrapped);
    });

    server.listen(0, "127.0.0.1", () => {
      const port = server.address().port;
      const redirect = `http://127.0.0.1:${port}/callback`;
      const params = new URLSearchParams({
        state,
        code_challenge: challenge,
        redirect_uri: redirect,
        device: device || "",
      });
      const authUrl = `${platform}/nwai/authorize?${params.toString()}`;
      if (onUrl) onUrl(authUrl);
      if (open) openBrowser(authUrl);
      timer = setTimeout(
        () => finish(new Error("等待浏览器授权超时，请重新发起 auth_start")),
        timeoutMs,
      );
      resolveReady(authUrl);
    });
  });

  return { url, done, cancel };
}

/**
 * 浏览器自动回调登录：一次性等待授权完成。
 * 内部复用 startBrowserLogin，保留给现有 CLI 与旧调用方。
 */
export async function browserLogin(platform, options = {}) {
  const session = await startBrowserLogin(platform, options);
  return session.done;
}
