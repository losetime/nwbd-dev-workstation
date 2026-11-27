// Command runner 是平台执行器：按执行者身份认领任务，按任务类型加载技能模板执行。
//
// 当前支持 output_kind = docx_plan（项目策划书）和 markdown（通用文本）。
// 复核、审批、归档失败重试也在 runner 内完成。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/filemanage"
	"nwbd-dev-workstation/internal/model"
	"nwbd-dev-workstation/internal/plandoc"
	"nwbd-dev-workstation/internal/store"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := newLogger(cfg.LogLevel)

	if !cfg.RunnerEnabled {
		log.Info("平台执行 runner 未启用（NWBD_WS_RUNNER_ENABLED=false），退出")
		return
	}
	key := cfg.ModelKey()
	if key == "" {
		log.Error("未配置模型 API Key（NWBD_WS_MODEL_API_KEY 或 NWBD_WS_MODEL_API_KEY_FILE）")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("连接数据库失败", "error", err)
		os.Exit(1)
	}
	defer pool.Close()
	st := store.New(pool)

	executors, err := st.ListExecutors(ctx)
	if err != nil {
		log.Error("读取执行者失败", "error", err)
		os.Exit(1)
	}
	if len(executors) == 0 {
		log.Error("没有启用的执行者智能体")
		os.Exit(1)
	}
	reviewer, err := st.AgentByRole(ctx, "reviewer")
	if err != nil {
		log.Error("读取复核者失败", "error", err)
		os.Exit(1)
	}

	fm := filemanage.New(cfg.FileManageBase, cfg.FileManageToken, cfg.FileManageTimeout, log)
	interval := time.Duration(cfg.RunnerIntervalSeconds) * time.Second
	if interval < time.Second {
		interval = 5 * time.Second
	}
	log.Info("平台执行 runner 已启动", "executors", len(executors), "interval", interval,
		"file_manage", fm.Enabled())

	var wg sync.WaitGroup
	for i := range executors {
		agent := executors[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			executorLoop(ctx, st, cfg, log, fm, agent, reviewer, interval)
		}()
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if reviewer != nil {
			if task, err := st.ClaimReviewTask(ctx, reviewer.ID); err != nil {
				log.Error("认领复核任务失败", "error", err)
			} else if task != nil {
				reviewTask(ctx, st, cfg, log, fm, reviewer, task)
				continue
			}
		}
		if evalRun, err := st.ClaimEvalRun(ctx); err != nil {
			log.Error("认领评测用例失败", "error", err)
		} else if evalRun != nil {
			client := model.New(cfg.ModelBaseURL, key, cfg.ModelName, cfg.ModelTimeout, cfg.ModelTLS12)
			runEval(ctx, st, log, client, evalRun)
			continue
		}
		select {
		case <-ctx.Done():
			wg.Wait()
			log.Info("平台执行 runner 已停止")
			return
		case <-ticker.C:
		}
	}
}

