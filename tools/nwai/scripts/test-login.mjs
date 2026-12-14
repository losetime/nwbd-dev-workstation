// 两阶段浏览器授权冒烟测试：用本地假平台验证 URL、回调、state 校验与取消。
import assert from "node:assert/strict";
import http from "node:http";

import { startBrowserLogin } from "../src/login.mjs";

const server = http.createServer((req, res) => {
  if (req.method === "POST" && req.url === "/api/nwai/token") {
    let body = "";
    req.on("data", (chunk) => {
      body += chunk;
    });
    req.on("end", () => {
      const payload = JSON.parse(body || "{}");
      if (!payload.code || !payload.code_verifier) {
        res.writeHead(400, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ code: "INVALID_REQUEST", message: "缺少参数" }));
        return;
      }
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ code: "OK", data: { token: "demo-token", user: { name: "测试用户" } } }));
    });
    return;
  }
  res.writeHead(404).end();
});

await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
const platform = `http://127.0.0.1:${server.address().port}`;

try {
  // 1. 正常回调：URL 里带 state / challenge / redirect_uri，换到 token
  const session = await startBrowserLogin(platform, { device: "unit-test", open: false });
  assert.ok(session.url.startsWith(`${platform}/nwai/authorize?`), "授权地址应以平台前缀开头");
  const url = new URL(session.url);
  assert.ok(url.searchParams.get("code_challenge"), "缺少 code_challenge");
  const state = url.searchParams.get("state");
  const redirect = url.searchParams.get("redirect_uri");
  assert.ok(state && redirect, "缺少 state / redirect_uri");

  const callback = await fetch(`${redirect}?code=demo&state=${encodeURIComponent(state)}`);
  assert.equal(callback.status, 200);
  const result = await session.done;
  assert.equal(result.token, "demo-token");
  assert.equal(result.user.name, "测试用户");

  // 2. state 不匹配：必须拒绝
  const bad = await startBrowserLogin(platform, { open: false });
  const badUrl = new URL(bad.url);
  const badRedirect = badUrl.searchParams.get("redirect_uri");
  const badCallback = await fetch(`${badRedirect}?code=demo&state=wrong-state`);
  assert.equal(badCallback.status, 400);
  await assert.rejects(bad.done, /state 校验失败/);

  // 3. 主动取消：done 立刻结束，不残留回调服务
  const canceled = await startBrowserLogin(platform, { open: false });
  canceled.cancel();
  await assert.rejects(canceled.done, /授权已取消/);

  console.log("✓ 两阶段授权冒烟测试通过：URL / 回调 / state 校验 / 取消");
} finally {
  server.close();
}
