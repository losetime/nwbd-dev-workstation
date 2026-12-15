package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"nwbd-dev-workstation/internal/model"
	"nwbd-dev-workstation/internal/store"
	"nwbd-dev-workstation/internal/taskpackage"
)

// taskPackageTypes 支持开发任务包的任务类型。
var taskPackageTypes = map[string]bool{
	"TT18": true, // 编码
	"TT19": true, // 自测试
}

func supportsTaskPackage(code string) bool {
	return taskPackageTypes[strings.TrimSpace(code)]
}

// packageTask 取任务并校验任务类型支持任务包。
func (a *API) packageTask(w http.ResponseWriter, r *http.Request) (*store.Person, *store.BoardTask, bool) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return nil, nil, false
	}
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil || task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return nil, nil, false
	}
	if !supportsTaskPackage(task.TaskTypeCode) {
		writeError(w, http.StatusUnprocessableEntity, "PACKAGE_NOT_SUPPORTED",
			"只有编码、自测试任务支持开发任务包", nil)
		return nil, nil, false
	}
	canView, err := a.canViewTask(r, user, task)
	if err != nil || !canView {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只能查看自己任务的任务包", nil)
		return nil, nil, false
	}
	return user, task, true
}

// canEditPackages 任务负责人、项目经理或管理员可以编辑任务包。
func (a *API) canEditPackages(ctx context.Context, user *store.Person, task *store.BoardTask) bool {
	if isBoss(user) || task.OwnerID == user.ID {
		return true
	}
	manager, err := a.store.IsProjectManager(ctx, task.ProjectID, user.ID)
	return err == nil && manager
}

func taskPackagesView(items []store.TaskPackage) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, taskPackageView(&items[i]))
	}
	return out
}

func taskPackageView(p *store.TaskPackage) map[string]any {
	return map[string]any{
		"id":                 p.ID,
		"task_id":            p.TaskID,
		"seq":                p.Seq,
		"module_name":        p.ModuleName,
		"module_path":        p.ModulePath,
		"scope":              json.RawMessage(p.Scope),
		"requirements":       json.RawMessage(p.Requirements),
		"design":             json.RawMessage(p.Design),
		"stack":              json.RawMessage(p.Stack),
		"steps":              json.RawMessage(p.Steps),
		"acceptance":         json.RawMessage(p.Acceptance),
		"status":             p.Status,
		"status_description": p.StatusDescription,
		"status_updated_at":  p.StatusUpdatedAt,
		"created_by":         p.CreatedBy,
		"created_by_name":    p.CreatedByName,
		"created_at":         p.CreatedAt,
		"updated_at":         p.UpdatedAt,
	}
}

// GET /api/my/tasks/{id}/packages
func (a *API) listTaskPackages(w http.ResponseWriter, r *http.Request) {
	_, task, ok := a.packageTask(w, r)
	if !ok {
		return
	}
	items, err := a.store.ListTaskPackages(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "读取开发任务包失败", err)
		return
	}
	total, completed, _ := a.store.TaskPackageStats(r.Context(), task.ID)
	writeOK(w, map[string]any{
		"items":     taskPackagesView(items),
		"total":     total,
		"completed": completed,
	})
}

// createPackagePayload 手动新增任务包。
type createPackagePayload struct {
	ModuleName   string          `json:"module_name"`
	ModulePath   string          `json:"module_path"`
	Scope        json.RawMessage `json:"scope"`
	Requirements json.RawMessage `json:"requirements"`
	Design       json.RawMessage `json:"design"`
	Stack        json.RawMessage `json:"stack"`
	Steps        json.RawMessage `json:"steps"`
	Acceptance   json.RawMessage `json:"acceptance"`
}