func executorLoop(
	ctx context.Context, st *store.Store, cfg config.Config, log *slog.Logger,
	fm *filemanage.Client, agent store.Actor, reviewer *store.Actor, interval time.Duration,
) {
	modelName := agent.ModelName
	if strings.TrimSpace(modelName) == "" {
		modelName = cfg.ModelName
	}
	client := model.New(cfg.ModelBaseURL, cfg.ModelKey(), modelName, cfg.ModelTimeout, cfg.ModelTLS12)
	concurrency := agent.Concurrency
	if concurrency < 1 {
		concurrency = 1
	}
	if concurrency > 4 {
		concurrency = 4
	}
	log.Info("执行者已加载", "agent", agent.Name, "model", modelName, "concurrency", concurrency)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	sem := make(chan struct{}, concurrency)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		// 复核通过后待审批/待归档的任务优先发布。
		if task, err := st.ClaimPublishTask(ctx, agent.ID); err != nil {
			log.Error("认领发布任务失败", "agent", agent.Name, "error", err)
		} else if task != nil {
			publishPlanTask(ctx, st, cfg, log, fm, agent, task)
			continue
		}

		if task, err := st.ClaimAgentTask(ctx, agent.ID); err != nil {
			log.Error("认领任务失败", "agent", agent.Name, "error", err)
		} else if task != nil {
			select {
			case sem <- struct{}{}:
				executor := agent
				go func(task *store.BoardTask) {
					defer func() { <-sem }()
					runTask(ctx, st, log, client, &executor, reviewer, task)
				}(task)
			case <-ctx.Done():
				return
			}
			continue
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runTask(ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client, agent, reviewer *store.Actor, task *store.BoardTask) {
	// 技能任务：先检查输入；没有输入区就让任务转「待补充」。
	if len(task.Skills) > 0 {
		requests, err := st.ListSkillInputRequests(ctx, task.ID)
		if err != nil {
			log.Warn("读取技能输入失败", "task", task.ID, "error", err)
		} else if len(requests) == 0 {
			if _, err := st.CreateSkillInputRequest(ctx, task.ID,
				"该任务由技能执行，请补充输入文件（内容文档、模板等）后点「保存并继续执行」。"); err != nil {
				log.Warn("创建技能输入请求失败", "task", task.ID, "error", err)
			} else {
				_ = st.AddTaskEvent(ctx, task.ID, "input", "技能需要输入，已转待补充", "", "平台", "warn", task.AttemptCount)
				emit(ctx, st, log, "system", "", "task.needs_input", "task", task.ID, task.ProjectID, map[string]any{
					"name": task.Name, "skills": len(task.Skills),
				})
				managers, _ := st.ProjectManagerIDs(ctx, task.ProjectID)
				recipients := append([]string{task.OwnerID}, managers...)
				notifyUsers(ctx, st, log, recipients, "skill_input",
					"任务待补充技能输入："+task.Name,
					"请上传技能需要的输入文件后继续执行。", "/tasks/"+task.ID, "skill_input:"+task.ID+":"+strconv.Itoa(len(requests)))
				log.Info("技能任务等待输入", "task", task.ID, "skills", len(task.Skills))
			}
			return
		} else {
			// 输入已提交；沙箱接入前先保留任务，避免误用通用执行。
			_ = st.DeferAgentTask(ctx, task.ID, "技能执行沙箱尚未接入")
			return
		}
	}

	runID, err := st.StartRun(ctx, store.RunInput{
		TaskID: task.ID, Attempt: task.AttemptCount, ExecutorActorID: agent.ID,
		ModelProvider: "opencode-go", ModelName: client.ModelName(),
	})
	if err != nil {
		log.Error("创建执行记录失败", "task", task.ID, "error", err)
		_ = st.DeferAgentTask(ctx, task.ID, "创建执行记录失败："+err.Error())
		return
	}
	_ = st.AddTaskEvent(ctx, task.ID, "run", "平台执行者开始生成", agent.ID, agent.Name, "info", task.AttemptCount)
	emit(ctx, st, log, "agent", agent.ID, "task.execution_started", "task", task.ID, task.ProjectID, map[string]any{
		"run_id": runID, "executor": agent.Name, "model": client.ModelName(),
	})

	skill, err := st.ActiveSkill(ctx, task.TaskTypeCode, "execute")
	if err != nil || skill == nil {
		finishFailure(ctx, st, log, agent, task, runID, "任务类型没有启用技能模板："+task.TaskTypeCode)
		return
	}

	switch skill.OutputKind {
	case "docx_plan":
		runPlanTask(ctx, st, log, client, agent, reviewer, task, runID, skill)
	case "markdown":
		runMarkdownTask(ctx, st, log, client, agent, reviewer, task, runID, skill)
	default:
		finishFailure(ctx, st, log, agent, task, runID, "暂不支持的输出类型："+skill.OutputKind)
	}
}

func runMarkdownTask(
	ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client,
	agent, reviewer *store.Actor, task *store.BoardTask, runID string, skill *store.AgentSkill,
) {
	contextText, err := buildProjectContext(ctx, st, task)
	if err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "读取项目数据失败："+err.Error())
		return
	}
	result, err := client.Chat(ctx, runID, []model.Message{
		{Role: "system", Content: skill.Prompt},
		{Role: "user", Content: contextText + "\n\n请完成任务：" + task.Name},
	}, 8192)
	if err != nil {
		finishFailure(ctx, st, log, agent, task, runID, err.Error())
		return
	}
	fileName := safeFileName(task.Name) + ".md"
	contentType := "text/markdown; charset=utf-8"
	if _, err := st.AddArtifactWithContent(ctx, task.ID, task.AttemptCount, "", fileName, "",
		contentType, int64(len(result.Content)), []byte(result.Content), task.OwnerID, nil); err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "保存产出失败："+err.Error())
		return
	}
	summary := "平台执行者已生成：" + fileName
	enterReview(ctx, st, log, agent, reviewer, task, runID, result.Usage, fileName, summary, "markdown")
}

func runPlanTask(
	ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client,
	agent, reviewer *store.Actor, task *store.BoardTask, runID string, skill *store.AgentSkill,
) {
	project, err := st.GetProject(ctx, task.ProjectID)
	if err != nil || project == nil {
		finishFailure(ctx, st, log, agent, task, runID, "项目不存在")
		return
	}
	milestones, err := st.ListMilestones(ctx, task.ProjectID)
	if err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "读取里程碑失败："+err.Error())
		return
	}
	members, _ := st.ListMembers(ctx, task.ProjectID)
	contextText, err := buildProjectContext(ctx, st, task)
	if err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "读取项目数据失败："+err.Error())
		return
	}
	result, err := client.Chat(ctx, runID, []model.Message{
		{Role: "system", Content: skill.Prompt},
		{Role: "user", Content: contextText + "\n\n请为该项目生成《项目策划任务书》的 JSON 内容。"},
	}, 8192)
	if err != nil {
		finishFailure(ctx, st, log, agent, task, runID, err.Error())
		return
	}
	doc, err := plandoc.ParseJSON(result.Content)
	if err != nil {
		finishFailure(ctx, st, log, agent, task, runID, err.Error())
		return
	}
	normalizePlan(doc, project, milestones, members, task)
	if issues := planContentChecks(doc, project, milestones); len(issues) > 0 {
		finishFailure(ctx, st, log, agent, task, runID, "策划内容检查未通过："+strings.Join(issues, "；"))
		return
	}
	data, err := plandoc.Render(*doc)
	if err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "生成 docx 失败："+err.Error())
		return
	}
	if _, err := plandoc.ParseBytes(data); err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "生成的 docx 无法被模板解析："+err.Error())
		return
	}
	parsed, _ := json.Marshal(doc)
	meta, _ := json.Marshal(map[string]any{
		"staged": true, "kind": "plan_draft", "parsed": json.RawMessage(parsed),
	})
	fileName := safeFileName(project.Name+"-项目策划书") + ".docx"
	contentType := "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	if _, err := st.AddArtifactWithContent(ctx, task.ID, task.AttemptCount, "", fileName, "",
		contentType, int64(len(data)), data, task.OwnerID, meta); err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "保存策划草稿失败："+err.Error())
		return
	}
	_ = st.AddTaskEvent(ctx, task.ID, "plan", "已生成项目策划书草稿，等待复核", agent.ID, agent.Name, "info", task.AttemptCount)
	summary := fmt.Sprintf("平台执行者已生成项目策划书草稿：%d 个阶段、%d 项经费、%d 项交付。",
		len(doc.Schedule), len(doc.Budget), len(doc.Deliverables))
	enterReview(ctx, st, log, agent, reviewer, task, runID, result.Usage, fileName, summary, "docx_plan")
}

