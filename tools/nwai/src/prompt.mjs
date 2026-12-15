function joinList(value) {
  if (Array.isArray(value)) return value.filter(Boolean);
  return [];
}

function textOf(items) {
  if (!Array.isArray(items)) return "";
  return items
    .map((item) => {
      if (typeof item === "string") return item;
      return [item.title, item.content].filter(Boolean).join("：");
    })
    .filter(Boolean)
    .join("\n");
}

/** 把任务 + 任务包渲染成给 OpenCode 的提示词。 */
export function buildPrompt(task, packages) {
  const lines = [];
  lines.push(`# 开发任务：${task.name}`);
  lines.push("");
  lines.push(`- 项目：${task.project_name || task.project_id}`);
  lines.push(`- 阶段：${task.stage || "-"}`);
  lines.push(`- 任务类型：${task.task_type || "-"}（${task.task_type_code || "-"}）`);
  if (task.description) lines.push(`- 任务说明：${task.description}`);
  lines.push(`- 当前执行轮次：第 ${task.attempt || 1} 次`);
  lines.push("");
  lines.push("## 工作规则（必须遵守）");
  lines.push("");
  lines.push("1. 每次只处理一个任务包，按任务包顺序推进；只在当前工作目录内修改代码。");
  lines.push("2. 只修改当前任务包 `allow` 范围内的文件；`deny` 范围内的文件一律不动。");
  lines.push("3. 不升级依赖版本，不改公共基础库，不改数据库迁移（除非任务包明确允许）。");
  lines.push("4. 每个任务包完成后必须执行任务包里的构建/测试命令，并确保通过。");
  lines.push("5. 代码改完必须在本机仓库执行 `git add`、`git commit`、`git push`，把改动提交并推送到远端当前分支；不要提交 `.nwbd/` 目录。");
  lines.push("6. 不要写 `CHANGES.md`，不要生成或上传 diff、zip、日志等产出文件。开始/推进任务包时通过 MCP 更新当前任务包的状态描述（覆盖旧内容，状态会变为执行中），完成后通过 MCP 提交当前任务包（只把该任务包置为已完成）。");
  lines.push("7. 信息不足时不要臆造，在状态描述里写明缺少什么或当前阻塞点。");
  lines.push("");

  packages.forEach((pkg, index) => {
    lines.push(`## 模块 ${index + 1}：${pkg.module_name}`);
    lines.push("");
    if (pkg.module_path) lines.push(`- 模块路径：\`${pkg.module_path}\``);
    lines.push(`- 状态：${pkg.status}`);
    if (pkg.status_description) lines.push(`- 最新状态描述：${pkg.status_description}`);
    lines.push("");

    const allow = joinList(pkg.scope?.allow);
    const deny = joinList(pkg.scope?.deny);
    if (allow.length || deny.length) {
      lines.push("### 改动范围");
      lines.push("");
      allow.forEach((v) => lines.push(`- 允许：\`${v}\``));
      deny.forEach((v) => lines.push(`- 禁止：\`${v}\``));
      lines.push("");
    }

    const requirementText = textOf(pkg.requirements);
    if (requirementText) {
      lines.push("### 需求摘录");
      lines.push("");
      lines.push(requirementText);
      lines.push("");
    }

    const designText = textOf(pkg.design);
    if (designText) {
      lines.push("### 设计摘录");
      lines.push("");
      lines.push(designText);
      lines.push("");
    }

    const stack = pkg.stack || {};
    if (stack.language || stack.framework || stack.build || stack.test) {
      lines.push("### 技术栈与命令");
      lines.push("");
      if (stack.language) lines.push(`- 语言：${stack.language}`);
      if (stack.framework) lines.push(`- 框架：${stack.framework}`);
      if (stack.build) lines.push(`- 构建：\`${stack.build}\``);
      if (stack.test) lines.push(`- 测试：\`${stack.test}\``);
      lines.push("");
    }

    const steps = Array.isArray(pkg.steps) ? pkg.steps : [];
    if (steps.length) {
      lines.push("### 执行步骤");
      lines.push("");
      steps.forEach((step, i) => lines.push(`${i + 1}. ${step.text}`));
      lines.push("");
    }

    const acceptance = Array.isArray(pkg.acceptance) ? pkg.acceptance : [];
    if (acceptance.length) {
      lines.push("### 验收标准（必须逐条满足）");
      lines.push("");
      acceptance.forEach((item) => lines.push(`- [ ] ${item.text || item}`));
      lines.push("");
    }
  });

  lines.push("## 任务包处理流程");
  lines.push("");
  lines.push("1. 先确认当前要做的任务包（按 seq 顺序，优先执行中的，否则第一个待执行的）。");
  lines.push("2. 开始或推进时通过 MCP 更新该任务包状态描述，说明当前整体进展。");
  lines.push("3. 修改代码并完成构建/测试；确保改动在任务包 allow 范围内。");
  lines.push("4. 在本地仓库执行 `git add`、`git commit`、`git push` 到远端当前分支。");
  lines.push("5. 完成后通过 MCP 提交当前任务包，并写入完成时的状态描述；只更新这个任务包，再继续下一个。");
  lines.push("");
  lines.push("不要上传文件产出。现在开始实现。");
  return lines.join("\n");
}
