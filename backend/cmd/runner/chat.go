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

	if err := ensureChatWorkspace(ctx, st, deps, task, dir); err != nil {
		_ = st.FinishChatJob(ctx, job.ID, "失败", "准备工作区失败："+err.Error(), "")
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
	message, err := st.GetChatMessageContent(ctx, job.MessageID)
	if err != nil || strings.TrimSpace(message) == "" {
		_ = st.FinishChatJob(ctx, job.ID, "失败", "消息内容为空", "")
		return
	}

	result, err := deps.sandbox.RunChat(ctx, sandbox.ChatRun{
		TaskID: task.ID, Message: message, Session: session, WorkDir: dir,
		Timeout:   deps.cfg.ChatTimeout,
		ModelBase: deps.cfg.ModelBaseURL, ModelName: deps.cfg.ModelName, ModelKey: deps.cfg.ModelKey(),
	})
	if err != nil {
		_ = st.FinishChatJob(ctx, job.ID, "失败", "对话执行失败："+err.Error(), "")
		log.Warn("对话执行失败", "task", task.ID, "error", err)
		return
	}
	if result.Session != "" && result.Session != session {
		_ = st.SetChatSession(ctx, task.ID, result.Session)
	}
	if result.Status == "success" {
		_ = st.FinishChatJob(ctx, job.ID, "成功", "", result.Reply)
		log.Info("对话完成", "task", task.ID, "duration", result.Duration)
		return
	}
	_ = st.FinishChatJob(ctx, job.ID, "失败", result.Message, "")
	log.Warn("对话未完成", "task", task.ID, "message", result.Message)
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
	bestRank := 99
	_ = filepath.Walk(outDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		rank, ok := priority[ext]
		if !ok {
			return nil
		}
		// 优先浅层文件，避免把临时目录里的中间产物当成交付物。
		depth := strings.Count(strings.TrimPrefix(path, outDir), string(os.PathSeparator))
		rank = rank*10 + depth
		if rank < bestRank {
			bestRank = rank
			best = path
		}
		return nil
	})
	if best == "" {
		_ = st.FinishChatJob(ctx, jobID, "失败", "工作区没有可保存的产出文件", "")
		return
	}
	content, err := os.ReadFile(best)
	if err != nil {
		_ = st.FinishChatJob(ctx, jobID, "失败", "读取产出失败："+err.Error(), "")
		return
	}
	name := filepath.Base(best)
	meta, _ := json.Marshal(map[string]any{"source": "chat", "session": task.ChatSessionID})
	if _, err := st.AddArtifactWithContent(ctx, task.ID, task.AttemptCount, "", name, "",
		contentTypeFor(name), int64(len(content)), content, task.OwnerID, meta); err != nil {
		_ = st.FinishChatJob(ctx, jobID, "失败", "保存产出失败："+err.Error(), "")
		log.Warn("对话产出保存失败", "task", task.ID, "error", err)
		return
	}
	_ = st.AddTaskEvent(ctx, task.ID, "run", "对话产出已保存："+name, "", "平台", "success", task.AttemptCount)
	_ = st.FinishChatJob(ctx, jobID, "成功", "", "已保存产出："+name)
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