func enterReview(
	ctx context.Context, st *store.Store, log *slog.Logger, agent, reviewer *store.Actor,
	task *store.BoardTask, runID string, usage model.Usage, fileName, summary, kind string,
) {
	if reviewer == nil {
		finishFailure(ctx, st, log, agent, task, runID, "没有启用的复核者，无法进入复核")
		return
	}
	if err := st.SetReviewPending(ctx, task.ID, reviewer.ID, summary); err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "进入复核失败："+err.Error())
		return
	}
	if err := st.FinishRun(ctx, runID, "成功", usage.PromptTokens, usage.CompletionTokens, usage.CostUSD, ""); err != nil {
		log.Warn("更新执行记录失败", "run", runID, "error", err)
	}
	_ = st.ClearAgentTask(ctx, task.ID)
	_ = st.AddTaskEvent(ctx, task.ID, "review", "执行完成，等待复核："+fileName, agent.ID, agent.Name, "info", task.AttemptCount)
	emit(ctx, st, log, "agent", agent.ID, "task.review_requested", "task", task.ID, task.ProjectID, map[string]any{
		"name": task.Name, "executor": agent.Name, "reviewer": reviewer.Name,
		"run_id": runID, "artifact": fileName, "round": task.ReviewRounds + 1,
		"output_kind":   kind,
		"prompt_tokens": usage.PromptTokens, "completion_tokens": usage.CompletionTokens, "cost_usd": usage.CostUSD,
	})
	log.Info("平台执行完成，等待复核", "task", task.ID, "run", runID, "round", task.ReviewRounds+1, "kind", kind)
}

func buildProjectContext(ctx context.Context, st *store.Store, task *store.BoardTask) (string, error) {
	project, err := st.GetProject(ctx, task.ProjectID)
	if err != nil || project == nil {
		return "", fmt.Errorf("读取项目失败")
	}
	milestones, err := st.ListMilestones(ctx, task.ProjectID)
	if err != nil {
		return "", err
	}
	tasks, err := st.ListTasks(ctx, task.ProjectID)
	if err != nil {
		return "", err
	}
	risks, err := st.ListRisks(ctx, task.ProjectID)
	if err != nil {
		return "", err
	}
	members, err := st.ListMembers(ctx, task.ProjectID)
	if err != nil {
		return "", err
	}
	hits, _ := st.SearchKnowledge(ctx, task.ProjectID,
		task.Name+" "+task.Stage+" 项目 计划 风险 经费 交付", 6)

	var b strings.Builder
	fmt.Fprintf(&b, "## 项目\n- 名称：%s\n- 代号：%s\n- 类型：%s\n- 客户：%s\n- 当前阶段：%s\n- 状态：%s\n",
		project.Name, project.Code, project.Type, project.Customer, project.CurrentStage, project.Status)
	fmt.Fprintf(&b, "- 项目经理：%s\n- 合同额（元）：%s\n- 计划：%s ~ %s\n\n",
		project.Managers, amountText(project.ContractAmount), fmtDate(project.PlanStart), fmtDate(project.PlanEnd))
	fmt.Fprintf(&b, "## 里程碑\n")
	for _, m := range milestones {
		fmt.Fprintf(&b, "- %s｜%s｜计划完成 %s\n", m.Stage, m.Status, fmtDate(m.PlanDue))
	}
	fmt.Fprintf(&b, "\n## 成员\n")
	for _, m := range members {
		if m.Status != "参与中" {
			continue
		}
		fmt.Fprintf(&b, "- %s｜%s｜%s\n", m.Name, m.ProjectRole, m.JobType)
	}
	fmt.Fprintf(&b, "\n## 任务\n")
	for _, t := range tasks {
		fmt.Fprintf(&b, "- %s｜%s｜%s｜计划 %s ~ %s｜%s\n",
			t.Name, t.Stage, t.OwnerName, fmtDate(t.PlanStart), fmtDate(t.PlanDue), t.Status)
	}
	fmt.Fprintf(&b, "\n## 风险\n")
	for _, r := range risks {
		fmt.Fprintf(&b, "- %s｜%s｜%s\n", r.Title, r.Level, r.Status)
	}
	if len(hits) > 0 {
		b.WriteString("\n## 项目资料（带引用）\n")
		for i, hit := range hits {
			fmt.Fprintf(&b, "[K%d] %s（%s）：%s\n", i+1, hit.Title, hit.SourceType, hit.Content)
		}
	}
	return b.String(), nil
}

func amountText(value *float64) string {
	if value == nil {
		return "未填写"
	}
	return strconv.FormatFloat(*value, 'f', 2, 64)
}

func fmtDate(value *time.Time) string {
	if value == nil {
		return "—"
	}
	return value.Format("2006-01-02")
}

