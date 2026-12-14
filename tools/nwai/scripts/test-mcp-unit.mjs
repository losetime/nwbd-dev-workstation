// MCP 纯函数单测：仓库名解析、地址比较、工作区路径、当前任务包选择与展示文案。
// 运行：node --test ./scripts/test-mcp-unit.mjs
import assert from "node:assert/strict";
import path from "node:path";
import test from "node:test";

import {
  buildPackageSummaryText,
  packageAction,
  selectCurrentPackage,
  taskListDisplay,
} from "../src/mcp/tools.mjs";
import {
  repoNameFromUrl,
  repoUrlKey,
  workspacePathFor,
} from "../src/mcp/workspace.mjs";

test("仓库名解析支持 scp / https / ssh", () => {
  const cases = new Map([
    ["git@git.nwbd.net:course/exam.git", "exam"],
    ["https://git.nwbd.net/course/exam.git", "exam"],
    ["ssh://git@git.nwbd.net/course/exam.git", "exam"],
    ["git@git.nwbd.net:course/exam.git/", "exam"],
    ["https://git.nwbd.net/group/sub/repo", "repo"],
  ]);
  for (const [url, want] of cases) {
    assert.equal(repoNameFromUrl(url), want, url);
  }
});

test("仓库名清洗掉路径穿越字符", () => {
  assert.equal(repoNameFromUrl("git@host:group/../../evil.git"), "evil");
  assert.equal(repoNameFromUrl(""), "repo");
  const name = repoNameFromUrl("git@host:group/坏 名字.git");
  assert.ok(!name.includes("/") && !name.includes(" "), name);
});

test("同一仓库不同协议归一化后相等", () => {
  const key = repoUrlKey("git@git.nwbd.net:course/exam.git");
  assert.equal(key, repoUrlKey("https://git.nwbd.net/course/exam.git"));
  assert.equal(key, repoUrlKey("ssh://git@git.nwbd.net/course/exam.git"));
  assert.equal(key, repoUrlKey("https://git.nwbd.net/course/exam/"));
  assert.notEqual(key, repoUrlKey("git@git.nwbd.net:course/another.git"));
});

test("工作区目录规则为 <root>/<项目编号>/<仓库名>", () => {
  const root = path.resolve("C:/tmp/workspaces");
  const target = workspacePathFor(root, "26HT112", "git@git.nwbd.net:course/exam.git");
  assert.equal(target, path.join(root, "26HT112", "exam"));
});

test("当前任务包优先级：执行中 > 待复核 > 待执行", () => {
  const items = [
    { id: "1", seq: 1, module_name: "用户管理", status: "待执行" },
    { id: "2", seq: 2, module_name: "考核管理", status: "待复核" },
    { id: "3", seq: 3, module_name: "成绩统计", status: "执行中" },
    { id: "4", seq: 4, module_name: "报表", status: "已通过" },
  ];
  assert.equal(selectCurrentPackage(items)?.id, "3");

  const noExecuting = items.map((item) => (item.id === "3" ? { ...item, status: "已通过" } : item));
  assert.equal(selectCurrentPackage(noExecuting)?.id, "2");

  const allPending = items.map((item) => ({ ...item, status: "待执行" }));
  assert.equal(selectCurrentPackage(allPending)?.id, "1");

  const allPassed = items.map((item) => ({ ...item, status: "已通过" }));
  assert.equal(selectCurrentPackage(allPassed), null);
  assert.equal(selectCurrentPackage([]), null);
});

test("任务包摘要标记当前项", () => {
  const items = [
    { id: "1", seq: 1, module_name: "用户管理", status: "已通过" },
    { id: "2", seq: 2, module_name: "考核管理", status: "执行中" },
    { id: "3", seq: 3, module_name: "成绩统计", status: "待执行" },
  ];
  const text = buildPackageSummaryText(items);
  const lines = text.split("\n");
  assert.equal(lines.length, 3);
  assert.ok(lines[0].startsWith("✓ 1. 用户管理"));
  assert.ok(lines[1].includes("执行中") && lines[1].includes("← 当前"));
  assert.ok(lines[2].startsWith("○ 3. 成绩统计"));
});

test("未绑定仓库的显示文案不展示任务包", () => {
  const text = taskListDisplay({
    projectCode: "26HT112",
    projectName: "课程考核管理系统",
    taskTypeName: "编码",
    status: "未开始",
    repoConfigured: false,
  });
  assert.equal(text, "26HT112 课程考核管理系统 — 编码 — 未开始 — 未绑定代码仓库");
  assert.ok(!text.includes("通过"));
});

test("已绑定仓库的显示文案包含进度与当前模块", () => {
  const text = taskListDisplay({
    projectCode: "26HT112",
    projectName: "课程考核管理系统",
    taskTypeName: "编码",
    status: "未开始",
    repoConfigured: true,
    total: 8,
    passed: 0,
    current: { seq: 1, module_name: "用户管理", status: "待执行" },
  });
  assert.equal(
    text,
    "26HT112 课程考核管理系统 — 编码 — 未开始 — 0/8 通过 — 当前：1. 用户管理（待执行）",
  );
});

test("任务包动作按状态给出", () => {
  assert.equal(packageAction("已通过", false), "无需处理");
  assert.equal(packageAction("待复核", false), "等待复核");
  assert.equal(packageAction("执行中", true), "继续执行");
  assert.equal(packageAction("待执行", true), "开始执行");
  assert.equal(packageAction("待执行", false), "待执行");
});
