package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/sandbox"
	"nwbd-dev-workstation/internal/store"
)

// assistLoop 定时认领辅助任务并执行；不修改真实任务状态、不写产出、不触发审批。
func assistLoop(ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger, interval time.Duration) {
	log.Info("辅助任务执行循环已启动", "interval", interval)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		for {
			assist, err := st.ClaimTaskAssist(ctx)
			if err != nil {
				log.Error("认领辅助任务失败", "error", err)
				break
			}
			if assist == nil {
				break
			}
			runAssistTask(ctx, st, deps, log, assist)
		}
	}
}

func runAssistTask(ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger, assist *store.TaskAssist) {
	if !deps.sandbox.Enabled() {
		_ = st.FailTaskAssist(ctx, assist.ID,
			"技能执行沙箱未启用（NWBD_WS_SANDBOX_ENABLED=false）", assistSummary(store.TaskAssistFailed, "沙箱未启用"))
		return
	}
	skillName := strings.TrimSpace(assist.SkillName)
	if skillName == "" {
		skillName = "hardware-procurement-review"
	}
	pkg, skillDir, err := deps.skills.Cache(ctx, deps.cfg.SkillCacheDir, skillName, 0)
	if err != nil {
		_ = st.FailTaskAssist(ctx, assist.ID, "解析技能包失败："+err.Error(),
			assistSummary(store.TaskAssistFailed, "技能包不可用"))
		return
	}

	inputs, err := assistInputs(assist)
	if err != nil {
		_ = st.FailTaskAssist(ctx, assist.ID, err.Error(), assistSummary(store.TaskAssistFailed, "输入资料不完整"))
		return
	}

	brief := assistProjectBrief(ctx, st, assist.TaskID)
	result, err := deps.sandbox.Run(ctx, sandbox.Job{
		TaskID:         assist.ID,
		RunID:          assist.ID,
		TaskName:       "采购结果智能核对",
		Stage:          "采购与外包",
		SkillName:      pkg.Name,
		SkillVersion:   pkg.Version,
		SkillSHA:       pkg.SHA256,
		SkillDir:       skillDir,
		Inputs:         inputs,
		InputsOptional: false,
		ProjectBrief:   brief,
		ModelBase:      deps.cfg.ModelBaseURL,
		ModelName:      deps.cfg.ModelName,
		ModelKey:       deps.cfg.ModelKey(),
		Progress: func(text string) {
			log.Info("辅助任务执行进展", "assist", assist.ID, "progress", truncate(text, 120))
		},
	})
	if result != nil && result.WorkDir != "" {
		defer deps.sandbox.Cleanup(result.WorkDir)
	}
	if err != nil {
		_ = st.FailTaskAssist(ctx, assist.ID, "沙箱执行失败："+err.Error(),
			assistSummary(store.TaskAssistFailed, "沙箱执行失败"))
		return
	}
	if result == nil {
		_ = st.FailTaskAssist(ctx, assist.ID, "沙箱没有返回结果",
			assistSummary(store.TaskAssistFailed, "沙箱没有返回结果"))
		return
	}
	if result.Status != "ok" {
		message := strings.TrimSpace(result.Message)
		if message == "" {
			message = "技能执行未成功"
		}
		_ = st.FailTaskAssist(ctx, assist.ID, message, assistSummary(store.TaskAssistFailed, "技能执行未成功"))
		return
	}

	outputs, err := sandbox.ReadOutputs(result.WorkDir, result.Files)
	if err != nil {
		_ = st.FailTaskAssist(ctx, assist.ID, "读取产出失败："+err.Error(),
			assistSummary(store.TaskAssistFailed, "读取产出失败"))
		return
	}
	primary, ok := pickAssistXLSX(outputs)
	if !ok {
		_ = st.FailTaskAssist(ctx, assist.ID, "技能没有返回 xlsx 核对结果",
			assistSummary(store.TaskAssistFailed, "没有可用的 xlsx 结果"))
		return
	}
	name := filepath.Base(primary.Name)
	if strings.TrimSpace(name) == "" || strings.EqualFold(filepath.Ext(name), "") {
		name = "采购结果智能核对.xlsx"
	}
	summary, _ := json.Marshal(map[string]any{
		"status":     store.TaskAssistDone,
		"conclusion": "已生成采购意见与原因描述",
		"file_name":  name,
		"files":      result.Files,
	})
	if err := st.FinishTaskAssist(ctx, assist.ID, store.TaskAssistDone, name, primary.Content, summary, ""); err != nil {
		if errors.Is(err, store.ErrTaskAssistStale) {
			log.Info("辅助任务已被新的比价事件覆盖，丢弃旧结果", "assist", assist.ID)
			return
		}
		log.Warn("写回辅助任务结果失败", "assist", assist.ID, "error", err)
		return
	}
	log.Info("辅助任务执行完成", "assist", assist.ID, "file", name,
		"size", len(primary.Content), "duration", result.Duration)
}

func assistInputs(assist *store.TaskAssist) ([]sandbox.InputFile, error) {
	if len(assist.InputResult) == 0 {
		return nil, fmt.Errorf("缺少采购清单结果表")
	}
	if len(assist.InputContract) == 0 {
		return nil, fmt.Errorf("缺少合同技术要求")
	}
	if len(assist.InputPlan) == 0 {
		return nil, fmt.Errorf("缺少项目策划任务书")
	}
	return []sandbox.InputFile{
		{Name: assistInputName("采购清单结果表.xlsx", assist.InputResultName), Content: assist.InputResult},
		{Name: assistInputName("合同技术要求.docx", assist.InputContractName), Content: assist.InputContract},
		{Name: assistInputName("项目策划任务书.docx", assist.InputPlanName), Content: assist.InputPlan},
	}, nil
}

// assistInputName 固定使用技能约定的中文输入名，但保留原始扩展名。
func assistInputName(fallback, original string) string {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(original)))
	if ext == "" {
		ext = filepath.Ext(fallback)
	}
	base := strings.TrimSuffix(fallback, filepath.Ext(fallback))
	return safeFileName(base + ext)
}

func pickAssistXLSX(outputs []sandbox.OutputFile) (sandbox.OutputFile, bool) {
	for _, file := range outputs {
		if strings.EqualFold(filepath.Ext(file.Name), ".xlsx") && len(file.Content) > 0 {
			return file, true
		}
	}
	return sandbox.OutputFile{}, false
}

func assistSummary(status, conclusion string) []byte {
	raw, _ := json.Marshal(map[string]any{"status": status, "conclusion": conclusion})
	return raw
}

func assistProjectBrief(ctx context.Context, st *store.Store, taskID string) string {
	task, err := st.GetBoardTask(ctx, taskID)
	if err != nil || task == nil {
		return ""
	}
	project, _ := st.GetProject(ctx, task.ProjectID)
	if project == nil {
		return "项目：" + task.ProjectName
	}
	return fmt.Sprintf("项目：%s（%s）\n任务：%s\n阶段：%s", project.Name, project.Code, task.Name, task.Stage)
}