func normalizePlan(doc *plandoc.Document, project *store.Project, milestones []store.Milestone, members []store.Member, task *store.BoardTask) {
	doc.ProjectName = project.Name
	doc.ProjectCode = project.Code
	if doc.DocNo == "" {
		doc.DocNo = project.Code + "-PLAN"
	}
	if doc.Version == "" {
		doc.Version = "A"
	}
	if doc.PreparedBy == "" {
		doc.PreparedBy = task.OwnerName
	}
	if doc.ReviewedBy == "" {
		doc.ReviewedBy = "复核者"
	}
	if doc.ApprovedBy == "" {
		doc.ApprovedBy = "项目经理"
	}
	stageOrder := make([]string, 0, len(milestones))
	byStage := map[string]plandoc.ScheduleRow{}
	for _, row := range doc.Schedule {
		byStage[row.Stage] = row
	}
	for _, m := range milestones {
		stageOrder = append(stageOrder, m.Stage)
	}
	normalized := make([]plandoc.ScheduleRow, 0, len(stageOrder))
	var prevEnd time.Time
	base := time.Now()
	if project.PlanStart != nil {
		base = *project.PlanStart
	}
	for _, stage := range stageOrder {
		row := byStage[stage]
		row.Stage = stage
		if row.End == "" {
			if m := findMilestone(milestones, stage); m != nil && m.PlanDue != nil {
				row.End = m.PlanDue.Format("2006-01-02")
			}
		}
		if row.Start == "" {
			if !prevEnd.IsZero() {
				row.Start = prevEnd.AddDate(0, 0, 1).Format("2006-01-02")
			} else if !base.IsZero() {
				row.Start = base.Format("2006-01-02")
			}
		}
		if row.End == "" && row.Start != "" {
			if start, ok := parseDate(row.Start); ok {
				row.End = start.AddDate(0, 0, 6).Format("2006-01-02")
			}
		}
		if row.Start == "" && row.End != "" {
			if end, ok := parseDate(row.End); ok {
				row.Start = end.AddDate(0, 0, -6).Format("2006-01-02")
			}
		}
		if end, ok := parseDate(row.End); ok {
			prevEnd = end
		}
		normalized = append(normalized, row)
	}
	doc.Schedule = normalized

	// 人员分配：优先用模型结果，缺失时按项目成员补齐人数。
	roles := []string{"商务专员", "项目经理", "UI", "开发", "测试", "需求", "实施", "其他"}
	staffByRole := map[string]plandoc.StaffRow{}
	for _, row := range doc.Staffing {
		staffByRole[row.Role] = row
	}
	memberCount := map[string]int{}
	for _, m := range members {
		if m.Status != "参与中" {
			continue
		}
		switch m.ProjectRole {
		case "项目经理":
			memberCount["项目经理"]++
		case "软件开发", "硬件开发":
			memberCount["开发"]++
		case "测试":
			memberCount["测试"]++
		case "UI设计":
			memberCount["UI"]++
		default:
			memberCount["其他"]++
		}
	}
	staff := make([]plandoc.StaffRow, 0, len(roles))
	for _, role := range roles {
		row := staffByRole[role]
		row.Role = role
		if (row.Count == "" || row.Count == "0") && memberCount[role] > 0 {
			row.Count = strconv.Itoa(memberCount[role])
			if row.Days == "0" {
				row.Days = ""
			}
		}
		if role == "项目经理" && row.Count == "" {
			row.Count = "1"
		}
		staff = append(staff, row)
	}
	doc.Staffing = staff

	// 经费项补齐模板项目
	items := []string{"硬件费用", "直接人工", "软件采购服务", "差旅费", "会议费（会场）", "专家咨询费", "实施费用（驻场）", "检测测试费", "外协费", "智能体费用", "其他直接支出"}
	budgetByItem := map[string]plandoc.BudgetRow{}
	for _, row := range doc.Budget {
		budgetByItem[row.Item] = row
	}
	budget := make([]plandoc.BudgetRow, 0, len(items))
	for _, item := range items {
		row := budgetByItem[item]
		row.Item = item
		budget = append(budget, row)
	}
	// 模型没给任何金额时，按合同额做一个可复核的初始分解，避免空预算。
	hasAmount := false
	for _, row := range budget {
		if n, ok := planNumber(row.Amount); ok && n > 0 {
			hasAmount = true
			break
		}
	}
	if !hasAmount && project.ContractAmount != nil && *project.ContractAmount > 0 {
		total := *project.ContractAmount
		split := map[string]float64{
			"直接人工":     total * 0.7,
			"实施费用（驻场）": total * 0.2,
			"其他直接支出":   total * 0.1,
		}
		for i := range budget {
			if amount, ok := split[budget[i].Item]; ok {
				budget[i].Amount = strconv.FormatFloat(amount, 'f', 2, 64)
				budget[i].Note = "按合同额暂估，待财务细化"
			}
		}
	}
	doc.Budget = budget
	if len(doc.Deliverables) > 9 {
		doc.Deliverables = doc.Deliverables[:9]
	}
}

func findMilestone(items []store.Milestone, stage string) *store.Milestone {
	for i := range items {
		if items[i].Stage == stage {
			return &items[i]
		}
	}
	return nil
}

func planContentChecks(doc *plandoc.Document, project *store.Project, milestones []store.Milestone) []string {
	var issues []string
	if doc.ProjectName != project.Name {
		issues = append(issues, "项目名称与项目不一致")
	}
	if doc.ProjectCode != project.Code {
		issues = append(issues, "项目代号与项目不一致")
	}
	byStage := map[string]plandoc.ScheduleRow{}
	for _, row := range doc.Schedule {
		byStage[row.Stage] = row
	}
	missing := 0
	for _, m := range milestones {
		row, ok := byStage[m.Stage]
		if !ok || row.Start == "" || row.End == "" {
			missing++
		}
	}
	if missing > 0 {
		issues = append(issues, fmt.Sprintf("%d 个阶段缺少开始/结束日期", missing))
	}
	return issues
}

func parseDate(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{"2006-1-2", "2006-01-02"} {
		if value, err := time.Parse(layout, s); err == nil {
			return value, true
		}
	}
	return time.Time{}, false
}

