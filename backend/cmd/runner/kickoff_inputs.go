package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"

	"nwbd-dev-workstation/internal/deposit"
	"nwbd-dev-workstation/internal/plandoc"
	"nwbd-dev-workstation/internal/sandbox"
	"nwbd-dev-workstation/internal/store"
)

// kickoffInputPrompt 是 TT02 缺投标技术方案时的补充输入提示。
const kickoffInputPrompt = "首次对接需要投标技术方案（docx/pdf，必传）。请在备注里补充以下信息（选填）：\n" +
	"对接日期：\n参会人：\n客户关注点：\n\n" +
	"参考素材（同类项目 PPT/方案）可选，有就一起上传。填好点「保存并继续执行」。"

// projectDocAutoInputs 组装依赖项目文档的任务（TT02/TT07）的系统自动输入：合同、项目策划、项目背景。
// 返回的文件会与用户上传的输入合并后一起交给沙箱。
func projectDocAutoInputs(
	ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger,
	task *store.BoardTask, project *store.Project,
) []sandbox.InputFile {
	out := make([]sandbox.InputFile, 0, 3)
	if project == nil {
		log.Warn("首次对接自动输入缺少项目信息", "task", task.ID)
		return out
	}

	// 1. 合同初稿（与 TT01 同一套获取逻辑）
	if name, contentType, content, err := loadContractDraft(ctx, deps, project, project.ContractDraftURL); err != nil {
		log.Warn("首次对接自动获取合同失败", "task", task.ID, "error", err)
		_ = st.AddTaskEvent(ctx, task.ID, "input", "系统未能自动获取合同初稿："+err.Error(), "", "平台", "warn", task.AttemptCount)
	} else if len(content) > 0 {
		out = append(out, sandbox.InputFile{Name: autoInputName(name, "00-合同初稿", contentType), Content: content})
		_ = st.AddTaskEvent(ctx, task.ID, "input", "系统已自动带入合同初稿："+name, "", "平台", "info", task.AttemptCount)
	}

	// 2. 项目策划（归档在 Nextcloud，内容可能不在库里）
	plan, _ := st.GetProjectPlan(ctx, project.ID)
	var planDoc *plandoc.Document
	if plan != nil {
		if strings.TrimSpace(string(plan.Parsed)) != "" && string(plan.Parsed) != "{}" {
			if doc, err := plandoc.ParseJSON(string(plan.Parsed)); err == nil {
				planDoc = doc
			}
		}
		if name, content, err := loadPublishedPlan(ctx, st, plan); err != nil {
			log.Warn("首次对接自动获取策划书失败", "task", task.ID, "error", err)
			_ = st.AddTaskEvent(ctx, task.ID, "input", "系统未能自动获取项目策划书："+err.Error(), "", "平台", "warn", task.AttemptCount)
		} else if len(content) > 0 {
			out = append(out, sandbox.InputFile{Name: autoInputName(name, "01-项目策划", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"), Content: content})
			_ = st.AddTaskEvent(ctx, task.ID, "input", "系统已自动带入项目策划书："+name, "", "平台", "info", task.AttemptCount)
		}
	}

	// 3. 项目背景（平台生成的结构化摘要）
	background := buildKickoffBackground(ctx, st, project, planDoc)
	if strings.TrimSpace(background) != "" {
		out = append(out, sandbox.InputFile{Name: "02-项目背景.md", Content: []byte(background)})
	}
	return out
}

// loadPublishedPlan 读取已归档的策划书原文：先看库内 content，再从 Nextcloud 下载。
func loadPublishedPlan(ctx context.Context, st *store.Store, plan *store.ProjectPlan) (string, []byte, error) {
	if plan == nil {
		return "", nil, errors.New("项目策划不存在")
	}
	if strings.TrimSpace(plan.FilePath) == "" {
		if content, err := st.GetProjectPlanContent(ctx, plan.ProjectID); err == nil && len(content) > 0 {
			return plan.FileName, content, nil
		}
		return "", nil, errors.New("策划书归档路径为空")
	}
	dep := deposit.Active()
	if dep == nil || dep.DAV == nil {
		return "", nil, errors.New("平台未配置 Nextcloud")
	}
	segs := strings.Split(strings.Trim(plan.FilePath, "/"), "/")
	body, _, _, err := dep.DAV.Get(ctx, segs...)
	if err != nil {
		return "", nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, 40<<20))
	if err != nil {
		return "", nil, err
	}
	return plan.FileName, data, nil
}

// autoInputName 统一自动输入文件名：前缀 + 原文件名（无扩展名时按内容类型补）。
func autoInputName(name, prefix, contentType string) string {
	base := strings.TrimSpace(filepath.Base(name))
	if base == "" || base == "." {
		base = "document"
	}
	if filepath.Ext(base) == "" {
		switch {
		case strings.Contains(contentType, "pdf"):
			base += ".pdf"
		case strings.Contains(contentType, "wordprocessingml"), strings.Contains(contentType, "msword"):
			base += ".docx"
		default:
			base += ".docx"
		}
	}
	if strings.HasPrefix(base, "00-") || strings.HasPrefix(base, "01-") || strings.HasPrefix(base, "02-") {
		return base
	}
	return prefix + "-" + base
}

// hasBidProposal 判断用户输入里是否有投标技术方案（docx/pdf，排除系统自动文件和参考素材）。
func hasBidProposal(files []sandbox.InputFile) bool {
	for _, f := range files {
		name := strings.ToLower(strings.TrimSpace(f.Name))
		if name == "" {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".docx" && ext != ".pdf" {
			continue
		}
		if strings.HasPrefix(name, "00-") || strings.HasPrefix(name, "01-") || strings.HasPrefix(name, "02-") {
			continue
		}
		if strings.Contains(name, "参考") || strings.Contains(name, "素材") || strings.Contains(name, "模板") {
			continue
		}
		return true
	}
	return false
}

// mergeInputFiles 合并自动输入与用户输入，同名以用户文件优先。
func mergeInputFiles(user, auto []sandbox.InputFile) []sandbox.InputFile {
	seen := map[string]bool{}
	out := make([]sandbox.InputFile, 0, len(user)+len(auto))
	for _, f := range user {
		key := strings.ToLower(f.Name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	for _, f := range auto {
		key := strings.ToLower(f.Name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out
}

// buildKickoffBackground 生成「02-项目背景.md」：项目、成员、里程碑、任务、风险、策划要点。
func buildKickoffBackground(
	ctx context.Context, st *store.Store, project *store.Project, planDoc *plandoc.Document,
) string {
	if project == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# 项目背景（平台自动生成）\n\n")
	fmt.Fprintf(&b, "## 项目基本信息\n\n")
	fmt.Fprintf(&b, "- 项目名称：%s\n", project.Name)
	fmt.Fprintf(&b, "- 项目编号：%s\n", project.Code)
	fmt.Fprintf(&b, "- 项目类型：%s\n", project.Type)
	fmt.Fprintf(&b, "- 甲方单位：%s\n", valueOr(project.Customer, "未填写"))
	if project.ContractAmount != nil {
		fmt.Fprintf(&b, "- 合同金额：%.2f 元\n", *project.ContractAmount)
	}
	fmt.Fprintf(&b, "- 计划周期：%s ~ %s\n", fmtDate(project.PlanStart), fmtDate(project.PlanEnd))
	fmt.Fprintf(&b, "- 当前阶段：%s\n", valueOr(project.CurrentStage, "未开始"))
	if strings.TrimSpace(project.Managers) != "" {
		fmt.Fprintf(&b, "- 项目经理：%s\n", project.Managers)
	}
	fmt.Fprintf(&b, "\n")

	if members, err := st.ListMembers(ctx, project.ID); err == nil && len(members) > 0 {
		fmt.Fprintf(&b, "## 项目团队\n\n| 姓名 | 项目角色 | 岗位 |\n|---|---|---|\n")
		for _, m := range members {
			if m.Status != "在岗" {
				continue
			}
			fmt.Fprintf(&b, "| %s | %s | %s |\n", m.Name, valueOr(m.ProjectRole, "-"), valueOr(m.JobType, "-"))
		}
		fmt.Fprintf(&b, "\n")
	}

	if milestones, err := st.ListMilestones(ctx, project.ID); err == nil && len(milestones) > 0 {
		fmt.Fprintf(&b, "## 里程碑计划\n\n| 阶段 | 状态 | 计划完成 |\n|---|---|---|\n")
		for _, m := range milestones {
			fmt.Fprintf(&b, "| %s | %s | %s |\n", m.Stage, m.Status, fmtDate(m.PlanDue))
		}
		fmt.Fprintf(&b, "\n")
	}

	if tasks, err := st.ListTasks(ctx, project.ID); err == nil && len(tasks) > 0 {
		fmt.Fprintf(&b, "## 当前任务计划\n\n| 任务 | 阶段 | 负责人 | 计划时间 | 状态 |\n|---|---|---|---|---|\n")
		for _, t := range tasks {
			fmt.Fprintf(&b, "| %s | %s | %s | %s ~ %s | %s |\n",
				t.Name, t.Stage, valueOr(t.OwnerName, "-"), fmtDate(t.PlanStart), fmtDate(t.PlanDue), t.Status)
		}
		fmt.Fprintf(&b, "\n")
	}

	if risks, err := st.ListRisks(ctx, project.ID); err == nil && len(risks) > 0 {
		fmt.Fprintf(&b, "## 风险清单\n\n| 风险 | 等级 | 状态 |\n|---|---|---|\n")
		for _, r := range risks {
			fmt.Fprintf(&b, "| %s | %s | %s |\n", r.Title, r.Level, r.Status)
		}
		fmt.Fprintf(&b, "\n")
	}

	if planDoc != nil {
		writePlanDigest(&b, planDoc)
	}

	b.WriteString("## 说明\n\n")
	b.WriteString("- 本文件由平台自动生成，信息来自项目库、合同与项目策划。\n")
	b.WriteString("- 投标技术方案、参会人、客户关注点等需要人工补充的信息，见任务备注或待确认清单。\n")
	return b.String()
}

func writePlanDigest(b *strings.Builder, doc *plandoc.Document) {
	fmt.Fprintf(b, "## 项目策划要点\n\n")
	if doc.Overview != "" {
		fmt.Fprintf(b, "### 项目概述\n\n%s\n\n", doc.Overview)
	}
	if doc.Requirements != "" {
		fmt.Fprintf(b, "### 需求要点\n\n%s\n\n", doc.Requirements)
	}
	if len(doc.Standards) > 0 {
		fmt.Fprintf(b, "### 引用标准\n\n")
		for _, s := range doc.Standards {
			fmt.Fprintf(b, "- %s\n", s)
		}
		b.WriteString("\n")
	}
	if doc.Indicators != "" {
		fmt.Fprintf(b, "### 指标要求\n\n%s\n\n", doc.Indicators)
	}
	writeEnvRows(b, "硬件环境", doc.Hardware)
	writeEnvRows(b, "软件环境", doc.Software)
	writeEnvRows(b, "网络环境", doc.Network)
	if len(doc.Schedule) > 0 {
		fmt.Fprintf(b, "### 进度计划\n\n| 阶段 | 开始 | 结束 |\n|---|---|---|\n")
		for _, row := range doc.Schedule {
			fmt.Fprintf(b, "| %s | %s | %s |\n", row.Stage, row.Start, row.End)
		}
		b.WriteString("\n")
	}
	if len(doc.Budget) > 0 {
		fmt.Fprintf(b, "### 经费计划\n\n| 科目 | 金额 | 说明 |\n|---|---|---|\n")
		for _, row := range doc.Budget {
			fmt.Fprintf(b, "| %s | %s | %s |\n", row.Item, row.Amount, row.Note)
		}
		b.WriteString("\n")
	}
	if len(doc.Deliverables) > 0 {
		fmt.Fprintf(b, "### 交付物\n\n| 名称 | 单位 | 数量 | 说明 |\n|---|---|---|---|\n")
		for _, row := range doc.Deliverables {
			fmt.Fprintf(b, "| %s | %s | %s | %s |\n", row.Name, row.Unit, row.Count, row.Note)
		}
		b.WriteString("\n")
	}
}

func writeEnvRows(b *strings.Builder, title string, rows []plandoc.EnvRow) {
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(b, "### %s\n\n| 名称 | 数量 | 配置 |\n|---|---|---|\n", title)
	for _, row := range rows {
		fmt.Fprintf(b, "| %s | %s | %s |\n", row.Name, row.Count, row.Config)
	}
	b.WriteString("\n")
}

func valueOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
