package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"

	"nwbd-dev-workstation/internal/deposit"
	"nwbd-dev-workstation/internal/sandbox"
	"nwbd-dev-workstation/internal/skills"
	"nwbd-dev-workstation/internal/store"
)

// InputPlanItem 是技能输入清单中的一项，JSON 会保存到 task.input_requirements。
type InputPlanItem struct {
	Key          string   `json:"key"`
	Title        string   `json:"title"`
	Description  string   `json:"description,omitempty"`
	Required     bool     `json:"required"`
	Accept       []string `json:"accept,omitempty"`
	Source       string   `json:"source"`
	Status       string   `json:"status"` // provided / pending / optional / waiting / skipped
	FileName     string   `json:"file_name,omitempty"`
	FromTask     string   `json:"from_task,omitempty"`
	FromTaskType string   `json:"from_task_type,omitempty"`
	// SkippedTaskTypes 是触发 skipped 状态的上游任务类型；平台动态判断，不写死在技能里。
	SkippedTaskTypes []string `json:"skipped_task_types,omitempty"`
	Note             string   `json:"note,omitempty"`
}

// resolveDeclaredInputs 按技能声明的输入契约解析平台已提供、上游带入和待上传项。
func resolveDeclaredInputs(
	ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger,
	task *store.BoardTask, manifest skills.Manifest, userFiles []sandbox.InputFile,
) ([]InputPlanItem, []sandbox.InputFile, []InputPlanItem, []InputPlanItem) {
	project, _ := st.GetProject(ctx, task.ProjectID)
	autoFiles := make([]sandbox.InputFile, 0, 4)
	plan := make([]InputPlanItem, 0, len(manifest.Inputs))

	// 平台自动输入只在声明了 platform 来源时准备，避免无关任务重复下载合同。
	needPlatform := false
	for _, spec := range manifest.Inputs {
		if spec.Source == "platform" {
			needPlatform = true
			break
		}
	}
	var platformFiles []sandbox.InputFile
	if needPlatform && project != nil {
		platformFiles = projectDocAutoInputs(ctx, st, deps, log, task, project)
	}

	depCodes := taskDependencyCodes(ctx, st, task)
	usedUser := make([]bool, len(userFiles))

	for _, spec := range manifest.Inputs {
		item := InputPlanItem{
			Key: spec.Key, Title: spec.Title, Description: spec.Description,
			Required: spec.Required, Accept: spec.Accept, Source: spec.Source,
		}
		switch spec.Source {
		case "platform":
			if f, ok := pickPlatformFile(platformFiles, spec.Kind); ok {
				item.Status = "provided"
				item.FileName = f.Name
				autoFiles = append(autoFiles, f)
			} else if idx := matchUserFile(userFiles, usedUser, spec.Accept); idx >= 0 {
				usedUser[idx] = true
				item.Status = "provided"
				item.FileName = userFiles[idx].Name
			} else if spec.Required {
				item.Status = "pending"
				item.Note = "平台未能自动准备，请上传"
			} else {
				item.Status = "optional"
				item.Note = "平台未提供"
			}
		case "upstream":
			from := spec.From
			if len(from) == 0 {
				from = depCodes
			}
			if f, taskType, taskName, ok := pickUpstreamFile(ctx, st, task.ProjectID, from, spec.Accept, spec.Match); ok {
				item.Status = "provided"
				item.FileName = f.Name
				item.FromTask = taskName
				item.FromTaskType = taskType
				autoFiles = append(autoFiles, f)
			} else if len(from) == 0 {
				item.Status = "waiting"
				item.Note = "任务没有配置前置依赖"
			} else if skipped, pending := partitionSkippedTaskTypes(ctx, st, task.ProjectID, project, from); len(pending) == 0 && len(skipped) > 0 {
				item.Status = "skipped"
				item.FromTaskType = strings.Join(skipped, "、")
				item.SkippedTaskTypes = skipped
				item.Note = "上游任务已按项目配置跳过：" + strings.Join(skipped, "、")
			} else if len(skipped) > 0 {
				item.Status = "waiting"
				item.Note = "等待 " + strings.Join(pending, "、") + " 完成（已跳过 " + strings.Join(skipped, "、") + "）"
			} else {
				item.Status = "waiting"
				item.Note = "等待 " + strings.Join(from, "、") + " 完成"
			}
		case "upload", "optional":
			if idx := matchUserFile(userFiles, usedUser, spec.Accept); idx >= 0 {
				usedUser[idx] = true
				item.Status = "provided"
				item.FileName = userFiles[idx].Name
			} else if spec.Required {
				item.Status = "pending"
			} else {
				item.Status = "optional"
			}
		default:
			item.Status = "optional"
		}
		plan = append(plan, item)
	}

	// 未被任何输入项消费的用户文件也一并带上，避免用户多传的文件被丢弃。
	for i, f := range userFiles {
		if !usedUser[i] {
			autoFiles = append(autoFiles, f)
		}
	}

	pending := make([]InputPlanItem, 0)
	waiting := make([]InputPlanItem, 0)
	for _, item := range plan {
		if item.Status == "pending" {
			pending = append(pending, item)
		}
		if item.Status == "waiting" && item.Required {
			waiting = append(waiting, item)
		}
	}
	return plan, autoFiles, pending, waiting
}