func planNumber(raw string) (float64, bool) {
	s := strings.TrimSpace(strings.ReplaceAll(raw, ",", ""))
	s = strings.TrimSuffix(strings.TrimSuffix(s, "元"), "万")
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func finishFailure(ctx context.Context, st *store.Store, log *slog.Logger, agent *store.Actor, task *store.BoardTask, runID, message string) {
	_ = st.FinishRun(ctx, runID, "失败", 0, 0, 0, message)
	_ = st.DeferAgentTask(ctx, task.ID, message)
	_ = st.AddTaskEvent(ctx, task.ID, "run", "平台执行失败："+message, agent.ID, agent.Name, "warn", task.AttemptCount)
	emit(ctx, st, log, "agent", agent.ID, "task.execution_failed", "task", task.ID, task.ProjectID, map[string]any{
		"run_id": runID, "executor": agent.Name, "error": message,
	})
	log.Warn("平台执行失败", "task", task.ID, "run", runID, "error", message)
}

// reviewTask 复核者对照验收标准和产出给结论。
func reviewTask(ctx context.Context, st *store.Store, cfg config.Config, log *slog.Logger, fm *filemanage.Client, reviewer *store.Actor, task *store.BoardTask) {
	runID, err := st.StartRun(ctx, store.RunInput{
		TaskID: task.ID, Attempt: task.AttemptCount, ExecutorActorID: reviewer.ID,
		ModelProvider: "opencode-go", ModelName: cfg.ModelName,
	})
	if err != nil {
		log.Error("创建复核记录失败", "task", task.ID, "error", err)
		_ = st.DeferReview(ctx, task.ID)
		return
	}
	art, err := st.LatestArtifact(ctx, task.ID, task.AttemptCount)
	if err != nil {
		_ = st.FinishRun(ctx, runID, "失败", 0, 0, 0, "读取产出失败："+err.Error())
		_ = st.DeferReview(ctx, task.ID)
		log.Error("读取复核产出失败", "task", task.ID, "error", err)
		return
	}
	if art == nil || len(art.Content) == 0 {
		evidence, _ := json.Marshal(map[string]any{"checks": []string{"没有找到可复核的产出"}})
		applyReviewOutcome(ctx, st, cfg, log, fm, reviewer, task, runID, "返工",
			"没有找到可复核的产出，请执行者重新生成。", evidence, model.Usage{})
		return
	}

	var content string
	checks := []string{}
	var hits []store.KnowledgeHit
	if task.TaskTypeCode == store.TaskTypeProjectPlanCode {
		doc, err := plandoc.ParseBytes(art.Content)
		if err != nil {
			evidence, _ := json.Marshal(map[string]any{"checks": []string{"项目策划书无法解析"}})
			applyReviewOutcome(ctx, st, cfg, log, fm, reviewer, task, runID, "返工",
				"项目策划书无法被模板解析，请重新生成。", evidence, model.Usage{})
			return
		}
		content = doc.PlainText()
		if project, err := st.GetProject(ctx, task.ProjectID); err == nil && project != nil {
			milestones, _ := st.ListMilestones(ctx, task.ProjectID)
			checks = planContentChecks(doc, project, milestones)
		}
	} else {
		content = string(art.Content)
		hits, _ = st.SearchKnowledge(ctx, task.ProjectID, task.Name+" "+task.Stage, 5)
	}
	if len(checks) > 0 {
		evidence, _ := json.Marshal(map[string]any{"checks": checks})
		applyReviewOutcome(ctx, st, cfg, log, fm, reviewer, task, runID, "返工",
			"确定性检查未通过："+strings.Join(checks, "；")+"。", evidence, model.Usage{})
		return
	}

	projectContext, _ := buildProjectContext(ctx, st, task)
	client := model.New(cfg.ModelBaseURL, cfg.ModelKey(), cfg.ModelName, cfg.ModelTimeout, cfg.ModelTLS12)
	result, err := client.Chat(ctx, runID, []model.Message{
		{Role: "system", Content: reviewSystemPrompt},
		{Role: "user", Content: reviewUserPrompt(task, content, checks, nil, hits, projectContext)},
	}, 4096)
	if err != nil {
		_ = st.FinishRun(ctx, runID, "失败", 0, 0, 0, err.Error())
		_ = st.DeferReview(ctx, task.ID)
		log.Warn("复核调用模型失败", "task", task.ID, "error", err)
		return
	}
	verdict, comments, evidence := parseReview(result.Content)
	applyReviewOutcome(ctx, st, cfg, log, fm, reviewer, task, runID, verdict, comments, evidence, result.Usage)
}

const reviewSystemPrompt = `你是独立复核者，负责检查执行者的产出是否满足验收标准。
只根据给出的任务、验收标准、生成时的项目数据、项目资料和产出判断，不要臆测。
生成时的项目数据是执行者当时看到的事实来源，其中的日期、里程碑、状态、风险都可以作为依据，但产出不得与之矛盾。
如果产出使用了 [K1] 这样的引用，核对项目资料是否支持；没有依据的内容视为编造，判返工。
产出里的 [K#] 编号必须在给出的资料中存在，找不到就是无效引用，判返工。
只输出 JSON，不要代码围栏：
{"verdict":"通过"或"返工","comments":"给执行者的具体意见","evidence":{"key_points":["..."]}}
如果产出缺章节、数据与事实不符、或明显编造，必须判返工。`

func reviewUserPrompt(task *store.BoardTask, content string, checks []string, refs []store.KnowledgeRef, extraHits []store.KnowledgeHit, projectContext string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "任务：%s\n阶段：%s\n", task.Name, task.Stage)
	if len(task.Acceptance) > 0 {
		fmt.Fprintf(&b, "验收标准：\n- %s\n", strings.Join(task.Acceptance, "\n- "))
	}
	if len(checks) > 0 {
		fmt.Fprintf(&b, "确定性检查问题：%s\n", strings.Join(checks, "；"))
	}
	if task.TaskTypeCode == store.TaskTypeProjectPlanCode {
		b.WriteString("\n注意：项目策划书是新编制的计划，进度日期、人员投入和经费分解属于待批准的提案；" +
			"只要阶段完整、顺序合理、与合同期/合同额不矛盾，不应以「项目数据里没有这些日期」为由判返工。\n")
	}
	if strings.TrimSpace(projectContext) != "" {
		b.WriteString("\n生成时的项目数据（用于核对日期、里程碑、任务状态、风险）：\n")
		b.WriteString(truncate(projectContext, 12000))
		b.WriteString("\n")
	}
	if len(refs) > 0 {
		b.WriteString("\n产出引用的项目资料（核对 [K#] 是否支持对应表述）：\n")
		for _, ref := range refs {
			fmt.Fprintf(&b, "[%s] %s（%s）：%s\n", ref.Ref, ref.Title, ref.SourceType, ref.Content)
		}
	}
	if len(extraHits) > 0 {
		b.WriteString("\n相关项目资料（编号与产出无关，仅作背景）：\n")
		for _, hit := range extraHits {
			fmt.Fprintf(&b, "- %s（%s）：%s\n", hit.Title, hit.SourceType, hit.Content)
		}
	}
	fmt.Fprintf(&b, "\n产出：\n%s\n", truncate(content, 20000))
	return b.String()
}

