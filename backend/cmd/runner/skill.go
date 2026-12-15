package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/deposit"
	"nwbd-dev-workstation/internal/model"
	"nwbd-dev-workstation/internal/sandbox"
	"nwbd-dev-workstation/internal/skills"
	"nwbd-dev-workstation/internal/store"
)

// skillDeps 是技能执行需要的依赖：技能库、沙箱、Nextcloud 归档。
type skillDeps struct {
	cfg     config.Config
	skills  *skills.Client
	sandbox *sandbox.Runner
}

// runSkillTask 按任务绑定的技能执行：解析最新版技能包，在沙箱容器里跑，回收产出。
func runSkillTask(
	ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger,
	agent, reviewer *store.Actor, task *store.BoardTask,
) {
	skillName := pickSkillName(task)
	if skillName == "" {
		finishFailure(ctx, st, log, agent, task, "", "任务没有绑定技能，无法按技能执行")
		return
	}

	if !deps.sandbox.Enabled() {
		_ = st.DeferAgentTask(ctx, task.ID, "技能执行沙箱未启用（NWBD_WS_SANDBOX_ENABLED=false）")
		return
	}

	// 先取技能包：SKILL.md 的 inputs 声明决定是否必须补充输入。
	pkg, skillDir, err := deps.skills.Cache(ctx, deps.cfg.SkillCacheDir, skillName, 0)
	if err != nil {
		finishSkillFailure(ctx, st, deps, log, agent, task, "解析技能包失败："+err.Error())
		return
	}
	// 项目策划任务由项目数据和合同初稿生成，默认不强制用户补输入。
	inputsOptional := !skillInputsRequired(skillDir) ||
		task.TaskTypeCode == store.TaskTypeProjectPlanCode

	manifest, manifestErr := skills.ReadManifest(skillDir)
	if manifestErr != nil {
		log.Warn("解析技能输入声明失败，按未声明处理", "task", task.ID, "error", manifestErr)
	}

	request, files, err := latestSkillInputs(ctx, st, task.ID)
	if err != nil {
		log.Warn("读取技能输入失败", "task", task.ID, "error", err)
	}
	var inputPlan []sandbox.InputStatus
	if len(manifest.Inputs) > 0 {
		// 技能声明了输入契约：平台按契约解析自动输入、上游产出和待上传项。
		plan, autoFiles, pending, waiting := resolveDeclaredInputs(ctx, st, deps, log, task, manifest, files)
		inputPlan = sandboxInputPlan(plan)
		_ = st.SetTaskInputRequirements(ctx, task.ID, marshalInputPlan(plan))
		files = mergeInputFiles(files, autoFiles)
		if len(waiting) > 0 {
			reason := "等待上游产出：" + waiting[0].Title
			if waiting[0].Note != "" {
				reason += "（" + waiting[0].Note + "）"
			}
			_ = st.AddTaskEvent(ctx, task.ID, "input", reason, "", "平台", "warn", task.AttemptCount)
			_ = st.DeferAgentTask(ctx, task.ID, reason)
			return
		}
		if len(pending) > 0 {
			requestSkillInput(ctx, st, log, task, inputPlanMessage(plan), agent)
			return
		}
		if request == nil {
			request = &store.SkillInputRequest{}
		}
	} else {
		if request == nil && task.TaskTypeCode == store.TaskTypeProjectPlanCode {
			// 合同项目：自动下载 03 表单里的合同初稿；下载失败转待补充并说明原因。
			project, _ := st.GetProject(ctx, task.ProjectID)
			if project != nil && project.ContractInstanceID != "" {
				if !ensureContractDraftInput(ctx, st, deps, log, task, agent, project) {
					return
				}
				request, files, err = latestSkillInputs(ctx, st, task.ID)
				if err != nil {
					log.Warn("读取技能输入失败", "task", task.ID, "error", err)
				}
			}
		}
		// 首次对接：自动带入合同、项目策划、项目背景；投标技术方案必须人工提供。
		if task.TaskTypeCode == store.TaskTypeClientKickoffCode {
			project, _ := st.GetProject(ctx, task.ProjectID)
			autoFiles := projectDocAutoInputs(ctx, st, deps, log, task, project)
			files = mergeInputFiles(files, autoFiles)
			if !hasBidProposal(files) {
				requestSkillInput(ctx, st, log, task, kickoffInputPrompt, agent)
				return
			}
			if request == nil {
				request = &store.SkillInputRequest{}
			}
		} else if task.TaskTypeCode == store.TaskTypeRequirementsCode {
			// 需求对接：自动带入合同、项目策划、项目背景；调研资料和答复由用户补充。
			project, _ := st.GetProject(ctx, task.ProjectID)
			files = mergeInputFiles(files, projectDocAutoInputs(ctx, st, deps, log, task, project))
			if request == nil {
				request = &store.SkillInputRequest{}
			}
		}
		if request == nil && !inputsOptional {
			msg := "请补充该技能需要的文件（如需求文档、调研记录、参考模板等）后点「保存并继续执行」；不确定需要什么时，可先上传现有资料，技能会指出缺少项。"
			if desc := strings.TrimSpace(manifest.Description); desc != "" {
				msg += "\n\n技能说明：" + truncate(desc, 300)
			}
			requestSkillInput(ctx, st, log, task, msg, agent)
			return
		}
		if request == nil {
			request = &store.SkillInputRequest{}
		}
	}

	runID, err := st.StartRun(ctx, store.RunInput{
		TaskID: task.ID, Attempt: task.AttemptCount, ExecutorActorID: agent.ID,
		ModelProvider: "opencode-go", ModelName: deps.cfg.ModelName,
		SkillName: pkg.Name, SkillVersion: pkg.Version, SkillSHA: pkg.SHA256,
		Lease: deps.cfg.SandboxTimeout + 10*time.Minute,
	})
	if err != nil {
		log.Error("创建执行记录失败", "task", task.ID, "error", err)
		_ = st.DeferAgentTask(ctx, task.ID, "创建执行记录失败："+err.Error())
		return
	}
	stopHeartbeat := startRunHeartbeat(ctx, st, runID)
	defer stopHeartbeat()
	_ = st.AddTaskEvent(ctx, task.ID, "run",
		fmt.Sprintf("技能执行开始：%s v%d", pkg.Name, pkg.Version), agent.ID, agent.Name, "info", task.AttemptCount)
	emit(ctx, st, log, "agent", agent.ID, "task.execution_started", "task", task.ID, task.ProjectID, map[string]any{
		"run_id": runID, "executor": agent.Name, "skill": pkg.Name, "skill_version": pkg.Version,
	})

	brief, _ := buildProjectContext(ctx, st, task)
	briefLimit := 4000
	var projectConfig []byte
	if task.TaskTypeCode == store.TaskTypeProjectPlanCode {
		briefLimit = 12000
		if snap, snapErr := st.ProjectConfigSnapshot(ctx, task.ProjectID); snapErr != nil {
			log.Warn("读取项目配置阶段失败", "task", task.ID, "error", snapErr)
		} else if snap != nil {
			if raw, err := json.MarshalIndent(snap, "", "  "); err == nil {
				projectConfig = raw
			}
			brief += "\n## 项目配置阶段（进度计划必须严格按此顺序、数量、名称生成）\n" +
				strings.Join(snap.Stages, "、") + "\n"
			if len(snap.SkippedStages) > 0 {
				brief += "项目配置跳过阶段（不得写入进度计划）：" + strings.Join(snap.SkippedStages, "、") + "\n"
			}
		}
	}
	note := request.Note
	if feedback := strings.TrimSpace(task.ExecutorFeedback); feedback != "" && task.ReviewStatus != "通过" {
		if strings.TrimSpace(note) != "" {
			note += "\n\n"
		}
		note += "上一轮复核返工意见（逐条修改）：\n" + feedback
	}
	job := sandbox.Job{
		TaskID: task.ID, RunID: runID,
		TaskName: task.Name, Stage: task.Stage,
		SkillName: pkg.Name, SkillVersion: pkg.Version, SkillSHA: pkg.SHA256, SkillDir: skillDir,
		Inputs: files, InputsOptional: inputsOptional, InputPlan: inputPlan, Note: note,
		ProjectConfig: projectConfig,
		ProjectBrief: truncate(brief, briefLimit),
		ModelBase:    deps.cfg.ModelBaseURL, ModelName: deps.cfg.ModelName, ModelKey: deps.cfg.ModelKey(),
		Progress: func(text string) {
			heartbeat, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = st.UpdateRunProgress(heartbeat, runID, text)
		},
	}
	result, err := deps.sandbox.Run(ctx, job)
	if ctx.Err() != nil {
		// 执行被中止（任务已废弃）：用独立上下文收尾，把执行记录标成「取消」
		bg, cancelBG := bgContext()
		defer cancelBG()
		finishSkillRun(bg, st, log, runID, "取消", "执行已中止：任务已废弃")
		log.Info("执行已中止", "task", task.ID, "run", runID)
		return
	}
	if err != nil {
		finishSkillRun(ctx, st, log, runID, "失败", "沙箱执行失败："+err.Error())
		finishSkillFailure(ctx, st, deps, log, agent, task, "沙箱执行失败："+err.Error())
		return
	}
	if result.WorkDir != "" {
		if result.Status == "ok" || result.Status == "needs_input" {
			defer deps.sandbox.Cleanup(result.WorkDir)
		} else {
			log.Warn("保留失败工作区便于排查", "task", task.ID, "dir", result.WorkDir)
		}
	}
	if strings.TrimSpace(result.Logs) != "" {
		_ = st.SaveRunLog(ctx, runID, result.Logs)
	}

	switch result.Status {
	case "needs_input":
		// 阶段产出（如需求分析问题清单）先入库，用户补充输入后再继续执行。
		if outputs, readErr := sandbox.ReadOutputs(result.WorkDir, result.Files); readErr == nil && len(outputs) > 0 {
			if primary, ok := pickPrimaryOutput(outputs); ok {
				meta, _ := json.Marshal(map[string]any{
					"skill_name": pkg.Name, "skill_version": pkg.Version, "skill_sha": pkg.SHA256,
					"files": result.Files, "stage": "needs_input",
				})
				fileName := safeFileName(task.Name) + filepath.Ext(primary.Name)
				if art, err := st.AddArtifactWithContent(ctx, task.ID, task.AttemptCount, fileName, "",
					contentTypeFor(fileName), int64(len(primary.Content)), primary.Content, task.OwnerID, meta); err != nil {
					log.Warn("保存阶段产出失败", "task", task.ID, "error", err)
				} else {
					_ = st.MarkArtifactStageOutput(ctx, art.ID)
					_ = st.AddTaskEvent(ctx, task.ID, "artifact",
						"阶段产出："+fileName+"（等待补充输入后继续）", "", "system", "info", task.AttemptCount)
				}
			}
		}
		finishSkillRun(ctx, st, log, runID, "等待输入", "等待补充输入："+result.Message)
		requestSkillInput(ctx, st, log, task, result.Message, agent)
		return
	case "failed":
		finishSkillRun(ctx, st, log, runID, "失败", result.Message)
		finishSkillFailure(ctx, st, deps, log, agent, task, result.Message)
		return
	}

	outputs, err := sandbox.ReadOutputs(result.WorkDir, result.Files)
	if err != nil {
		finishSkillRun(ctx, st, log, runID, "失败", "读取产出失败："+err.Error())
		finishSkillFailure(ctx, st, deps, log, agent, task, "读取产出失败："+err.Error())
		return
	}
	primary, ok := pickPrimaryOutput(outputs)
	if !ok {
		finishSkillRun(ctx, st, log, runID, "失败", "沙箱没有返回可交付的产出")
		finishSkillFailure(ctx, st, deps, log, agent, task, "沙箱没有返回可交付的产出")
		return
	}
	qa := collectQA(outputs)
	meta, _ := json.Marshal(map[string]any{
		"skill_name": pkg.Name, "skill_version": pkg.Version, "skill_sha": pkg.SHA256,
		"files": result.Files, "qa": qa, "sandbox_id": sandboxName(task.ID, runID), "role": "primary",
	})
	secondaryMeta, _ := json.Marshal(map[string]any{
		"skill_name": pkg.Name, "skill_version": pkg.Version, "skill_sha": pkg.SHA256,
		"files": result.Files, "sandbox_id": sandboxName(task.ID, runID), "role": "secondary",
	})

	// 先保存次要交付物，最后保存主交付物：复核按最新产出读取，主交付物必须最后落库。
	// 只有声明 outputs: multiple 的技能才保存全部交付物，避免把中间稿误当产出。
	savedNames := make([]string, 0, 4)
	if manifest.MultiOutput {
		for _, f := range outputs {
			if f.Name == primary.Name {
				continue
			}
			switch strings.ToLower(filepath.Ext(f.Name)) {
			case ".docx", ".pptx", ".pdf", ".xlsx":
			default:
				continue
			}
			name := safeFileName(filepath.Base(f.Name))
			if name == "" {
				continue
			}
			if _, err := st.AddArtifactWithContent(ctx, task.ID, task.AttemptCount, name, "",
				contentTypeFor(name), int64(len(f.Content)), f.Content, task.OwnerID, secondaryMeta); err != nil {
				log.Warn("保存附加产出失败", "task", task.ID, "file", name, "error", err)
				continue
			}
			savedNames = append(savedNames, name)
		}
	}
	fileName := safeFileName(task.Name) + filepath.Ext(primary.Name)
	artifact, err := st.AddArtifactWithContent(ctx, task.ID, task.AttemptCount, fileName, "",
		contentTypeFor(fileName), int64(len(primary.Content)), primary.Content, task.OwnerID, meta)
	if err != nil {
		finishSkillRun(ctx, st, log, runID, "失败", "保存产出失败："+err.Error())
		finishSkillFailure(ctx, st, deps, log, agent, task, "保存产出失败："+err.Error())
		return
	}
	savedNames = append(savedNames, fileName)
	_ = st.FinishRun(ctx, runID, "成功", 0, 0, 0, "")
	_ = st.AppendExecutionMessage(ctx, task.ID, fmt.Sprintf("技能执行完成（%s v%d），产出：%s", pkg.Name, pkg.Version, strings.Join(savedNames, "、")))
	_ = st.AddTaskEvent(ctx, task.ID, "run",
		fmt.Sprintf("技能执行完成：%s（%d 个文件）", strings.Join(savedNames, "、"), len(outputs)), agent.ID, agent.Name, "success", task.AttemptCount)
	emit(ctx, st, log, "agent", agent.ID, "task.skill_output", "task", task.ID, task.ProjectID, map[string]any{
		"run_id": runID, "skill": pkg.Name, "skill_version": pkg.Version,
		"artifact": fileName, "artifacts": savedNames, "files": len(outputs),
	})
	log.Info("技能执行完成", "task", task.ID, "skill", pkg.Name, "version", pkg.Version,
		"file", fileName, "duration", result.Duration, "artifact", artifact.ID)

	enterReview(ctx, st, log, agent, reviewer, task, runID, model.Usage{}, fileName,
		"技能 "+pkg.Name+" v"+strconv.Itoa(pkg.Version)+" 已生成："+fileName, "skill")
}