// POST /api/my/tasks/{id}/packages
func (a *API) createTaskPackage(w http.ResponseWriter, r *http.Request) {
	user, task, ok := a.packageTask(w, r)
	if !ok {
		return
	}
	if rejectIfVoided(w, task.Status) {
		return
	}
	if !a.canEditPackages(r.Context(), user, task) {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有任务负责人或项目经理可以维护任务包", nil)
		return
	}
	var payload createPackagePayload
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "请求体不合法", nil)
		return
	}
	name := strings.TrimSpace(payload.ModuleName)
	if name == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_MODULE", "模块名不能为空", nil)
		return
	}
	seq, err := a.store.NextTaskPackageSeq(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "生成排序号失败", err)
		return
	}
	pkg, err := a.store.CreateTaskPackage(r.Context(), store.TaskPackageInput{
		TaskID: task.ID, Seq: seq, ModuleName: name,
		ModulePath:   strings.TrimSpace(payload.ModulePath),
		Scope:        payload.Scope,
		Requirements: payload.Requirements,
		Design:       payload.Design,
		Stack:        payload.Stack,
		Steps:        payload.Steps,
		Acceptance:   payload.Acceptance,
		Status:       "待执行",
		CreatedBy:    user.ID,
	})
	if err != nil {
		a.fail(w, "新增开发任务包失败", err)
		return
	}
	_ = a.store.AddTaskEvent(r.Context(), task.ID, "package",
		"新增开发任务包："+name, user.ID, user.Name, "info", task.AttemptCount)
	writeOK(w, taskPackageView(pkg))
}

