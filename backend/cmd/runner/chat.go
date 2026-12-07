package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/model"
	"nwbd-dev-workstation/internal/sandbox"
	"nwbd-dev-workstation/internal/store"
)

// chatLoop 认领并执行任务对话；与任务执行分开，最多 ChatConcurrency 个并发。
func chatLoop(ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger, interval time.Duration) {
	concurrency := deps.cfg.ChatConcurrency
	if concurrency < 1 {
		concurrency = 1
	}
	if concurrency > 4 {
		concurrency = 4
	}
	sem := make(chan struct{}, concurrency)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastCleanup := time.Now()
	log.Info("任务对话已启用", "concurrency", concurrency, "timeout", deps.cfg.ChatTimeout)

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		if time.Since(lastCleanup) > 5*time.Minute {
			cleanupChatWorkspaces(ctx, st, deps, log)
			lastCleanup = time.Now()
		}

		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return
		default:
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			continue
		}

		job, task, err := st.ClaimChatJob(ctx, deps.cfg.ChatTimeout+5*time.Minute)
		if err != nil {
			<-sem
			log.Error("认领对话任务失败", "error", err)
		} else if job == nil {
			<-sem
		} else {
			go func(job *store.ChatJob, task *store.BoardTask) {
				defer func() { <-sem }()
				runChatJob(ctx, st, deps, log, job, task)
			}(job, task)
			continue
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runChatJob(ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger, job *store.ChatJob, task *store.BoardTask) {
	dir := filepath.Join(deps.cfg.SandboxWorkDir, "tasks", task.ID)
	if job.Kind == "save" {
		saveChatArtifact(ctx, st, log, task, dir, job.ID)
		return
	}

	message, err := st.GetChatMessageContent(ctx, job.MessageID)
	if err != nil || strings.TrimSpace(message) == "" {
		_ = st.FinishChatJob(ctx, job.ID, "失败", "消息内容为空", "", nil)
		return
	}
	route, reply, err := decideChatRoute(ctx, st, deps, task, message)
	if err != nil {
		log.Warn("对话路由判断失败，按工作区执行", "task", task.ID, "error", err)
		route = "workspace"
	}
	if route == "chat" && strings.TrimSpace(reply) != "" {
		_ = st.FinishChatJob(ctx, job.ID, "成功", "", reply, map[string]any{"route": "chat"})
		log.Info("对话快速回答", "task", task.ID)
		return
	}

	if err := ensureChatWorkspace(ctx, st, deps, task, dir); err != nil {
		_ = st.FinishChatJob(ctx, job.ID, "失败", "准备工作区失败："+err.Error(), "", nil)
		log.Warn("准备对话工作区失败", "task", task.ID, "error", err)
		return
	}
	session := strings.TrimSpace(task.ChatSessionID)
	if session != "" && !strings.HasPrefix(session, "ses") {
		session = ""
	}
	if session == "" {
		session = newSessionID()
		if err := st.SetChatSession(ctx, task.ID, session); err != nil {
			log.Warn("保存会话 id 失败", "task", task.ID, "error", err)
		}
	}

	if err != nil || strings.TrimSpace(message) == "" {
		_ = st.FinishChatJob(ctx, job.ID, "失败", "消息内容为空", "", nil)
		return
	}

	result, err := deps.sandbox.RunChat(ctx, sandbox.ChatRun{
		TaskID: task.ID, Message: message, Session: session, WorkDir: dir,
		Timeout:   deps.cfg.ChatTimeout,
		ModelBase: deps.cfg.ModelBaseURL, ModelName: deps.cfg.ModelName, ModelKey: deps.cfg.ModelKey(),
	})
	if err != nil {
		_ = st.FinishChatJob(ctx, job.ID, "失败", "对话执行失败："+err.Error(), "", nil)
		log.Warn("对话执行失败", "task", task.ID, "error", err)
		return
	}
	if result.Session != "" && result.Session != session {
		_ = st.SetChatSession(ctx, task.ID, result.Session)
	}
	if result.Status == "success" {
		_ = st.FinishChatJob(ctx, job.ID, "成功", "", result.Reply, map[string]any{"route": "workspace"})
		log.Info("对话完成", "task", task.ID, "duration", result.Duration)
		return
	}
	_ = st.FinishChatJob(ctx, job.ID, "失败", result.Message, "", nil)
	log.Warn("对话未完成", "task", task.ID, "message", result.Message)
}

const chatRouterPrompt = `你负责决定任务对话走哪条通道。只输出 JSON，不要代码围栏：
{"route":"chat","reply":"给用户的回答"}
或
{"route":"workspace"}

规则：
- 需要查看或修改工作区文件、生成/改写交付文件、运行脚本、检查产出内容 → workspace。
- 任何询问文档或产出内容的问题（指标、条款、金额、人数、天数、进度、章节、原文表述、文档里有没有写等），即使问的是“当前”，都必须走 workspace，不得只看任务数据就回答。
- 只根据给出的任务数据就能回答（状态、负责人、计划、进度、怎么操作、建议、讨论）→ chat，并在 reply 里直接回答；中文 Markdown，简洁，不编造。
- 拿不准就走 workspace。`

// decideChatRoute 让模型判断这条消息是否需要读写工作区：chat 直接回答，workspace 走沙箱。
func decideChatRoute(ctx context.Context, st *store.Store, deps *skillDeps, task *store.BoardTask, message string) (string, string, error) {
	messages, _ := st.ListChatMessages(ctx, task.ID, 12)
	var b strings.Builder
	fmt.Fprintf(&b, "任务：%s\n阶段：%s\n状态：%s\n执行方式：%s\n负责人：%s\n计划：%s ~ %s\n",
		task.Name, task.Stage, task.Status, task.ExecutionMode, task.OwnerName, fmtDate(task.PlanStart), fmtDate(task.PlanDue))
	if len(task.Acceptance) > 0 {
		fmt.Fprintf(&b, "验收标准：%s\n", strings.Join(task.Acceptance, "；"))
	}
	if strings.TrimSpace(task.ExecutorError) != "" {
		fmt.Fprintf(&b, "最近执行错误：%s\n", truncate(task.ExecutorError, 200))
	}
	if art, err := st.LatestArtifact(ctx, task.ID, task.AttemptCount); err == nil && art != nil {
		fmt.Fprintf(&b, "当前产出：%s（%d KB）\n", art.Name, len(art.Content)/1024)
	}
	if len(messages) > 0 {
		b.WriteString("最近对话：\n")
		for _, m := range messages {
			content := truncate(strings.TrimSpace(m.Content), 300)
			if content == "" {
				continue
			}
			fmt.Fprintf(&b, "- %s：%s\n", m.Role, content)
		}
	}
	fmt.Fprintf(&b, "\n用户新消息：%s\n", message)

	client := model.New(deps.cfg.ModelBaseURL, deps.cfg.ModelKey(), deps.cfg.ModelName, 60*time.Second, deps.cfg.ModelTLS12)
	result, err := client.Chat(ctx, "route-"+task.ID, []model.Message{
		{Role: "system", Content: chatRouterPrompt},
		{Role: "user", Content: b.String()},
	}, 1500)
	if err != nil {
		return "", "", err
	}
	text := strings.TrimSpace(result.Content)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start >= 0 && end > start {
		var out struct {
			Route string `json:"route"`
			Reply string `json:"reply"`
		}
		if err := json.Unmarshal([]byte(text[start:end+1]), &out); err == nil {
			if out.Route == "chat" && strings.TrimSpace(out.Reply) != "" {
				return "chat", out.Reply, nil
			}
			return "workspace", "", nil
		}
	}
	return "workspace", "", nil
}

// ensureChatWorkspace 首次进入对话时准备工作区：输入、技能、当前产出、说明。
func ensureChatWorkspace(ctx context.Context, st *store.Store, deps *skillDeps, task *store.BoardTask, dir string) error {
	ready := filepath.Join(dir, ".ready")
	if _, err := os.Stat(ready); err == nil {
		return writeChatAgents(task, dir)
	}
	if err := os.MkdirAll(filepath.Join(dir, "inputs"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "output"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "logs"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, ".home"), 0o755); err != nil {
		return err
	}

	// 输入文件
	if _, files, err := latestSkillInputs(ctx, st, task.ID); err == nil {
		for _, f := range files {
			name := safeFileName(f.Name)
			if name == "" {
				continue
			}
			_ = os.WriteFile(filepath.Join(dir, "inputs", name), f.Content, 0o644)
		}
	}
	// 技能包
	for _, sk := range task.Skills {
		name := strings.TrimSpace(sk.Name)
		if name == "" {
			continue
		}
		_, skillDir, err := deps.skills.Cache(ctx, deps.cfg.SkillCacheDir, name, 0)
		if err != nil {
			continue
		}
		target := filepath.Join(dir, ".opencode", "skills", safeFileName(name))
		if err := sandbox.CopyDir(skillDir, target); err != nil {
			return err
		}
	}
	// 当前产出
	if art, err := st.LatestArtifact(ctx, task.ID, task.AttemptCount); err == nil && art != nil && len(art.Content) > 0 {
		_ = os.WriteFile(filepath.Join(dir, "output", safeFileName(art.Name)), art.Content, 0o644)
	}

	if err := writeChatAgents(task, dir); err != nil {
		return err
	}
	return os.WriteFile(ready, []byte(time.Now().Format(time.RFC3339)), 0o644)
}

// writeChatAgents 写工作区说明；每次对话都刷新，保证规则是最新的。
func writeChatAgents(task *store.BoardTask, dir string) error {
	agents := fmt.Sprintf(`# 任务工作区

任务：%s
阶段：%s

- 输入文件在 /workspace/inputs/。
- 交付文件只能写到 /workspace/output/ 根目录，不要建子目录，也不要写到 /workspace/output/output。
- 修改已有交付文件时直接改 /workspace/output/ 里那份。
- 技能在 /workspace/.opencode/skills/，按 SKILL.md 执行。
- 用户在线对话，可以提问确认；回答用中文，简洁。
- 回复正文放在最后，用独立一行开头：REPLY:，后面可以继续多行 Markdown（标题、列表、表格、代码块）。REPLY: 之前的工具日志会被忽略，不要把工具输出当成回复。
`, task.Name, task.Stage)
	return os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(agents), 0o644)
}