// skillInputsRequired 读 SKILL.md frontmatter 的 inputs 声明；默认必须补充输入。
func skillInputsRequired(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return true
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return true
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return true
	}
	for _, line := range lines[1:end] {
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) != "inputs" {
			continue
		}
		switch strings.ToLower(strings.Trim(strings.TrimSpace(value), `"'`)) {
		case "none", "optional", "no", "false":
			return false
		}
		return true
	}
	return true
}

// ensureContractDraftInput 把合同初稿下载成一条已提交的技能输入；失败时转待补充并说明原因。
func ensureContractDraftInput(
	ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger,
	task *store.BoardTask, agent *store.Actor, project *store.Project,
) bool {
	rawURL := strings.TrimSpace(project.ContractDraftURL)
	name, contentType, content, err := loadContractDraft(ctx, deps, project, rawURL)
	if err != nil {
		requestSkillInput(ctx, st, log, task,
			"合同初稿获取失败："+err.Error()+"。可以在 03 审批表单填文件直链，或把初稿放到项目「售前与合同签订」目录后重试；也可以手动上传。", agent)
		return false
	}
	if _, err := st.UpsertAutoSkillInput(ctx, task.ID,
		"系统已自动下载合同初稿："+name, "由平台自动下载合同初稿",
		store.SkillInputFileInput{
			Name: name, ContentType: contentType, Content: content,
		}, ""); err != nil {
		requestSkillInput(ctx, st, log, task,
			"保存合同初稿失败："+err.Error()+"。请手动上传合同初稿后点「保存并继续执行」。", agent)
		return false
	}
	_ = st.AddTaskEvent(ctx, task.ID, "input", "系统已自动下载合同初稿："+name, "", "平台", "info", task.AttemptCount)
	log.Info("已自动带入合同初稿", "task", task.ID, "file", name, "size", len(content))
	return true
}