// partitionSkippedTaskTypes 按项目 playbook 与执行规则动态判断上游任务类型是否被跳过。
// 返回值均为任务类型编码：skipped 是全部 stage 都被跳过的，pending 是仍会生成任务的。
// 不写死具体任务编号，换项目类型或修改执行配置后自动生效。
func partitionSkippedTaskTypes(
	ctx context.Context, st *store.Store, projectID string, project *store.Project, codes []string,
) (skipped []string, pending []string) {
	if len(codes) == 0 {
		return nil, nil
	}
	projectType := ""
	if project != nil {
		projectType = project.Type
	}
	stagesByCode := map[string][]string{}
	if projectType != "" {
		book, err := st.PlaybookForProjectType(ctx, projectType)
		if err == nil && book != nil {
			templates, err := st.ListAllTaskTemplates(ctx, book.ID)
			if err == nil {
				for _, tpl := range templates {
					stagesByCode[tpl.TaskTypeCode] = append(stagesByCode[tpl.TaskTypeCode], tpl.StageKey)
				}
			}
		}
	}
	for _, code := range codes {
		if strings.TrimSpace(code) == "" {
			continue
		}
		stages := stagesByCode[code]
		if len(stages) == 0 {
			// 流程里没有这个任务模板：按项目类型默认规则判断；仍可能生成则视为未跳过。
			if st.TaskRuleSkipped(ctx, projectID, "", code) {
				skipped = append(skipped, code)
			} else {
				pending = append(pending, code)
			}
			continue
		}
		allSkipped := true
		for _, stage := range stages {
			if !st.TaskRuleSkipped(ctx, projectID, stage, code) {
				allSkipped = false
				break
			}
		}
		if allSkipped {
			skipped = append(skipped, code)
		} else {
			pending = append(pending, code)
		}
	}
	return skipped, pending
}

// sandboxInputPlan 把输入清单转成传给沙箱技能的状态结构。
func sandboxInputPlan(plan []InputPlanItem) []sandbox.InputStatus {
	if len(plan) == 0 {
		return nil
	}
	out := make([]sandbox.InputStatus, 0, len(plan))
	for _, item := range plan {
		out = append(out, sandbox.InputStatus{
			Key: item.Key, Title: item.Title, Status: item.Status,
			Required: item.Required, Source: item.Source,
			FromTaskType: item.FromTaskType, SkippedTaskTypes: item.SkippedTaskTypes,
			Note: item.Note,
		})
	}
	return out
}

// taskDependencyCodes 取任务类型声明的前置任务类型。
func taskDependencyCodes(ctx context.Context, st *store.Store, task *store.BoardTask) []string {
	if strings.TrimSpace(task.TaskTypeCode) == "" {
		return nil
	}
	tt, err := st.GetTaskType(ctx, task.TaskTypeCode)
	if err != nil || tt == nil {
		return nil
	}
	return tt.DependsOn
}

// pickPlatformFile 按平台输入类别选择自动文件（约定前缀：00 合同 / 01 策划 / 02 背景）。
func pickPlatformFile(files []sandbox.InputFile, kind string) (sandbox.InputFile, bool) {
	prefix := ""
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "contract":
		prefix = "00-"
	case "plan":
		prefix = "01-"
	case "background":
		prefix = "02-"
	}
	if prefix == "" {
		return sandbox.InputFile{}, false
	}
	for _, f := range files {
		if strings.HasPrefix(filepath.Base(f.Name), prefix) {
			return f, true
		}
	}
	return sandbox.InputFile{}, false
}

