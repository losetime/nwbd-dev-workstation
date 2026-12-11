import fs from "node:fs";
import path from "node:path";

export class PlatformApi {
  constructor(platform, token) {
    this.platform = platform.replace(/\/+$/, "");
    this.token = token;
  }

  async request(pathname, { method = "GET", body, form, raw = false } = {}) {
    const headers = { Authorization: `Bearer ${this.token}` };
    let payload;
    if (form) {
      payload = form;
    } else if (body !== undefined) {
      headers["Content-Type"] = "application/json";
      payload = JSON.stringify(body);
    }
    const resp = await fetch(`${this.platform}${pathname}`, { method, headers, body: payload });
    if (raw) {
      if (!resp.ok) {
        const text = await resp.text();
        throw new Error(`HTTP ${resp.status} ${pathname}：${text.slice(0, 300)}`);
      }
      return resp;
    }
    let data = null;
    const text = await resp.text();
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

  async uploadArtifact(taskId, filePath) {
    const name = path.basename(filePath);
    const data = fs.readFileSync(filePath);
    const form = new FormData();
    form.append("file", new Blob([data]), name);
    return this.request(`/api/my/tasks/${taskId}/artifacts`, { method: "POST", form });
  }
}