// loadContractDraft 取回合同初稿，支持三种来源：
//   - 空值：从项目「售前与合同签订」目录里自动挑；
//   - Nextcloud 页面/目录链接：用服务账号解析后下载；
//   - 普通文件直链：直接下载。
func loadContractDraft(
	ctx context.Context, deps *skillDeps, project *store.Project, rawURL string,
) (string, string, []byte, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || isNextcloudURL(deps.cfg.NextcloudBase, rawURL) {
		name, contentType, data, err := loadDraftFromNextcloud(ctx, deps, project, rawURL)
		if err == nil {
			return name, contentType, data, nil
		}
		if rawURL == "" {
			return "", "", nil, err
		}
		// Nextcloud 页面链接解析失败时，继续按直链尝试（例如公开分享的 /download 地址）。
	}

	draft, err := downloadContractDraft(ctx, rawURL, contractDraftMaxBytes)
	if err != nil {
		// 链接失效（例如旧的页面地址、需要登录的页面）时，回退到项目目录里自动找。
		if name, contentType, data, ferr := loadDraftFromNextcloud(ctx, deps, project, ""); ferr == nil {
			return name, contentType, data, nil
		}
		return "", "", nil, err
	}
	return draft.Name, draft.ContentType, draft.Content, nil
}

// requestSkillInput 把任务转为「待补充」，通知负责人和项目经理。
func requestSkillInput(ctx context.Context, st *store.Store, log *slog.Logger, task *store.BoardTask, message string, agent *store.Actor) {
	request, err := st.CreateSkillInputRequest(ctx, task.ID, message)
	if err != nil {
		log.Warn("创建技能输入请求失败", "task", task.ID, "error", err)
		_ = st.DeferAgentTask(ctx, task.ID, "创建输入请求失败："+err.Error())
		return
	}
	_ = st.AddTaskEvent(ctx, task.ID, "input", "技能缺少输入，已转待补充", "", "平台", "warn", task.AttemptCount)
	emit(ctx, st, log, "system", "", "task.needs_input", "task", task.ID, task.ProjectID, map[string]any{
		"name": task.Name, "message": message, "request_id": request.ID,
	})
	log.Info("技能任务等待输入", "task", task.ID, "request", request.ID, "message", message)
}