// saveChatArtifact 把工作区 output/ 的主文件保存为任务产出。
func saveChatArtifact(ctx context.Context, st *store.Store, log *slog.Logger, task *store.BoardTask, dir, jobID string) {
	outDir := filepath.Join(dir, "output")
	priority := map[string]int{".pptx": 0, ".docx": 1, ".pdf": 2, ".xlsx": 3, ".md": 4}
	best := ""
	bestClass := 99
	bestDepth := 99
	var bestMod time.Time
	_ = filepath.Walk(outDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		name := info.Name()
		if info.Size() == 0 || strings.HasPrefix(name, "~$") || strings.HasPrefix(name, ".") {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		class, ok := priority[ext]
		if !ok {
			return nil
		}
		depth := strings.Count(strings.TrimPrefix(path, outDir), string(os.PathSeparator))
		// 同类文件优先取最新修改的那份：对话里智能体可能把改动写到 output 的子目录，
		// 不能因为那份更深就退回保存未改动的顶层原文件。
		better := false
		if class < bestClass {
			better = true
		} else if class == bestClass {
			if info.ModTime().After(bestMod) {
				better = true
			} else if info.ModTime().Equal(bestMod) && depth < bestDepth {
				better = true
			}
		}
		if better {
			best = path
			bestClass = class
			bestDepth = depth
			bestMod = info.ModTime()
		}
		return nil
	})
	if best == "" {
		_ = st.FinishChatJob(ctx, jobID, "失败", "工作区没有可保存的产出文件", "", nil)
		return
	}
	content, err := os.ReadFile(best)
	if err != nil {
		_ = st.FinishChatJob(ctx, jobID, "失败", "读取产出失败："+err.Error(), "", nil)
		return
	}
	name := filepath.Base(best)
	meta, _ := json.Marshal(map[string]any{"source": "chat", "session": task.ChatSessionID})
	if _, err := st.AddArtifactWithContent(ctx, task.ID, task.AttemptCount, "", name, "",
		contentTypeFor(name), int64(len(content)), content, task.OwnerID, meta); err != nil {
		_ = st.FinishChatJob(ctx, jobID, "失败", "保存产出失败："+err.Error(), "", nil)
		log.Warn("对话产出保存失败", "task", task.ID, "error", err)
		return
	}
	_ = st.AddTaskEvent(ctx, task.ID, "run", "对话产出已保存："+name, "", "平台", "success", task.AttemptCount)
	_ = st.FinishChatJob(ctx, jobID, "成功", "", "已保存产出："+name, map[string]any{"route": "save"})
}

// cleanupChatWorkspaces 任务完成/取消后删除对话工作区。
func cleanupChatWorkspaces(ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger) {
	refs, err := st.ListChatSessionTasks(ctx)
	if err != nil {
		return
	}
	root := filepath.Join(deps.cfg.SandboxWorkDir, "tasks")
	for _, ref := range refs {
		if ref.Status != "已完成" && ref.Status != "已取消" {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, ref.ID))
	}
}

func newSessionID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("ses-%d", time.Now().UnixNano())
	}
	return "ses_" + hex.EncodeToString(buf)
}
