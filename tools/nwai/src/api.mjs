import fs from "node:fs";
import path from "node:path";

export class PlatformApi {
  constructor(platform, token) {
    this.platform = String(platform || "").replace(/\/+$/, "");
    this.token = token || "";
  }

  async request(pathname, { method = "GET", body, form, auth = true } = {}) {
    const headers = {};
    if (auth && this.token) headers.Authorization = `Bearer ${this.token}`;
    let payload;
    if (form) {
      payload = form;
    } else if (body !== undefined) {
      headers["Content-Type"] = "application/json";
      payload = JSON.stringify(body);
    }
    const resp = await fetch(`${this.platform}${pathname}`, { method, headers, body: payload });
    const text = await resp.text();
    let data = null;
    try {
      data = text ? JSON.parse(text) : null;
    } catch {
      throw new Error(`响应不是 JSON（${resp.status}）：${text.slice(0, 200)}`);
    }
    if (!resp.ok || (data && data.code && data.code !== "OK")) {
      const message = data?.message || `HTTP ${resp.status}`;
      const err = new Error(message);
      err.code = data?.code;
      err.status = resp.status;
      throw err;
    }
    return data?.data;
  }

  me() {
    return this.request("/api/auth/me");
  }

  listProjects(keyword) {
    const q = keyword ? `?keyword=${encodeURIComponent(keyword)}` : "";
    return this.request(`/api/projects${q}`);
  }

  /** 保存项目代码仓库（项目经理/部门经理）。 */
  updateProjectRepo(projectId, payload) {
    return this.request(`/api/projects/${projectId}/repo`, { method: "PATCH", body: payload });
  }

  /** ????????????????????? */
  updateMyTaskRepo(taskId, payload) {
    return this.request(`/api/my/tasks/${taskId}/repo`, { method: "PATCH", body: payload });
  }

  listMyTasks() {
    return this.request("/api/my/tasks");
  }

  getTask(taskId) {
    return this.request(`/api/my/tasks/${taskId}`);
  }

  exportPackages(taskId) {
    return this.request(`/api/my/tasks/${taskId}/packages/export`);
  }

  startTask(taskId) {
    return this.request(`/api/my/tasks/${taskId}/start`, { method: "POST", body: {} });
  }

  updateTaskStatus(taskId, status) {
    return this.request(`/api/my/tasks/${taskId}/status`, { method: "PATCH", body: { status } });
  }

  updatePackage(taskId, packageId, patch) {
    return this.request(`/api/my/tasks/${taskId}/packages/${packageId}`, {
      method: "PATCH",
      body: patch,
    });
  }

  modelConfig() {
    return this.request("/api/nwai/model");
  }

  version() {
    return this.request("/api/nwai/version", { auth: false });
  }

  async uploadArtifact(taskId, filePath) {
    const name = path.basename(filePath);
    const data = fs.readFileSync(filePath);
    const form = new FormData();
    form.append("file", new Blob([data]), name);
    return this.request(`/api/my/tasks/${taskId}/artifacts`, { method: "POST", form });
  }
}

/** 用授权码 + verifier 换设备 token（无需登录态）。 */
export async function exchangeToken(platform, payload) {
  const client = new PlatformApi(platform, "");
  return client.request("/api/nwai/token", { method: "POST", body: payload, auth: false });
}