// finishSkillFailure 记录失败；连续失败 2 次后停止自动重试，转到例外看板。
func finishSkillFailure(
	ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger,
	agent *store.Actor, task *store.BoardTask, message string,
) {
	message = truncate(strings.TrimSpace(message), 400)
	if message == "" {
		message = "技能执行失败"
	}
	_ = st.AddTaskEvent(ctx, task.ID, "run", "技能执行失败："+message, agent.ID, agent.Name, "warn", task.AttemptCount)
	emit(ctx, st, log, "agent", agent.ID, "task.execution_failed", "task", task.ID, task.ProjectID, map[string]any{
		"executor": agent.Name, "error": message,
	})
	failures, err := st.CountRecentFailures(ctx, task.ID, 24*time.Hour)
	if err == nil && failures >= 2 {
		_ = st.FailAgentTask(ctx, task.ID, message)
		log.Warn("技能执行连续失败，已停止自动重试", "task", task.ID, "failures", failures, "error", message)
		return
	}
	_ = st.DeferAgentTask(ctx, task.ID, message)
	log.Warn("技能执行失败，稍后重试", "task", task.ID, "error", message)
}

func finishSkillRun(ctx context.Context, st *store.Store, log *slog.Logger, runID, status, message string) {
	if err := st.FinishRun(ctx, runID, status, 0, 0, 0, message); err != nil {
		log.Warn("更新执行记录失败", "run", runID, "error", err)
	}
}