func parseReview(raw string) (string, string, []byte) {
	text := strings.TrimSpace(raw)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	text = strings.TrimSpace(text)
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start >= 0 && end > start {
		var out struct {
			Verdict  string          `json:"verdict"`
			Comments string          `json:"comments"`
			Evidence json.RawMessage `json:"evidence"`
		}
		if json.Unmarshal([]byte(text[start:end+1]), &out) == nil {
			verdict := "返工"
			if strings.Contains(out.Verdict, "通过") {
				verdict = "通过"
			}
			evidence := []byte(out.Evidence)
			if len(evidence) == 0 {
				evidence = []byte("{}")
			}
			return verdict, strings.TrimSpace(out.Comments), evidence
		}
	}
	if strings.Contains(text, "通过") && !strings.Contains(text, "返工") {
		return "通过", text, []byte("{}")
	}
	return "返工", text, []byte("{}")
}

func applyReviewOutcome(
	ctx context.Context, st *store.Store, cfg config.Config, log *slog.Logger, fm *filemanage.Client,
	reviewer *store.Actor, task *store.BoardTask, runID, verdict, comments string,
	evidence []byte, usage model.Usage,
) {
	round := task.ReviewRounds + 1
	if _, err := st.AddReview(ctx, task.ID, runID, reviewer.ID, verdict, comments, evidence, round); err != nil {
		log.Error("写入复核结论失败", "task", task.ID, "error", err)
	}
	_ = st.FinishRun(ctx, runID, "成功", usage.PromptTokens, usage.CompletionTokens, usage.CostUSD, "")
	level := "info"
	if verdict != "通过" {
		level = "warn"
	}
	_ = st.AddTaskEvent(ctx, task.ID, "review",
		"复核结论："+verdict+"（第 "+strconv.Itoa(round)+" 轮）", reviewer.ID, reviewer.Name, level, task.AttemptCount)
	emit(ctx, st, log, "agent", reviewer.ID, "task.reviewed", "task", task.ID, task.ProjectID, map[string]any{
		"verdict": verdict, "round": round, "comments": comments, "reviewer": reviewer.Name,
	})

	switch verdict {
	case "通过":
		if task.TaskTypeCode == store.TaskTypeProjectPlanCode {
			_ = st.ApplyReviewPass(ctx, task.ID)
			if task.ApprovalInstanceID != "" && task.ApprovalStatus != "已通过" {
				_ = st.SetTaskArchive(ctx, task.ID, "待审批", "等待 04 项目策划审批通过")
				_ = st.AddTaskEvent(ctx, task.ID, "review", "复核通过，等待 04 审批通过后归档发布", reviewer.ID, reviewer.Name, "info", task.AttemptCount)
				emit(ctx, st, log, "agent", reviewer.ID, "task.plan_waiting_approval", "task", task.ID, task.ProjectID, map[string]any{
					"approval_instance": task.ApprovalInstanceID, "approval_status": task.ApprovalStatus,
				})
				return
			}
			if err := publishPlanTask(ctx, st, cfg, log, fm, *reviewer, task); err != nil {
				log.Warn("项目策划书发布失败", "task", task.ID, "error", err)
			}
			return
		}
		project, _ := st.GetProject(ctx, task.ProjectID)
		book, _ := st.PlaybookForProjectType(ctx, project.Type)
		if reviewRequiresPM(project, book, task.Stage) {
			_ = st.ApplyReviewPendingConfirm(ctx, task.ID, comments, round)
			_ = st.AddTaskEvent(ctx, task.ID, "review", "复核通过，等待项目经理确认", reviewer.ID, reviewer.Name, "info", task.AttemptCount)
			emit(ctx, st, log, "agent", reviewer.ID, "task.review_pending_confirmation", "task", task.ID, task.ProjectID, map[string]any{
				"round": round, "comments": comments, "reviewer": reviewer.Name,
			})
		} else {
			summary := strings.TrimSpace(task.ExecutorSummary)
			if summary == "" {
				summary = "复核通过，任务完成"
			} else {
				summary += "（复核通过）"
			}
			_ = st.ApplyReviewPass(ctx, task.ID)
			_ = st.CompleteTask(ctx, task.ID, "已完成", summary, reviewer.Name)
			_ = st.AddTaskEvent(ctx, task.ID, "review", "复核通过，任务完成", reviewer.ID, reviewer.Name, "success", task.AttemptCount)
			emit(ctx, st, log, "agent", reviewer.ID, "task.completed", "task", task.ID, task.ProjectID, map[string]any{
				"name": task.Name, "review": true, "reviewer": reviewer.Name, "summary": summary,
			})
		}
	case "返工":
		if round <= 2 {
			_ = st.ApplyReviewRework(ctx, task.ID, comments, round)
			_ = st.AddTaskEvent(ctx, task.ID, "review",
				"复核返工（第 "+strconv.Itoa(round)+" 轮），执行者重新生成", reviewer.ID, reviewer.Name, "warn", task.AttemptCount)
			emit(ctx, st, log, "agent", reviewer.ID, "task.rework_requested", "task", task.ID, task.ProjectID, map[string]any{
				"round": round, "comments": comments, "reviewer": reviewer.Name,
			})
			notifyRework(ctx, st, log, task.OwnerID, task.ID, task.Name, round, comments)
		} else {
			_ = st.ApplyReviewPendingConfirm(ctx, task.ID, comments, round)
			_ = st.AddTaskEvent(ctx, task.ID, "review", "复核两次未通过，等待项目经理确认", reviewer.ID, reviewer.Name, "warn", task.AttemptCount)
			emit(ctx, st, log, "agent", reviewer.ID, "task.review_escalated", "task", task.ID, task.ProjectID, map[string]any{
				"round": round, "comments": comments, "reviewer": reviewer.Name,
			})
		}
	default:
		_ = st.ApplyReviewPendingConfirm(ctx, task.ID, comments, round)
		_ = st.AddTaskEvent(ctx, task.ID, "review", "复核未通过，等待项目经理确认", reviewer.ID, reviewer.Name, "warn", task.AttemptCount)
		emit(ctx, st, log, "agent", reviewer.ID, "task.review_escalated", "task", task.ID, task.ProjectID, map[string]any{
			"round": round, "comments": comments, "reviewer": reviewer.Name,
		})
	}
	log.Info("复核完成", "task", task.ID, "verdict", verdict, "round", round, "tokens", usage.PromptTokens+usage.CompletionTokens)
}