// PATCH /api/my/tasks/{id}/packages/{pid}
func (a *API) updateTaskPackage(w http.ResponseWriter, r *http.Request) {
	user, task, ok := a.packageTask(w, r)
	if !ok {
		return
	}
	if rejectIfVoided(w, task.Status) {
		return
	}
	if !a.canEditPackages(r.Context(), user, task) {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有任务负责人或项目经理可以维护任务包", nil)
		return
	}
	var payload struct {
		ModuleName        *string         `json:"module_name"`
		ModulePath        *string         `json:"module_path"`
		Scope             json.RawMessage `json:"scope"`
		Requirements      json.RawMessage `json:"requirements"`
		Design            json.RawMessage `json:"design"`
		Stack             json.RawMessage `json:"stack"`
		Steps             json.RawMessage `json:"steps"`
		Acceptance        json.RawMessage `json:"acceptance"`
		Status            *string         `json:"status"`
		StatusDescription *string         `json:"status_description"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "请求体不合法", nil)
		return
	}
	patch := store.TaskPackagePatch{
		ModulePath: payload.ModulePath,
		Scope:      payload.Scope, Requirements: payload.Requirements, Design: payload.Design,
		Stack: payload.Stack, Steps: payload.Steps, Acceptance: payload.Acceptance,
	}
	if payload.ModuleName != nil {
		name := strings.TrimSpace(*payload.ModuleName)
		if name == "" {
			writeError(w, http.StatusUnprocessableEntity, "INVALID_MODULE", "模块名不能为空", nil)
			return
		}
		patch.ModuleName = &name
	}
	if payload.Status != nil {
		status := strings.TrimSpace(*payload.Status)
		if !containsString(store.TaskPackageStatuses, status) {
			writeError(w, http.StatusUnprocessableEntity, "INVALID_STATUS", "任务包状态不合法", nil)
			return
		}
		patch.Status = &status
	}
	if payload.StatusDescription != nil {
		description := strings.TrimSpace(*payload.StatusDescription)
		if description == "" {
			writeError(w, http.StatusUnprocessableEntity, "INVALID_DESCRIPTION", "状态描述不能为空", nil)
			return
		}
		if len([]rune(description)) > 2000 {
			writeError(w, http.StatusUnprocessableEntity, "INVALID_DESCRIPTION", "状态描述不能超过 2000 字", nil)
			return
		}
		patch.StatusDescription = &description
	}
	pkg, err := a.store.UpdateTaskPackage(r.Context(), task.ID, r.PathValue("pid"), patch)
	if err != nil {
		a.fail(w, "更新开发任务包失败", err)
		return
	}
	if pkg == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务包不存在", nil)
		return
	}
	if payload.Status != nil {
		_ = a.store.AddTaskEvent(r.Context(), task.ID, "package",
			fmt.Sprintf("任务包「%s」状态改为 %s", pkg.ModuleName, pkg.Status),
			user.ID, user.Name, "info", task.AttemptCount)
	}
	writeOK(w, taskPackageView(pkg))
}

// DELETE /api/my/tasks/{id}/packages/{pid}
func (a *API) deleteTaskPackage(w http.ResponseWriter, r *http.Request) {
	user, task, ok := a.packageTask(w, r)
	if !ok {
		return
	}
	if rejectIfVoided(w, task.Status) {
		return
	}
	if !a.canEditPackages(r.Context(), user, task) {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有任务负责人或项目经理可以维护任务包", nil)
		return
	}
	if err := a.store.DeleteTaskPackage(r.Context(), task.ID, r.PathValue("pid")); err != nil {
		a.fail(w, "删除开发任务包失败", err)
		return
	}
	writeOK(w, map[string]bool{"ok": true})
}

// GET /api/my/tasks/{id}/packages/export 一次导出任务全部任务包（给本地 devagent）。
func (a *API) exportTaskPackages(w http.ResponseWriter, r *http.Request) {
	_, task, ok := a.packageTask(w, r)
	if !ok {
		return
	}
	items, err := a.store.ListTaskPackages(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "读取开发任务包失败", err)
		return
	}
	total, completed, _ := a.store.TaskPackageStats(r.Context(), task.ID)
	writeOK(w, map[string]any{
		"task": map[string]any{
			"id": task.ID, "name": task.Name, "project_id": task.ProjectID,
			"project_name": task.ProjectName, "stage": task.Stage,
			"owner_id": task.OwnerID, "owner": task.OwnerName,
			"task_type": task.TaskType, "task_type_code": task.TaskTypeCode,
			"attempt": task.AttemptCount, "status": task.Status,
			"description": task.Description,
		},
		"items":     taskPackagesView(items),
		"total":     total,
		"completed": completed,
	})
}

// GET /api/my/tasks/{id}/packages/{pid}/export
func (a *API) exportTaskPackage(w http.ResponseWriter, r *http.Request) {
	_, task, ok := a.packageTask(w, r)
	if !ok {
		return
	}
	pkg, err := a.store.GetTaskPackage(r.Context(), task.ID, r.PathValue("pid"))
	if err != nil {
		a.fail(w, "读取开发任务包失败", err)
		return
	}
	if pkg == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务包不存在", nil)
		return
	}
	if r.URL.Query().Get("format") == "json" {
		writeOK(w, map[string]any{
			"task": map[string]any{
				"id": task.ID, "name": task.Name, "project_id": task.ProjectID,
				"stage": task.Stage, "owner": task.OwnerName, "attempt": task.AttemptCount,
			},
			"package": taskPackageView(pkg),
		})
		return
	}

	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename=\"%s.md\"", urlSafeFilename(pkg.ModuleName)))
	_, _ = w.Write([]byte(packageMarkdown(task, pkg)))
}

// packageMarkdown 把任务包渲染成可读的 Markdown（人工执行或本地 Agent 参考）。
func packageMarkdown(task *store.BoardTask, pkg *store.TaskPackage) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 开发任务包：%s\n\n", pkg.ModuleName)
	fmt.Fprintf(&b, "- 项目：%s\n- 阶段：%s\n- 任务：%s\n- 负责人：%s\n- 状态：%s\n",
		task.ProjectName, task.Stage, task.Name, task.OwnerName, pkg.Status)
	if pkg.StatusDescription != "" {
		fmt.Fprintf(&b, "- 状态描述：%s\n", pkg.StatusDescription)
		fmt.Fprintf(&b, "- 状态更新时间：%s\n", pkg.StatusUpdatedAt.Format("2006-01-02 15:04:05"))
	}
	b.WriteString("\n")
	if pkg.ModulePath != "" {
		fmt.Fprintf(&b, "- 模块路径：`%s`\n\n", pkg.ModulePath)
	}

	var scope struct {
		Allow []string `json:"allow"`
		Deny  []string `json:"deny"`
	}
	_ = json.Unmarshal(pkg.Scope, &scope)
	if len(scope.Allow) > 0 || len(scope.Deny) > 0 {
		b.WriteString("## 改动范围\n\n")
		for _, v := range scope.Allow {
			fmt.Fprintf(&b, "- 允许：`%s`\n", v)
		}
		for _, v := range scope.Deny {
			fmt.Fprintf(&b, "- 禁止：`%s`\n", v)
		}
		b.WriteString("\n")
	}

	writeTextList(&b, "需求摘录", pkg.Requirements)
	writeTextList(&b, "设计摘录", pkg.Design)

	var stack struct {
		Language  string `json:"language"`
		Framework string `json:"framework"`
		Build     string `json:"build"`
		Test      string `json:"test"`
	}
	_ = json.Unmarshal(pkg.Stack, &stack)
	if stack.Language != "" || stack.Framework != "" || stack.Build != "" || stack.Test != "" {
		b.WriteString("## 技术栈与命令\n\n")
		if stack.Language != "" {
			fmt.Fprintf(&b, "- 语言：%s\n", stack.Language)
		}
		if stack.Framework != "" {
			fmt.Fprintf(&b, "- 框架：%s\n", stack.Framework)
		}
		if stack.Build != "" {
			fmt.Fprintf(&b, "- 构建：`%s`\n", stack.Build)
		}
		if stack.Test != "" {
			fmt.Fprintf(&b, "- 测试：`%s`\n", stack.Test)
		}
		b.WriteString("\n")
	}

	var steps []struct {
		Text string `json:"text"`
		Done bool   `json:"done"`
	}
	_ = json.Unmarshal(pkg.Steps, &steps)
	if len(steps) > 0 {
		b.WriteString("## 执行步骤\n\n")
		for _, s := range steps {
			mark := " "
			if s.Done {
				mark = "x"
			}
			fmt.Fprintf(&b, "- [%s] %s\n", mark, s.Text)
		}
		b.WriteString("\n")
	}

	var acceptance []struct {
		Text string `json:"text"`
		Done bool   `json:"done"`
	}
	_ = json.Unmarshal(pkg.Acceptance, &acceptance)
	if len(acceptance) > 0 {
		b.WriteString("## 验收标准\n\n")
		for _, a := range acceptance {
			mark := " "
			if a.Done {
				mark = "x"
			}
			fmt.Fprintf(&b, "- [%s] %s\n", mark, a.Text)
		}
		b.WriteString("\n")
	}
	b.WriteString("## 完成要求\n\n- 本地代码改动提交并推送到远端仓库\n- 通过 MCP 更新任务包状态描述并提交当前任务包\n")
	return b.String()
}

func writeTextList(b *strings.Builder, title string, raw json.RawMessage) {
	var items []struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Source  string `json:"source"`
	}
	_ = json.Unmarshal(raw, &items)
	// 也兼容纯字符串数组
	if len(items) == 0 {
		var texts []string
		if err := json.Unmarshal(raw, &texts); err == nil && len(texts) > 0 {
			fmt.Fprintf(b, "## %s\n\n", title)
			for _, t := range texts {
				fmt.Fprintf(b, "- %s\n", t)
			}
			b.WriteString("\n")
		}
		return
	}
	fmt.Fprintf(b, "## %s\n\n", title)
	for _, item := range items {
		line := item.Title
		if item.Content != "" {
			if line != "" {
				line += "：" + item.Content
			} else {
				line = item.Content
			}
		}
		fmt.Fprintf(b, "- %s", line)
		if item.Source != "" {
			fmt.Fprintf(b, "（来源：%s）", item.Source)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
}

// POST /api/my/tasks/{id}/packages/generate
func (a *API) generateTaskPackages(w http.ResponseWriter, r *http.Request) {
	user, task, ok := a.packageTask(w, r)
	if !ok {
		return
	}
	if rejectIfVoided(w, task.Status) {
		return
	}
	if !a.canEditPackages(r.Context(), user, task) {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有任务负责人或项目经理可以生成任务包", nil)
		return
	}
	var payload struct {
		Replace bool `json:"replace"`
	}
	_ = decodeJSON(r, &payload)

	existing, err := a.store.ListTaskPackages(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "读取已有任务包失败", err)
		return
	}
	if len(existing) > 0 && !payload.Replace {
		writeError(w, http.StatusConflict, "PACKAGES_EXIST",
			"已存在任务包；如需重新拆解请确认覆盖", nil)
		return
	}

	key := a.cfg.ModelKey()
	if key == "" {
		writeError(w, http.StatusServiceUnavailable, "MODEL_NOT_CONFIGURED", "模型未配置，无法自动拆解", nil)
		return
	}

	project, err := a.store.GetProject(r.Context(), task.ProjectID)
	if err != nil || project == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
		return
	}

	requirementsText := ""
	if art := a.latestArtifactOfType(r.Context(), task.ProjectID, "TT08", "TT09", "TT07"); art != nil {
		requirementsText = a.artifactText(r.Context(), art)
	}
	if requirementsText == "" {
		if hits, hitErr := a.store.SearchKnowledge(r.Context(), task.ProjectID,
			task.Name+" 需求 功能 模块", 5); hitErr == nil {
			var b strings.Builder
			for i, hit := range hits {
				fmt.Fprintf(&b, "[K%d] %s：%s\n", i+1, hit.Title, hit.Content)
			}
			requirementsText = b.String()
		}
	}
	designText := ""
	if task.TaskTypeCode == "TT19" {
		// 自测试优先看设计说明，其次看编码任务的结果
		if art := a.latestArtifactOfType(r.Context(), task.ProjectID, "TT15", "TT11", "TT14"); art != nil {
			designText = a.artifactText(r.Context(), art)
		}
		if designText == "" {
			if art := a.latestArtifactOfType(r.Context(), task.ProjectID, "TT18"); art != nil {
				designText = a.artifactText(r.Context(), art)
			}
		}
	} else {
		if art := a.latestArtifactOfType(r.Context(), task.ProjectID, "TT15", "TT11", "TT14"); art != nil {
			designText = a.artifactText(r.Context(), art)
		}
	}

	client := model.New(a.cfg.ModelBaseURL, key, a.cfg.ModelName, a.cfg.ModelTimeout, a.cfg.ModelTLS12)
	modules, err := taskpackage.Generate(r.Context(), client, project, task, requirementsText, designText)
	if err != nil {
		a.log.Warn("解析模型拆解结果失败", "task", task.ID, "error", err)
		writeError(w, http.StatusBadGateway, "MODEL_OUTPUT_INVALID",
			"模型没有返回可用的模块清单，请重试或手动新增", nil)
		return
	}
	if len(modules) == 0 {
		writeError(w, http.StatusBadGateway, "MODEL_OUTPUT_EMPTY", "模型没有拆出模块，请检查需求/设计文档", nil)
		return
	}

	if len(existing) > 0 {
		if err := a.store.DeleteTaskPackages(r.Context(), task.ID); err != nil {
			a.fail(w, "清理旧任务包失败", err)
			return
		}
	}
	created := make([]store.TaskPackage, 0, len(modules))
	for i, m := range modules {
		pkg, err := a.store.CreateTaskPackage(r.Context(), store.TaskPackageInput{
			TaskID:     task.ID,
			Seq:        i + 1,
			ModuleName: m.Name,
			ModulePath: m.Path,
			Scope:      toJSON(map[string]any{"allow": m.Allow, "deny": m.Deny}),
			Requirements: toJSON([]map[string]any{{
				"title": "需求范围", "content": m.Requirements, "source": "TT08",
			}}),
			Design: toJSON([]map[string]any{{
				"title": "设计说明", "content": m.Design, "source": "TT15",
			}}),
			Stack: toJSON(map[string]any{
				"language": m.Stack.Language, "framework": m.Stack.Framework,
				"build": m.Stack.Build, "test": m.Stack.Test,
			}),
			Steps: toJSON(defaultPackageSteps(task.TaskTypeCode)),
			Acceptance: toJSON(func() []map[string]any {
				out := make([]map[string]any, 0, len(m.Acceptance))
				for _, text := range m.Acceptance {
					out = append(out, map[string]any{"text": text, "done": false})
				}
				return out
			}()),
			Status:    "待执行",
			CreatedBy: user.ID,
		})
		if err != nil {
			a.fail(w, "保存任务包失败", err)
			return
		}
		created = append(created, *pkg)
	}
	_ = a.store.AddTaskEvent(r.Context(), task.ID, "package",
		fmt.Sprintf("按需求/设计文档自动拆解出 %d 个模块任务包", len(created)),
		user.ID, user.Name, "info", task.AttemptCount)
	writeOK(w, map[string]any{
		"items":     taskPackagesView(created),
		"total":     len(created),
		"completed": 0,
	})
}

// taskPackageGate 完成任务前的门禁提示；返回空表示通过。
func (a *API) taskPackageGate(ctx context.Context, task *store.BoardTask) string {
	if task == nil || !supportsTaskPackage(task.TaskTypeCode) {
		return ""
	}
	total, completed, err := a.store.TaskPackageStats(ctx, task.ID)
	if err != nil {
		return ""
	}
	if total == 0 {
		return "请先创建开发任务包（至少 1 个模块）再完成任务"
	}
	if completed < total {
		return fmt.Sprintf("还有 %d 个开发任务包未完成，全部完成后再完成任务", total-completed)
	}
	return ""
}

// defaultPackageSteps 按任务类型给默认执行步骤。
func defaultPackageSteps(code string) []map[string]any {
	var texts []string
	if code == "TT19" {
		texts = []string{"准备测试数据与环境", "执行构建与单测", "整理测试报告与失败清单", "提交任务包"}
	} else {
		texts = []string{"确认实现方案", "完成开发与自测", "联调验证", "提交任务包"}
	}
	out := make([]map[string]any, 0, len(texts))
	for _, t := range texts {
		out = append(out, map[string]any{"text": t, "done": false})
	}
	return out
}

func toJSON(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return raw
}

func containsString(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

func urlSafeFilename(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "/", "-")
	name = strings.ReplaceAll(name, "\\", "-")
	name = strings.ReplaceAll(name, "\"", "")
	name = strings.ReplaceAll(name, "\n", "")
	if name == "" {
		name = "task-package"
	}
	return name
}

// packageModule 模型拆解出的一个模块。
type packageModule struct {
	Name         string   `json:"name"`
	Path         string   `json:"path"`
	Allow        []string `json:"allow"`
	Deny         []string `json:"deny"`
	Requirements string   `json:"requirements"`
	Design       string   `json:"design"`
	Acceptance   []string `json:"acceptance"`
	Stack        struct {
		Language  string `json:"language"`
		Framework string `json:"framework"`
		Build     string `json:"build"`
		Test      string `json:"test"`
	} `json:"stack"`
}

const packageSplitPrompt = `你是软件项目的开发负责人，负责把编码/自测试任务拆成可独立执行的模块任务包。

只输出 JSON，不要解释，不要 Markdown 代码块。格式：
{"modules":[{"name":"模块名","path":"代码目录/包路径","allow":["允许改动的目录或文件"],"deny":["禁止改动的目录"],"requirements":"该模块对应的需求要点（1-3句）","design":"该模块对应的设计要点（接口、数据表、关键约束）","acceptance":["可判定的验收项1","验收项2"],"stack":{"language":"","framework":"","build":"","test":""}}]}

规则：
1. 模块按业务能力划分，一个模块能独立编译、独立验收；通常 3-8 个模块。
2. 只输出与任务相关的模块，不要臆造需求里没有的功能。
3. 允许改动范围要具体到目录；公共基础库、依赖版本、数据库迁移默认放入 deny。
4. 验收项必须可判定（能编译、指定测试通过、接口签名不变等），不要写“体验良好”。
5. 信息不足时，按现有文档能推断的范围拆分，不要输出空模块。
6. 自测试任务：模块按“测试范围”拆分，验收项写测试覆盖点与通过标准。`

func buildPackageSplitInput(project *store.Project, task *store.BoardTask, requirements, design string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "项目：%s（%s，%s）\n", project.Name, project.Code, project.Type)
	fmt.Fprintf(&b, "当前阶段：%s\n", project.CurrentStage)
	fmt.Fprintf(&b, "任务：%s / %s\n", task.TaskType, task.Name)
	if strings.TrimSpace(task.Description) != "" {
		fmt.Fprintf(&b, "任务说明：%s\n", task.Description)
	}
	b.WriteString("\n=== 需求文档摘录 ===\n")
	if requirements == "" {
		b.WriteString("（未找到需求文档，请按任务名称和项目类型合理推断）\n")
	} else {
		b.WriteString(truncateRunes(requirements, 12000))
		b.WriteString("\n")
	}
	b.WriteString("\n=== 设计文档摘录 ===\n")
	if design == "" {
		b.WriteString("（未找到设计文档，请按需求摘录推断模块划分）\n")
	} else {
		b.WriteString(truncateRunes(design, 12000))
		b.WriteString("\n")
	}
	b.WriteString("\n请输出模块任务包 JSON。")
	return b.String()
}

func parsePackageModules(content string) ([]packageModule, error) {
	text := strings.TrimSpace(content)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	text = strings.TrimSpace(text)
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("模型没有返回 JSON")
	}
	var payload struct {
		Modules []packageModule `json:"modules"`
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &payload); err != nil {
		return nil, err
	}
	out := make([]packageModule, 0, len(payload.Modules))
	for _, m := range payload.Modules {
		m.Name = strings.TrimSpace(m.Name)
		if m.Name == "" {
			continue
		}
		if len(m.Acceptance) == 0 {
			m.Acceptance = []string{"构建通过", "相关测试通过"}
		}
		out = append(out, m)
	}
	return out, nil
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}