// publishArtifactTask 复核通过后把产出归档：合同项目走文件管理，自建项目留平台。
func publishArtifactTask(
	ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger,
	agent store.Actor, task *store.BoardTask,
) error {
	project, err := st.GetProject(ctx, task.ProjectID)
	if err != nil || project == nil {
		return fmt.Errorf("项目不存在")
	}
	art, err := st.LatestArtifact(ctx, task.ID, task.AttemptCount)
	if err != nil || art == nil || len(art.Content) == 0 {
		return fmt.Errorf("没有找到可归档的产出")
	}
	folder := strings.TrimSpace(task.ArchiveFolder)

	if project.ContractInstanceID == "" {
		_ = st.SetTaskArchive(ctx, task.ID, "平台存储", "平台自建项目，未归档到文件管理")
		_ = st.ApplyReviewPass(ctx, task.ID)
		_ = st.CompleteTask(ctx, task.ID, "已完成", "产出已保存到平台", agent.Name)
		emit(ctx, st, log, "agent", agent.ID, "task.completed", "task", task.ID, task.ProjectID, map[string]any{
			"name": task.Name, "artifact": true, "summary": "产出已保存到平台",
		})
		return nil
	}
	dep := deposit.Active()
	if dep == nil {
		return markArchiveFailed(ctx, st, log, task, "未配置 Nextcloud 服务账号，无法归档")
	}
	filePath, err := dep.Put(ctx, project, folder, art.Name, art.Content)
	if err != nil {
		return markArchiveFailed(ctx, st, log, task, "上传 Nextcloud 失败："+err.Error())
	}
	_ = st.SetArtifactFilePath(ctx, art.ID, filePath, folder)
	_ = st.DeleteTaskArtifactBlobs(ctx, task.ID)
	_ = st.SetTaskArchive(ctx, task.ID, "已归档", "")
	_ = st.ApplyReviewPass(ctx, task.ID)
	_ = st.CompleteTask(ctx, task.ID, "已完成", "产出已归档到 Nextcloud", agent.Name)
	_ = st.AddTaskEvent(ctx, task.ID, "run", "产出已归档到 Nextcloud", agent.ID, agent.Name, "success", task.AttemptCount)
	emit(ctx, st, log, "agent", agent.ID, "task.completed", "task", task.ID, task.ProjectID, map[string]any{
		"name": task.Name, "artifact": true, "file_path": filePath,
		"summary": "产出已归档到 Nextcloud", "folder": folder,
	})
	notifyArchiveResult(ctx, st, log, task, "已归档", "产出已归档到 Nextcloud")
	log.Info("产出已归档", "task", task.ID, "path", filePath)
	return nil
}