func reviewRequiresPM(project *store.Project, book *store.Playbook, stage string) bool {
	if project == nil {
		return true
	}
	if project.RiskFlag == "高风险" {
		return true
	}
	if book != nil {
		var policy struct {
			CriticalStages []string `json:"critical_stages"`
		}
		if json.Unmarshal(book.GatePolicy, &policy) == nil {
			for _, s := range policy.CriticalStages {
				if s == stage {
					return true
				}
			}
		}
	}
	return false
}

func publishPlanTask(
	ctx context.Context, st *store.Store, cfg config.Config, log *slog.Logger,
	fm *filemanage.Client, agent store.Actor, task *store.BoardTask,
) error {
	project, err := st.GetProject(ctx, task.ProjectID)
	if err != nil || project == nil {
		return fmt.Errorf("项目不存在")
	}
	art, err := st.LatestArtifact(ctx, task.ID, task.AttemptCount)
	if err != nil || art == nil || len(art.Content) == 0 {
		return fmt.Errorf("没有找到策划书草稿")
	}
	doc, err := plandoc.ParseBytes(art.Content)
	if err != nil {
		return fmt.Errorf("策划书草稿无法解析：%w", err)
	}
	parsed, _ := json.Marshal(doc)

	if project.ContractInstanceID == "" {
		if err := st.SaveProjectPlan(ctx, store.ProjectPlanInput{
			ProjectID: task.ProjectID, TaskID: task.ID, FileName: art.Name,
			ContentType: art.ContentType, SizeBytes: int64(len(art.Content)),
			Content: art.Content, Parsed: parsed, UploadedBy: task.OwnerID,
		}); err != nil {
			return fmt.Errorf("保存策划书失败：%w", err)
		}
		if err := applyPlan(ctx, st, task.ProjectID, doc); err != nil {
			return err
		}
		_ = st.DeleteArtifactBlob(ctx, findArtifactID(art))
		_ = st.SetTaskArchive(ctx, task.ID, "平台存储", "平台自建项目，未归档到文件管理")
		_ = st.ApplyReviewPass(ctx, task.ID)
		_ = st.CompleteTask(ctx, task.ID, "已完成", "项目策划书已保存到平台并回填项目", agent.Name)
		emit(ctx, st, log, "agent", agent.ID, "task.completed", "task", task.ID, task.ProjectID, map[string]any{
			"name": task.Name, "stage": task.Stage, "owner_id": task.OwnerID,
			"task_type_code": task.TaskTypeCode, "summary": "项目策划书已保存到平台并回填项目",
			"plan": true,
		})
		return nil
	}

	if !fm.Enabled() {
		return markArchiveFailed(ctx, st, log, task, "文件管理未配置，无法归档")
	}
	fmProject, err := fm.ProjectByInstance(ctx, project.ContractInstanceID)
	if err != nil {
		return markArchiveFailed(ctx, st, log, task, "文件管理项目未就绪："+err.Error())
	}
	uploaded, err := fm.Upload(ctx, fmProject.ID, "立项与策划", art.Name, task.OwnerName, bytes.NewReader(art.Content))
	if err != nil {
		return markArchiveFailed(ctx, st, log, task, "上传文件管理失败："+err.Error())
	}
	if err := st.SavePublishedPlan(ctx, task.ProjectID, task.ID, art.Name, art.ContentType,
		int64(len(art.Content)), parsed, uploaded.ID, task.OwnerID); err != nil {
		return markArchiveFailed(ctx, st, log, task, "保存策划书台账失败："+err.Error())
	}
	if err := applyPlan(ctx, st, task.ProjectID, doc); err != nil {
		return markArchiveFailed(ctx, st, log, task, "回填项目失败："+err.Error())
	}
	_ = st.SetArtifactFMFileID(ctx, findArtifactID(art), uploaded.ID, "立项与策划")
	_ = st.DeleteTaskArtifactBlobs(ctx, task.ID)
	_ = st.SetTaskArchive(ctx, task.ID, "已归档", "")
	_ = st.ApplyReviewPass(ctx, task.ID)
	_ = st.CompleteTask(ctx, task.ID, "已完成", "项目策划书已归档到文件管理并回填阶段计划与预算", agent.Name)
	_ = st.AddTaskEvent(ctx, task.ID, "plan", "策划书已归档到文件管理，本地暂存已删除", agent.ID, agent.Name, "success", task.AttemptCount)
	emit(ctx, st, log, "agent", agent.ID, "task.completed", "task", task.ID, task.ProjectID, map[string]any{
		"name": task.Name, "stage": task.Stage, "owner_id": task.OwnerID,
		"task_type_code": task.TaskTypeCode,
		"summary":        "项目策划书已归档到文件管理并回填阶段计划与预算",
		"plan":           true, "file_id": uploaded.ID,
	})
	emit(ctx, st, log, "agent", agent.ID, "task.plan_published", "task", task.ID, task.ProjectID, map[string]any{
		"file_id": uploaded.ID, "file_name": art.Name, "fm_project": fmProject.ID,
	})
	notifyArchiveResult(ctx, st, log, task, "已归档", "项目策划书已归档到文件管理")
	log.Info("项目策划书已发布", "task", task.ID, "file", uploaded.ID)
	return nil
}

