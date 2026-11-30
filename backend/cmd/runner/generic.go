package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"nwbd-dev-workstation/internal/model"
	"nwbd-dev-workstation/internal/store"
)

const genericSystemPrompt = `你是项目执行者，负责按任务要求完成研发项目中的具体工作。
只根据任务信息、项目数据和用户补充的输入作答，不要臆造项目编号、客户、日期或数字。
输出 Markdown 正文，不要代码围栏，不要输出思考过程。
如果缺少无法从项目数据推断的关键信息（例如必须由人提供的文档、模板、口径），
只输出一行：NEEDS_INPUT: <需要用户补充什么>，然后停止，不要编造内容。
否则直接给出可交付的完整结果。`

// runGenericTask 处理没有绑定技能的任务：按名称、描述、验收标准让模型产出 Markdown。
func runGenericTask(
	ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger, client *model.Client,
	agent, reviewer *store.Actor, task *store.BoardTask,
) {
	runID, err := st.StartRun(ctx, store.RunInput{
		TaskID: task.ID, Attempt: task.AttemptCount, ExecutorActorID: agent.ID,
		ModelProvider: "opencode-go", ModelName: client.ModelName(),
	})
	if err != nil {
		log.Error("创建执行记录失败", "task", task.ID, "error", err)
		_ = st.DeferAgentTask(ctx, task.ID, "创建执行记录失败："+err.Error())
		return
	}
	_ = st.AddTaskEvent(ctx, task.ID, "run", "平台执行者开始处理任务", agent.ID, agent.Name, "info", task.AttemptCount)
	_ = st.UpdateRunProgress(ctx, runID, "读取任务与项目数据")
	emit(ctx, st, log, "agent", agent.ID, "task.execution_started", "task", task.ID, task.ProjectID, map[string]any{
		"run_id": runID, "executor": agent.Name, "model": client.ModelName(), "mode": "generic",
	})

	projectText, err := buildProjectContext(ctx, st, task)
	if err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "读取项目数据失败："+err.Error())
		return
	}
	request, files, err := latestSkillInputs(ctx, st, task.ID)
	if err != nil {
		log.Warn("读取任务输入失败", "task", task.ID, "error", err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "任务：%s\n阶段：%s\n", task.Name, task.Stage)
	if strings.TrimSpace(task.Description) != "" {
		fmt.Fprintf(&b, "描述：%s\n", task.Description)
	}
	if len(task.Acceptance) > 0 {
		b.WriteString("验收标准：\n")
		for _, line := range task.Acceptance {
			if strings.TrimSpace(line) == "" {
				continue
			}
			fmt.Fprintf(&b, "- %s\n", line)
		}
	}
	if request != nil {
		if len(files) > 0 {
			b.WriteString("\n用户补充的输入文件：\n")
			for _, file := range files {
				fmt.Fprintf(&b, "- %s（%d 字节）\n", file.Name, len(file.Content))
			}
		}
		if strings.TrimSpace(request.Note) != "" {
			fmt.Fprintf(&b, "\n用户备注：%s\n", request.Note)
		}
	}
	b.WriteString("\n项目数据：\n")
	b.WriteString(truncate(projectText, 12000))

	_ = st.UpdateRunProgress(ctx, runID, "调用模型生成内容")
	result, err := client.Chat(ctx, runID, []model.Message{
		{Role: "system", Content: genericSystemPrompt},
		{Role: "user", Content: b.String()},
	}, 8192)
	if err != nil {
		finishFailure(ctx, st, log, agent, task, runID, err.Error())
		return
	}

	if needsInput, message := detectNeedsInput(result.Content); needsInput {
		_ = st.FinishRun(ctx, runID, "等待输入", result.Usage.PromptTokens, result.Usage.CompletionTokens, result.Usage.CostUSD,
			"等待补充输入："+message)
		requestSkillInput(ctx, st, log, task, message, agent)
		return
	}

	content := strings.TrimSpace(result.Content)
	fileName := safeFileName(task.Name) + ".md"
	meta := map[string]any{"kind": "generic"}
	if request != nil {
		meta["input_request_id"] = request.ID
	}
	rawMeta, _ := json.Marshal(meta)
	if _, err := st.AddArtifactWithContent(ctx, task.ID, task.AttemptCount, "", fileName, "",
		"text/markdown; charset=utf-8", int64(len(content)), []byte(content), task.OwnerID, rawMeta); err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "保存产出失败："+err.Error())
		return
	}
	_ = st.AppendExecutionMessage(ctx, task.ID, content)
	summary := "平台执行者已生成：" + fileName
	enterReview(ctx, st, log, agent, reviewer, task, runID, result.Usage, fileName, summary, "markdown")
}

// detectNeedsInput 识别模型返回的待补充标记。
func detectNeedsInput(content string) (bool, string) {
	index := strings.Index(content, "NEEDS_INPUT:")
	if index < 0 {
		return false, ""
	}
	message := strings.TrimSpace(content[index+len("NEEDS_INPUT:"):])
	if i := strings.IndexAny(message, "\r\n"); i >= 0 {
		message = message[:i]
	}
	message = strings.TrimSpace(message)
	if message == "" {
		message = "任务缺少必要的输入，请补充后继续执行。"
	}
	return true, truncate(message, 300)
}