// pickSkillName 优先任务级技能，其次任务类型默认技能。
func pickSkillName(task *store.BoardTask) string {
	for _, item := range task.Skills {
		if item.Source == "task" && strings.TrimSpace(item.Name) != "" {
			return strings.TrimSpace(item.Name)
		}
	}
	for _, item := range task.Skills {
		if strings.TrimSpace(item.Name) != "" {
			return strings.TrimSpace(item.Name)
		}
	}
	return ""
}

// latestSkillInputs 取最近一次已提交的输入请求和文件内容。
func latestSkillInputs(ctx context.Context, st *store.Store, taskID string) (*store.SkillInputRequest, []sandbox.InputFile, error) {
	requests, err := st.ListSkillInputRequests(ctx, taskID)
	if err != nil {
		return nil, nil, err
	}
	for _, request := range requests {
		if request.Status != "已提交" {
			continue
		}
		files := make([]sandbox.InputFile, 0, len(request.Files))
		for _, f := range request.Files {
			if f.Deleted {
				continue
			}
			full, err := st.GetSkillInputFile(ctx, f.ID)
			if err != nil || full == nil || len(full.Content) == 0 {
				continue
			}
			files = append(files, sandbox.InputFile{Name: full.Name, Content: full.Content})
		}
		return &request, files, nil
	}
	return nil, nil, nil
}

// pickPrimaryOutput 选一个主交付物：优先 pptx / docx / pdf，其次最大的非说明文件。
func pickPrimaryOutput(outputs []sandbox.OutputFile) (sandbox.OutputFile, bool) {
	priority := []string{".pptx", ".docx", ".pdf", ".xlsx"}
	for _, ext := range priority {
		for _, file := range outputs {
			if strings.EqualFold(filepath.Ext(file.Name), ext) {
				return file, true
			}
		}
	}
	best := sandbox.OutputFile{}
	for _, file := range outputs {
		if strings.EqualFold(filepath.Ext(file.Name), ".md") {
			continue
		}
		if len(file.Content) > len(best.Content) {
			best = file
		}
	}
	return best, len(best.Content) > 0
}