func markArchiveFailed(ctx context.Context, st *store.Store, log *slog.Logger, task *store.BoardTask, message string) error {
	_ = st.SetTaskArchive(ctx, task.ID, "待归档", message)
	_ = st.AddTaskEvent(ctx, task.ID, "plan", "归档失败，草稿已保留："+message, "", "系统", "warn", task.AttemptCount)
	notifyArchiveResult(ctx, st, log, task, "待归档", message)
	emit(ctx, st, log, "system", "", "task.archive_failed", "task", task.ID, task.ProjectID, map[string]any{
		"error": message,
	})
	return fmt.Errorf("%s", message)
}

func notifyArchiveResult(ctx context.Context, st *store.Store, log *slog.Logger, task *store.BoardTask, status, message string) {
	managers, _ := st.ProjectManagerIDs(ctx, task.ProjectID)
	recipients := append([]string{task.OwnerID}, managers...)
	for _, uid := range uniqueStrings(recipients) {
		_, _ = st.CreateNotification(ctx, uid, "plan_archive",
			"项目策划书"+status+"："+task.Name, message, "/tasks/"+task.ID, "plan_archive:"+task.ID+":"+status)
	}
}

func applyPlan(ctx context.Context, st *store.Store, projectID string, doc *plandoc.Document) error {
	apply := store.PlanApplyFromDoc(*doc)
	if len(apply.Milestones) == 0 && apply.Budget == nil && apply.PlanStart == nil {
		return fmt.Errorf("策划书没有可回填的计划或预算")
	}
	if _, err := st.ApplyProjectPlan(ctx, projectID, apply); err != nil {
		return fmt.Errorf("回填项目失败：%w", err)
	}
	return nil
}

func findArtifactID(art *store.ArtifactDetail) string {
	return art.ID
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func notifyRework(ctx context.Context, st *store.Store, log *slog.Logger, userID, taskID, taskName string, round int, comments string) {
	if userID == "" {
		return
	}
	_, _ = st.CreateNotification(ctx, userID, "task_rework",
		fmt.Sprintf("复核退回返工：%s（第 %d 轮）", taskName, round), truncate(comments, 500),
		"/tasks/"+taskID, fmt.Sprintf("task_rework:%s:%d", taskID, round))
}

func notifyUsers(ctx context.Context, st *store.Store, log *slog.Logger,
	userIDs []string, kind, title, body, link, key string) {
	seen := map[string]bool{}
	for _, userID := range userIDs {
		if userID == "" || seen[userID] {
			continue
		}
		seen[userID] = true
		if _, err := st.CreateNotification(ctx, userID, kind, title, body, link, key); err != nil {
			log.Warn("写站内通知失败", "user", userID, "kind", kind, "error", err)
		}
	}
}

// safeFileName 去掉文件名里的非法字符。
func safeFileName(name string) string {
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "", "?", "", "\"", "", "<", "", ">", "", "|", "-")
	return strings.TrimSpace(replacer.Replace(name))
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func emit(
	ctx context.Context, st *store.Store, log *slog.Logger,
	actorType, actorID, typ, aggregateType, aggregateID, projectID string, payload map[string]any,
) {
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte("{}")
	}
	if err := st.EmitEvent(ctx, store.EventInput{
		Type: typ, AggregateType: aggregateType, AggregateID: aggregateID,
		ProjectID: projectID, ActorType: actorType, ActorID: actorID, Payload: raw,
	}); err != nil {
		log.Warn("写入领域事件失败", "type", typ, "aggregate", aggregateID, "error", err)
	}
}

func newLogger(level string) *slog.Logger {
	var lv slog.Level
	switch strings.ToUpper(level) {
	case "DEBUG":
		lv = slog.LevelDebug
	case "WARN":
		lv = slog.LevelWarn
	case "ERROR":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lv}))
}