// pickUpstreamFile 从指定任务类型中取最近已确认的产出，按 accept 顺序优先（docx 优先由技能声明控制）。
// match 非空时只取文件名包含该串的产出，用于同一上游有多个同扩展名交付物时精确命中
// （例如归零任务的「归零报告」与「评审修改版」两份 docx）。
func pickUpstreamFile(
	ctx context.Context, st *store.Store, projectID string, taskTypes, accept []string, match string,
) (sandbox.InputFile, string, string, bool) {
	if len(taskTypes) == 0 {
		return sandbox.InputFile{}, "", "", false
	}
	for _, code := range taskTypes {
		items, err := st.LatestConfirmedArtifactsByTaskType(ctx, projectID, code, 10)
		if err != nil || len(items) == 0 {
			continue
		}
		accepts := accept
		if len(accepts) == 0 {
			accepts = []string{".docx", ".pdf", ".pptx", ".xlsx", ".md"}
		}
		for _, ext := range accepts {
			for _, a := range items {
				if !strings.EqualFold(filepath.Ext(a.Name), ext) {
					continue
				}
				if match != "" && !strings.Contains(a.Name, match) {
					continue
				}
				content := a.Content
				if len(content) == 0 && strings.TrimSpace(a.FilePath) != "" {
					data, readErr := readDepositFile(ctx, a.FilePath)
					if readErr != nil {
						continue
					}
					content = data
				}
				if len(content) > 0 {
					return sandbox.InputFile{Name: a.Name, Content: content}, code, a.TaskName, true
				}
			}
		}
	}
	return sandbox.InputFile{}, "", "", false
}

// readDepositFile 从文件管理（Nextcloud）回读已归档产出。
func readDepositFile(ctx context.Context, filePath string) ([]byte, error) {
	dep := deposit.Active()
	if dep == nil || dep.DAV == nil {
		return nil, fmt.Errorf("平台未配置 Nextcloud")
	}
	segs := strings.Split(strings.Trim(filePath, "/"), "/")
	body, _, _, err := dep.DAV.Get(ctx, segs...)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return io.ReadAll(io.LimitReader(body, 80<<20))
}

// matchUserFile 按扩展名为输入项找一个尚未使用的用户文件。
func matchUserFile(files []sandbox.InputFile, used []bool, accept []string) int {
	for i, f := range files {
		if used[i] {
			continue
		}
		if len(accept) == 0 {
			return i
		}
		ext := strings.ToLower(filepath.Ext(f.Name))
		for _, want := range accept {
			if ext == want {
				return i
			}
		}
	}
	return -1
}

// inputPlanMessage 把输入清单转成补充输入提示；用户能一眼看到缺什么、平台已经给了什么。
func inputPlanMessage(plan []InputPlanItem) string {
	var b strings.Builder
	b.WriteString("本任务需要以下输入：\n")
	for _, item := range plan {
		switch item.Status {
		case "provided":
			from := ""
			if item.FromTaskType != "" {
				from = "（来自 " + item.FromTaskType + "）"
			}
			fmt.Fprintf(&b, "✅ %s：已提供 %s%s\n", item.Title, item.FileName, from)
		case "pending":
			fmt.Fprintf(&b, "⬆️ %s：待上传%s\n", item.Title, acceptText(item.Accept))
		case "optional":
			fmt.Fprintf(&b, "○ %s：可选%s\n", item.Title, acceptText(item.Accept))
		case "skipped":
			fmt.Fprintf(&b, "○ %s：%s\n", item.Title, item.Note)
		case "waiting":
			fmt.Fprintf(&b, "⏳ %s：%s\n", item.Title, item.Note)
		}
	}
	pending := 0
	for _, item := range plan {
		if item.Status == "pending" {
			pending++
		}
	}
	if pending > 0 {
		b.WriteString("\n请上传以上「待上传」文件后点「保存并继续执行」。")
	}
	return b.String()
}

func acceptText(accept []string) string {
	if len(accept) == 0 {
		return ""
	}
	parts := make([]string, 0, len(accept))
	for _, ext := range accept {
		parts = append(parts, strings.TrimPrefix(ext, "."))
	}
	return "（" + strings.Join(parts, "/") + "）"
}

func marshalInputPlan(plan []InputPlanItem) []byte {
	raw, err := json.Marshal(plan)
	if err != nil || len(raw) == 0 {
		return []byte("[]")
	}
	return raw
}