func collectQA(outputs []sandbox.OutputFile) string {
	for _, file := range outputs {
		if strings.EqualFold(filepath.Base(file.Name), "qa.md") {
			return truncate(string(file.Content), 6000)
		}
	}
	return ""
}

// qaFromMeta 取生成时保存的技能自检结果，复核时一并给复核者。
func qaFromMeta(meta []byte) string {
	if len(meta) == 0 {
		return ""
	}
	var parsed struct {
		QA string `json:"qa"`
	}
	if err := json.Unmarshal(meta, &parsed); err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.QA)
}

func contentTypeFor(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".pdf":
		return "application/pdf"
	case ".md":
		return "text/markdown; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

// pptxPlainText 抽取 pptx 每页文字，供复核者阅读大纲和内容（不读二进制）。
// 打开顺序按 presentation.xml 的 sldIdLst，不能用 slideN.xml 的文件序号。
func pptxPlainText(content []byte) (string, error) {
	reader, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		return "", err
	}
	files := map[string]*zip.File{}
	for _, file := range reader.File {
		files[file.Name] = file
	}
	read := func(name string) string {
		f, ok := files[name]
		if !ok {
			return ""
		}
		rc, err := f.Open()
		if err != nil {
			return ""
		}
		raw, err := io.ReadAll(io.LimitReader(rc, 16<<20))
		_ = rc.Close()
		if err != nil {
			return ""
		}
		return string(raw)
	}

	// rels: rId -> ppt/slides/slideN.xml
	rels := map[string]string{}
	relPattern := regexp.MustCompile(`<Relationship[^>]*Id="([^"]+)"[^>]*Type="[^"]*/slide"[^>]*Target="([^"]+)"`)
	for _, m := range relPattern.FindAllStringSubmatch(read("ppt/_rels/presentation.xml.rels"), -1) {
		target := strings.TrimPrefix(m[2], "/")
		if !strings.HasPrefix(target, "ppt/") {
			target = "ppt/" + target
		}
		rels[m[1]] = target
	}
	var order []string
	sldPattern := regexp.MustCompile(`<p:sldId[^>]*r:id="([^"]+)"`)
	for _, m := range sldPattern.FindAllStringSubmatch(read("ppt/presentation.xml"), -1) {
		if target, ok := rels[m[1]]; ok {
			order = append(order, target)
		}
	}
	// 关系表缺失时退回文件序号。
	if len(order) == 0 {
		var names []string
		index := regexp.MustCompile(`^ppt/slides/slide(\d+)\.xml$`)
		for name := range files {
			if index.MatchString(name) {
				names = append(names, name)
			}
		}
		sort.Slice(names, func(i, j int) bool { return slideNumber(names[i]) < slideNumber(names[j]) })
		order = names
	}

	textTag := regexp.MustCompile(`<a:t>([^<]*)</a:t>`)
	var b strings.Builder
	count := 0
	for _, name := range order {
		raw := read(name)
		if raw == "" {
			continue
		}
		count++
		var page strings.Builder
		for _, m := range textTag.FindAllStringSubmatch(raw, -1) {
			text := strings.TrimSpace(m[1])
			text = strings.ReplaceAll(text, "&amp;", "&")
			text = strings.ReplaceAll(text, "&lt;", "<")
			text = strings.ReplaceAll(text, "&gt;", ">")
			if text == "" {
				continue
			}
			page.WriteString(text)
			page.WriteString("\n")
		}
		fmt.Fprintf(&b, "\n## 第 %d 页\n%s", count, page.String())
	}
	if count == 0 {
		return "", fmt.Errorf("pptx 里没有找到幻灯片")
	}
	return fmt.Sprintf("共 %d 页\n%s", count, b.String()), nil
}

func slideNumber(name string) int {
	base := strings.TrimSuffix(filepath.Base(name), ".xml")
	base = strings.TrimPrefix(base, "slide")
	value, _ := strconv.Atoi(base)
	return value
}

func sandboxName(taskID, runID string) string {
	tail := runID
	if len(tail) > 8 {
		tail = tail[len(tail)-8:]
	}
	return "nwbd-sbx-" + taskID + "-" + strings.ToLower(tail)
}
