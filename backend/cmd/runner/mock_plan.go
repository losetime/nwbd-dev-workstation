package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/store"
)

// runMockPlanTask 是本地测试专用的项目策划捷径：
// TT01 认领后等待固定秒数，直接把指定 docx 作为产出，跳过模型和复核。
//
// 只有 NWBD_WS_MOCK_PLAN_DOCX 配置了才生效，线上不配置就不会走这里。
func runMockPlanTask(
	ctx context.Context, st *store.Store, log *slog.Logger,
	deps *skillDeps, agent *store.Actor, task *store.BoardTask,
) bool {
	path := strings.TrimSpace(deps.cfg.MockPlanDocx)
	if path == "" || task.TaskTypeCode != store.TaskTypeProjectPlanCode {
		return false
	}

	delay := deps.cfg.MockPlanDelaySeconds
	if delay < 0 {
		delay = 0
	}
	if delay > 0 {
		timer := time.NewTimer(time.Duration(delay) * time.Second)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return true
		}
	}

	content, err := os.ReadFile(path)
	if err != nil {
		log.Warn("mock 项目策划文档读取失败，回退正常执行", "task", task.ID, "file", path, "error", err)
		return false
	}
	if len(content) == 0 {
		log.Warn("mock 项目策划文档为空，回退正常执行", "task", task.ID, "file", path)
		return false
	}
	name := strings.TrimSpace(deps.cfg.MockPlanName)
	if name == "" {
		name = filepath.Base(path)
	}
	contentType := "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	artifact, err := st.AddArtifactWithContent(ctx, task.ID, task.AttemptCount, name, "",
		contentType, int64(len(content)), content, task.OwnerID, nil)
	if err != nil {
		log.Warn("mock 项目策划文档保存失败，回退正常执行", "task", task.ID, "error", err)
		return false
	}
	_ = st.ApplyReviewPass(ctx, task.ID)
	_ = st.CompleteTask(ctx, task.ID, "已完成", "测试环境：直接返回项目策划文档", agent.Name)
	_ = st.AddTaskEvent(ctx, task.ID, "run", "测试环境直接返回项目策划文档："+name,
		agent.ID, agent.Name, "success", task.AttemptCount)
	emit(ctx, st, log, "agent", agent.ID, "task.completed", "task", task.ID, task.ProjectID, map[string]any{
		"stage": task.Stage, "task_type_code": task.TaskTypeCode,
		"summary": "测试环境直接返回项目策划文档",
	})
	log.Info("mock 项目策划任务完成", "task", task.ID, "file", name,
		"delay_seconds", delay, "artifact", artifact.ID)
	return true
}
