// Command runner 是平台执行器：按执行者身份认领任务，按任务类型加载技能模板执行。
//
// 当前支持 output_kind = docx_plan（项目策划书）和 markdown（通用文本）。
// 复核、审批、归档失败重试也在 runner 内完成。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/deposit"
	"nwbd-dev-workstation/internal/model"
	"nwbd-dev-workstation/internal/nextcloud"
	"nwbd-dev-workstation/internal/plandoc"
	"nwbd-dev-workstation/internal/sandbox"
	"nwbd-dev-workstation/internal/skills"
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
	if n, err := st.FailAllActiveRuns(ctx, "runner 重启，结束残留执行"); err != nil {
		log.Warn("清理残留执行记录失败", "error", err)
	} else if n > 0 {
		log.Warn("已清理残留执行记录", "count", n)
	}
	if n, err := st.ResetRunningTaskAssist(ctx); err != nil {
		log.Warn("重置残留辅助任务失败", "error", err)
	} else if n > 0 {
		log.Warn("已重置残留辅助任务", "count", n)
	}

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

	dav := nextcloud.New(nextcloud.Config{
		BaseURL: cfg.NextcloudBase, User: cfg.NextcloudUser, Password: cfg.NextcloudPassword,
		Root: cfg.NextcloudRoot, Timeout: cfg.NextcloudTimeout,
	})
	if dav.Enabled() {
		deposit.Configure(&deposit.Depositor{Store: st, DAV: dav, Cfg: cfg, Log: log})
	}
	skillClient := skills.NewClient(cfg.SkillsBase, cfg.SkillsToken, cfg.SkillsTimeout)
	sandboxRunner := sandbox.NewRunner(sandbox.Config{
		Enabled:   cfg.SandboxEnabled,
		Image:     cfg.SandboxImage,
		WorkRoot:  cfg.SandboxWorkDir,
		Network:   cfg.SandboxNetwork,
		Memory:    cfg.SandboxMemory,
		CPUs:      cfg.SandboxCPUs,
		Timeout:   cfg.SandboxTimeout,
		ExtraHost: cfg.SandboxExtraHost,
	})
	deps := &skillDeps{cfg: cfg, skills: skillClient, sandbox: sandboxRunner}
	interval := time.Duration(cfg.RunnerIntervalSeconds) * time.Second
	if interval < time.Second {
		interval = 5 * time.Second
	}
	log.Info("平台执行 runner 已启动", "executors", len(executors), "interval", interval,
		"skills", cfg.SkillsBase,
		"sandbox", cfg.SandboxEnabled, "sandbox_image", cfg.SandboxImage)

	var wg sync.WaitGroup
	for i := range executors {
		agent := executors[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			executorLoop(ctx, st, cfg, log, deps, agent, reviewer, interval)
		}()
	}

	if cfg.SandboxEnabled {
		wg.Add(1)
		go func() {
			defer wg.Done()
			chatLoop(ctx, st, deps, log, interval)
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			assistLoop(ctx, st, deps, log, interval)
		}()
	}

	// 每天定时清理已退出的沙箱孤儿容器（无条件挂载：沙箱被禁用后遗留的孤儿也要能清）
	wg.Add(1)
	go func() {
		defer wg.Done()
		reapLoop(ctx, sandboxRunner, cfg.SandboxReapAt, log)
	}()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if reviewer != nil {
			if task, err := st.ClaimReviewTask(ctx, reviewer.ID); err != nil {
				log.Error("认领复核任务失败", "error", err)
			} else if task != nil {
				// 复核也可能在跑：任务被中止时一并停掉
				reviewCtx, cancelReview := context.WithCancel(ctx)
				stopWatch := watchExecutionCancel(reviewCtx, st, log, task.ID, cancelReview)
				reviewTask(reviewCtx, st, cfg, log, deps, reviewer, task)
				stopWatch()
				cancelReview()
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
	deps *skillDeps, agent store.Actor, reviewer *store.Actor, interval time.Duration,
) {
	modelName := agent.ModelName
	if strings.TrimSpace(modelName) == "" {
		modelName = cfg.ModelName
	}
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

		// 负责人确认后的产出：后台异步上传到文件管理。
		if up, err := st.ClaimArtifactUpload(ctx); err != nil {
			log.Error("认领产出上传失败", "error", err)
		} else if up != nil {
			uploadConfirmedArtifact(ctx, st, log, up)
			continue
		}

		// 先拿到空闲槽位再认领，避免把任务领回来排队。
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

		task, err := st.ClaimAgentTask(ctx, agent.ID, cfg.SandboxTimeout+15*time.Minute)
		if err != nil {
			<-sem
			log.Error("认领任务失败", "agent", agent.Name, "error", err)
		} else if task == nil {
			<-sem
		} else {
			// 每次认领重新读执行者配置，改名和换模型立即生效。
			executor := agent
			if fresh, err := st.AgentByID(ctx, agent.ID); err == nil && fresh != nil {
				executor = *fresh
			}
			client := model.New(cfg.ModelBaseURL, cfg.ModelKey(), modelNameFor(executor, cfg), cfg.ModelTimeout, cfg.ModelTLS12)
			go func(task *store.BoardTask, executor store.Actor) {
				defer func() { <-sem }()
				taskCtx, cancel := context.WithCancel(ctx)
				defer cancel()
				stopWatch := watchExecutionCancel(taskCtx, st, log, task.ID, cancel)
				defer stopWatch()
				runTask(taskCtx, st, log, client, deps, &executor, reviewer, task)
			}(task, executor)
			continue
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func modelNameFor(agent store.Actor, cfg config.Config) string {
	if name := strings.TrimSpace(agent.ModelName); name != "" {
		return name
	}
	return cfg.ModelName
}

func runTask(
	ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client,
	deps *skillDeps, agent, reviewer *store.Actor, task *store.BoardTask,
) {
	// 绑了技能就走沙箱；没绑就按任务名称/描述让模型做，产出 Markdown。
	if len(task.Skills) > 0 {
		runSkillTask(ctx, st, deps, log, agent, reviewer, task)
		return
	}
	runGenericTask(ctx, st, deps, log, client, agent, reviewer, task)
}

// watchExecutionCancel 轮询任务是否已被系统中止（前置依赖变更导致废弃）。
// 一旦中止就取消本地执行上下文，让沙箱容器被 kill、执行立刻停住。
func watchExecutionCancel(
	ctx context.Context, st *store.Store, log *slog.Logger,
	taskID string, cancel context.CancelFunc,
) func() {
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				cancelled, err := st.ExecutionCancelled(ctx, taskID)
				if err != nil {
					log.Warn("检查任务中止标记失败", "task", taskID, "error", err)
					continue
				}
				if cancelled {
					log.Info("任务已被中止，停止本地执行", "task", taskID)
					cancel()
					return
				}
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }
}

// bgContext 执行上下文取消后的收尾用独立上下文，否则写库会跟着失败。
func bgContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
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
		case "研发":
			memberCount["开发"]++
		case "测试":
			memberCount["测试"]++
		case "UI":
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

func planContentChecks(doc *plandoc.Document, project *store.Project, milestones []store.Milestone, skippedStages map[string]bool) []string {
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
		if skippedStages[m.Stage] {
			continue
		}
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
	// 任务已被废弃（前置依赖变更中止）：只结束执行记录，不再写失败状态和事件
	bg, cancelBG := bgContext()
	if t, err := st.GetTask(bg, task.ID); err == nil && t != nil && t.Status == "已废弃" {
		_ = st.FinishRun(bg, runID, "取消", 0, 0, 0, "任务已废弃，执行已中止")
		cancelBG()
		log.Info("任务已废弃，跳过失败收尾", "task", task.ID, "run", runID)
		return
	}
	cancelBG()
	_ = st.FinishRun(ctx, runID, "失败", 0, 0, 0, message)
	_ = st.DeferAgentTask(ctx, task.ID, message)
	_ = st.AddTaskEvent(ctx, task.ID, "run", "平台执行失败："+message, agent.ID, agent.Name, "warn", task.AttemptCount)
	emit(ctx, st, log, "agent", agent.ID, "task.execution_failed", "task", task.ID, task.ProjectID, map[string]any{
		"run_id": runID, "executor": agent.Name, "error": message,
	})
	log.Warn("平台执行失败", "task", task.ID, "run", runID, "error", message)
}

// reviewTask 复核者对照验收标准和产出给结论。
func reviewTask(ctx context.Context, st *store.Store, cfg config.Config, log *slog.Logger, deps *skillDeps, reviewer *store.Actor, task *store.BoardTask) {
	runID, err := st.StartRun(ctx, store.RunInput{
		TaskID: task.ID, Attempt: task.AttemptCount, ExecutorActorID: reviewer.ID,
		ModelProvider: "opencode-go", ModelName: cfg.ModelName, Kind: "reviewer",
	})
	if err != nil {
		log.Error("创建复核记录失败", "task", task.ID, "error", err)
		_ = st.DeferReview(ctx, task.ID)
		return
	}
	stopHeartbeat := startRunHeartbeat(ctx, st, runID)
	defer stopHeartbeat()
	art, err := st.LatestArtifact(ctx, task.ID, task.AttemptCount)
	if err != nil {
		_ = st.FinishRun(ctx, runID, "失败", 0, 0, 0, "读取产出失败："+err.Error())
		_ = st.DeferReview(ctx, task.ID)
		log.Error("读取复核产出失败", "task", task.ID, "error", err)
		return
	}
	_ = st.UpdateRunProgress(ctx, runID, "复核产出中")
	if art == nil || len(art.Content) == 0 {
		evidence, _ := json.Marshal(map[string]any{"checks": []string{"没有找到可复核的产出"}})
		applyReviewOutcome(ctx, st, cfg, log, deps, reviewer, task, runID, "返工",
			"没有找到可复核的产出，请执行者重新生成。", evidence, model.Usage{})
		return
	}

	var content string
	checks := []string{}
	skippedStagesNote := ""
	var hits []store.KnowledgeHit
	if task.TaskTypeCode == store.TaskTypeProjectPlanCode {
		doc, err := plandoc.ParseBytes(art.Content)
		if err != nil {
			evidence, _ := json.Marshal(map[string]any{"checks": []string{"项目策划书无法解析"}})
			applyReviewOutcome(ctx, st, cfg, log, deps, reviewer, task, runID, "返工",
				"项目策划书无法被模板解析，请重新生成。", evidence, model.Usage{})
			return
		}
		content = doc.PlainText()
		if project, err := st.GetProject(ctx, task.ProjectID); err == nil && project != nil {
			milestones, _ := st.ListMilestones(ctx, task.ProjectID)
			skippedStages := map[string]bool{}
			if snap, snapErr := st.ProjectConfigSnapshot(ctx, task.ProjectID); snapErr != nil {
				log.Warn("读取项目配置阶段失败，按全部里程碑复核策划书", "task", task.ID, "error", snapErr)
			} else if snap != nil {
				for _, stage := range snap.SkippedStages {
					skippedStages[stage] = true
				}
				if len(snap.SkippedStages) > 0 {
					skippedStagesNote = "\n\n## 项目配置跳过阶段\n以下阶段已按项目配置跳过，项目策划书不应写入，复核时不得要求补齐：" +
						strings.Join(snap.SkippedStages, "、") + "\n项目配置有效阶段：" + strings.Join(snap.Stages, "、") + "\n"
				}
			}
			checks = planContentChecks(doc, project, milestones, skippedStages)
		}
	} else if strings.HasSuffix(strings.ToLower(art.Name), ".pptx") {
		text, err := pptxPlainText(art.Content)
		if err != nil {
			evidence, _ := json.Marshal(map[string]any{"checks": []string{"PPT 无法解析：" + err.Error()}})
			applyReviewOutcome(ctx, st, cfg, log, deps, reviewer, task, runID, "返工",
				"PPT 文件无法解析，请重新生成。", evidence, model.Usage{})
			return
		}
		content = text
		if qa := qaFromMeta(art.Meta); qa != "" {
			content += "\n\n## 技能自检（qa.md）\n" + qa
		}
		hits, _ = st.SearchKnowledge(ctx, task.ProjectID, task.Name+" "+task.Stage, 5)
	} else if strings.HasSuffix(strings.ToLower(art.Name), ".docx") {
		text, err := plandoc.PlainTextBytes(art.Content)
		if err != nil || strings.TrimSpace(text) == "" {
			evidence, _ := json.Marshal(map[string]any{"checks": []string{"Word 正文无法解析"}})
			applyReviewOutcome(ctx, st, cfg, log, deps, reviewer, task, runID, "返工",
				"Word 文件无法解析出正文，请重新生成。", evidence, model.Usage{})
			return
		}
		content = text
		if qa := qaFromMeta(art.Meta); qa != "" {
			content += "\n\n## 技能自检（qa.md）\n" + qa
		}
		hits, _ = st.SearchKnowledge(ctx, task.ProjectID, task.Name+" "+task.Stage, 5)
	} else if strings.HasSuffix(strings.ToLower(art.Name), ".xlsx") {
		text, err := xlsxToText(art.Content)
		if err != nil {
			evidence, _ := json.Marshal(map[string]any{"checks": []string{"Excel 无法解析：" + err.Error()}})
			applyReviewOutcome(ctx, st, cfg, log, deps, reviewer, task, runID, "返工",
				"Excel 文件无法解析出表格内容，请重新生成。", evidence, model.Usage{})
			return
		}
		content = text
		if qa := qaFromMeta(art.Meta); qa != "" {
			content += "\n\n## 技能自检（qa.md）\n" + qa
		}
		hits, _ = st.SearchKnowledge(ctx, task.ProjectID, task.Name+" "+task.Stage, 5)
	} else {
		content = string(art.Content)
		hits, _ = st.SearchKnowledge(ctx, task.ProjectID, task.Name+" "+task.Stage, 5)
	}
	if len(checks) > 0 {
		evidence, _ := json.Marshal(map[string]any{"checks": checks})
		applyReviewOutcome(ctx, st, cfg, log, deps, reviewer, task, runID, "返工",
			"确定性检查未通过："+strings.Join(checks, "；")+"。", evidence, model.Usage{})
		return
	}

	projectContext, _ := buildProjectContext(ctx, st, task)
	projectContext += skippedStagesNote
	inputContext := skillInputContext(ctx, st, task.ID)
	reviewerModel := reviewer.ModelName
	if fresh, err := st.AgentByID(ctx, reviewer.ID); err == nil && fresh != nil && strings.TrimSpace(fresh.ModelName) != "" {
		reviewerModel = fresh.ModelName
	}
	if strings.TrimSpace(reviewerModel) == "" {
		reviewerModel = cfg.ModelName
	}
	client := model.New(cfg.ModelBaseURL, cfg.ModelKey(), reviewerModel, cfg.ModelTimeout, cfg.ModelTLS12)
	_ = st.UpdateRunProgress(ctx, runID, "复核结论生成中")
	verdict, comments, evidence, usage, err := reviewContentInChunks(ctx, client, runID, task, content, checks, hits, projectContext, inputContext)
	if err != nil {
		_ = st.FinishRun(ctx, runID, "失败", 0, 0, 0, err.Error())
		_ = st.DeferReview(ctx, task.ID)
		log.Warn("复核调用模型失败", "task", task.ID, "error", err)
		return
	}
	applyReviewOutcome(ctx, st, cfg, log, deps, reviewer, task, runID, verdict, comments, evidence, usage)
}

// reviewContentInChunks 对长文档分段复核：每段只判断本段内容，避免因上下文截断误判缺章。
func reviewContentInChunks(
	ctx context.Context, client *model.Client, runID string, task *store.BoardTask,
	content string, checks []string, hits []store.KnowledgeHit, projectContext, inputContext string,
) (string, string, []byte, model.Usage, error) {
	const chunkRunes = 28000
	runes := []rune(content)
	chunks := make([]string, 0, len(runes)/chunkRunes+1)
	for start := 0; start < len(runes); start += chunkRunes {
		end := start + chunkRunes
		if end > len(runes) {
			end = len(runes)
		}
		chunks = append(chunks, string(runes[start:end]))
	}
	if len(chunks) == 0 {
		chunks = []string{""}
	}

	var usage model.Usage
	verdict := "通过"
	comments := make([]string, 0, len(chunks))
	chunkVerdicts := make([]string, 0, len(chunks))
	for i, chunk := range chunks {
		note := ""
		if len(chunks) > 1 {
			note = fmt.Sprintf("\n\n注意：这是全文第 %d/%d 段，只审查本段内容；未出现在本段的章节在其他段中，不要因为本段看不到就判缺章。结构完整性由平台另行检查。\n", i+1, len(chunks))
		}
		result, err := client.Chat(ctx, runID, []model.Message{
			{Role: "system", Content: reviewSystemPrompt},
			{Role: "user", Content: reviewUserPrompt(task, note+chunk, checks, nil, hits, projectContext, inputContext)},
		}, 16384)
		if err != nil {
			return "", "", nil, usage, err
		}
		usage.PromptTokens += result.Usage.PromptTokens
		usage.CompletionTokens += result.Usage.CompletionTokens
		usage.CostUSD += result.Usage.CostUSD
		usage.AllowanceUSD += result.Usage.AllowanceUSD
		v, c, _ := parseReview(result.Content)
		chunkVerdicts = append(chunkVerdicts, v)
		if v != "通过" {
			verdict = "返工"
		}
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if len(chunks) > 1 {
			c = fmt.Sprintf("第 %d 段：%s", i+1, c)
		}
		comments = append(comments, c)
	}
	if len(comments) == 0 {
		comments = append(comments, "分段复核未发现必须修改的问题。")
	}
	evidence, _ := json.Marshal(map[string]any{"chunks": len(chunks), "chunk_verdicts": chunkVerdicts})
	return verdict, strings.Join(comments, "\n"), evidence, usage, nil
}

const reviewSystemPrompt = `你是独立复核者，负责检查执行者的产出是否满足验收标准。
只根据给出的任务、验收标准、生成时的项目数据、项目资料和产出判断，不要臆测。
生成时的项目数据是执行者当时看到的事实来源，其中的日期、里程碑、状态、风险都可以作为依据，但产出不得与之矛盾。
如果产出使用了 [K1] 这样的引用，核对项目资料是否支持；没有依据的内容视为编造，判返工。
产出里的 [K#] 编号必须在给出的资料中存在，找不到就是无效引用，判返工。
SRC-xx、Q-xx、合同条款等编号来自报告的分析依据和本次补充输入，能在这些内容中找到即为有效，不要要求它们出现在 [K#] 资料中。
只输出 JSON，不要代码围栏：
{"verdict":"通过"或"返工","comments":"给执行者的具体意见","evidence":{"key_points":["..."]}}
如果产出缺章节、数据与事实不符、或明显编造，必须判返工。
comments 必须分条：每条一行，以 "1. "、"2. " 开头，每条不超过 80 字，按严重程度排序；
判返工时逐条列出必须修改的问题；判通过时列出 1-3 条通过依据；不要写成一整段。`

func reviewUserPrompt(task *store.BoardTask, content string, checks []string, refs []store.KnowledgeRef, extraHits []store.KnowledgeHit, projectContext, inputContext string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "任务：%s\n阶段：%s\n", task.Name, task.Stage)
	if len(checks) > 0 {
		fmt.Fprintf(&b, "确定性检查问题：%s\n", strings.Join(checks, "；"))
	}
	if task.TaskTypeCode == store.TaskTypeProjectPlanCode {
		b.WriteString("\n注意：项目策划书是新编制的计划，进度日期、人员投入和经费分解属于待批准的提案；" +
			"只要阶段完整、顺序合理、与合同期/合同额不矛盾，不应以「项目数据里没有这些日期」为由判返工。\n")
		b.WriteString("进度计划严格按项目配置的有效阶段编制；项目配置跳过的阶段不应写入，也不得要求补齐或要求与全部里程碑数量一致。\n")
		b.WriteString("合同初稿没有技术指标时，「指标要求」允许留空或只写合同范围，不要因此判返工。\n")
	}
	if len(task.Skills) > 0 {
		b.WriteString("\n注意：这是技能生成的交付文件，正文是从文件里自动抽取的文字（PPT 为每页文字），" +
			"另附技能自检结果。核对章节结构、页数与验收标准是否一致，事实是否与项目数据矛盾，" +
			"是否残留「占位/待补/TODO」等未完成内容；不要因为看不到图片或样式而判返工。\n")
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
	if strings.TrimSpace(inputContext) != "" {
		b.WriteString("\n本次补充输入（用于核对报告引用的 SRC／Q 编号）：\n")
		b.WriteString(truncate(inputContext, 16000))
		b.WriteString("\n")
	}
	limit := 20000
	if len(task.Skills) > 0 {
		// 技能交付物通常较长，给足正文避免复核只看到前几章。
		limit = 60000
	}
	fmt.Fprintf(&b, "\n产出：\n%s\n", truncate(content, limit))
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
	// 模型偶尔输出结构不完整的 JSON（如多一个 ]），退回按字段抽取，避免把整段 JSON 当复核意见。
	if verdict, comments, ok := extractReviewFields(text); ok {
		return verdict, comments, []byte("{}")
	}
	if strings.Contains(text, "通过") && !strings.Contains(text, "返工") {
		return "通过", text, []byte("{}")
	}
	return "返工", text, []byte("{}")
}

var (
	reviewVerdictRe  = regexp.MustCompile(`"verdict"\s*:\s*"([^"]*)"`)
	reviewCommentsRe = regexp.MustCompile(`"comments"\s*:\s*"((?:\\.|[^"\\])*)"`)
)

// skillInputContext 读取最近一轮已提交的补充输入文本，供复核核对报告中的 SRC／Q 引用。
func skillInputContext(ctx context.Context, st *store.Store, taskID string) string {
	reqs, err := st.ListSkillInputRequests(ctx, taskID)
	if err != nil {
		return ""
	}
	var picked *store.SkillInputRequest
	for i := range reqs {
		if reqs[i].Status == "已提交" {
			picked = &reqs[i]
			break
		}
	}
	if picked == nil {
		return ""
	}
	var b strings.Builder
	for _, f := range picked.Files {
		if f.Deleted || f.SizeBytes > 8<<20 {
			continue
		}
		ext := strings.ToLower(filepath.Ext(f.Name))
		if ext != ".docx" && ext != ".md" && ext != ".txt" {
			continue
		}
		full, err := st.GetSkillInputFile(ctx, f.ID)
		if err != nil || full == nil || len(full.Content) == 0 {
			continue
		}
		text := string(full.Content)
		if ext == ".docx" {
			if parsed, parseErr := plandoc.PlainTextBytes(full.Content); parseErr == nil {
				text = parsed
			}
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		fmt.Fprintf(&b, "### %s\n%s\n", f.Name, text)
	}
	return truncate(b.String(), 16000)
}

// extractReviewFields 从结构损坏的 JSON 文本中按字段抽取结论和意见。
func extractReviewFields(text string) (string, string, bool) {
	vm := reviewVerdictRe.FindStringSubmatch(text)
	cm := reviewCommentsRe.FindStringSubmatch(text)
	if vm == nil && cm == nil {
		return "", "", false
	}
	verdict := "返工"
	if len(vm) > 1 && strings.Contains(vm[1], "通过") {
		verdict = "通过"
	}
	comments := ""
	if len(cm) > 1 {
		if err := json.Unmarshal([]byte(`"`+cm[1]+`"`), &comments); err != nil {
			comments = cm[1]
		}
	}
	comments = strings.TrimSpace(comments)
	if comments == "" {
		return "", "", false
	}
	return verdict, comments, true
}

func applyReviewOutcome(
	ctx context.Context, st *store.Store, cfg config.Config, log *slog.Logger,
	deps *skillDeps, reviewer *store.Actor, task *store.BoardTask, runID, verdict, comments string,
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
		_ = st.ApplyReviewPass(ctx, task.ID)
		_ = st.MarkArtifactsPendingConfirm(ctx, task.ID, task.AttemptCount)
		_ = st.AddTaskEvent(ctx, task.ID, "review", "复核通过，产出待负责人确认", reviewer.ID, reviewer.Name, "success", task.AttemptCount)
		emit(ctx, st, log, "agent", reviewer.ID, "task.review_passed", "task", task.ID, task.ProjectID, map[string]any{
			"round": round, "reviewer": reviewer.Name,
		})
		return
	case "返工":
		if len(task.Skills) > 0 {
			// 技能任务每次重跑要几十分钟，先转人工确认，由项目经理决定重跑还是接受。
			_ = st.ApplyReviewPendingConfirm(ctx, task.ID, comments, round)
			_ = st.AddTaskEvent(ctx, task.ID, "review", "复核未通过，等待项目经理确认", reviewer.ID, reviewer.Name, "warn", task.AttemptCount)
			emit(ctx, st, log, "agent", reviewer.ID, "task.review_escalated", "task", task.ID, task.ProjectID, map[string]any{
				"round": round, "comments": comments, "reviewer": reviewer.Name, "skill": true,
			})
			notifyRework(ctx, st, log, task.OwnerID, task.ID, task.Name, round, comments)
			break
		}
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

// publishTask 按任务类型分派发布：项目策划走策划书发布，其余走通用产出归档。
func publishTask(ctx context.Context, st *store.Store, deps *skillDeps, log *slog.Logger, agent store.Actor, task *store.BoardTask) {
	if task.TaskTypeCode == store.TaskTypeProjectPlanCode && isPlanArtifact(ctx, st, task) {
		if err := publishPlanTask(ctx, st, deps.cfg, log, agent, task); err != nil {
			log.Warn("项目策划书发布失败", "task", task.ID, "error", err)
		}
		return
	}
	if err := publishArtifactTask(ctx, st, deps, log, agent, task); err != nil {
		log.Warn("产出归档失败", "task", task.ID, "error", err)
	}
}

// isPlanArtifact 判断待归档产出是不是策划书 docx（策划书要解析回填项目）。
func isPlanArtifact(ctx context.Context, st *store.Store, task *store.BoardTask) bool {
	art, err := st.LatestArtifact(ctx, task.ID, task.AttemptCount)
	if err != nil || art == nil {
		return false
	}
	name := strings.ToLower(art.Name)
	return strings.HasSuffix(name, ".docx") && !strings.HasSuffix(name, ".pptx")
}

// archiveFileName 给归档文件加时间戳，避免文件管理同名覆盖。
// 例：项目策划.docx -> 项目策划_20261207143015.docx
func archiveFileName(name string) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if strings.TrimSpace(base) == "" {
		base = "项目策划"
	}
	return fmt.Sprintf("%s_%s%s", base, time.Now().Format("20060102150405"), ext)
}

func publishPlanTask(
	ctx context.Context, st *store.Store, cfg config.Config, log *slog.Logger,
	agent store.Actor, task *store.BoardTask,
) error {
	project, err := st.GetProject(ctx, task.ProjectID)
	if err != nil || project == nil {
		return fmt.Errorf("项目不存在")
	}
	if strings.TrimSpace(project.ContractInstanceID) != "" {
		if strings.TrimSpace(task.ApprovalInstanceID) == "" {
			_ = st.SetTaskArchive(ctx, task.ID, "待发起", "等待部门经理发起 04 项目策划审批")
			return nil
		}
		if task.ApprovalStatus != "已通过" {
			_ = st.SetTaskArchive(ctx, task.ID, "待审批", "等待 04 项目策划审批通过")
			return nil
		}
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

	dep := deposit.Active()
	if dep == nil {
		return markArchiveFailed(ctx, st, log, task, "未配置 Nextcloud 服务账号，无法归档")
	}
	archiveName := archiveFileName(art.Name)
	filePath, err := dep.Put(ctx, project, "立项与策划", archiveName, art.Content)
	if err != nil {
		return markArchiveFailed(ctx, st, log, task, "上传 Nextcloud 失败："+err.Error())
	}
	if err := st.SavePublishedPlan(ctx, task.ProjectID, task.ID, archiveName, art.ContentType,
		int64(len(art.Content)), parsed, filePath, task.OwnerID); err != nil {
		return markArchiveFailed(ctx, st, log, task, "保存策划书台账失败："+err.Error())
	}
	if err := applyPlan(ctx, st, task.ProjectID, doc); err != nil {
		return markArchiveFailed(ctx, st, log, task, "回填项目失败："+err.Error())
	}
	_ = st.SetArtifactFilePath(ctx, findArtifactID(art), filePath, "立项与策划")
	_ = st.DeleteTaskArtifactBlobs(ctx, task.ID)
	_ = st.SetTaskArchive(ctx, task.ID, "已归档", "")
	_ = st.ApplyReviewPass(ctx, task.ID)
	_ = st.CompleteTask(ctx, task.ID, "已完成", "项目策划书已归档到 Nextcloud 并回填阶段计划与预算", agent.Name)
	_ = st.AddTaskEvent(ctx, task.ID, "plan", "策划书已归档到 Nextcloud，本地暂存已删除", agent.ID, agent.Name, "success", task.AttemptCount)
	emit(ctx, st, log, "agent", agent.ID, "task.completed", "task", task.ID, task.ProjectID, map[string]any{
		"name": task.Name, "stage": task.Stage, "owner_id": task.OwnerID,
		"task_type_code": task.TaskTypeCode,
		"summary":        "项目策划书已归档到 Nextcloud 并回填阶段计划与预算",
		"plan":           true, "file_path": filePath,
	})
	emit(ctx, st, log, "agent", agent.ID, "task.plan_published", "task", task.ID, task.ProjectID, map[string]any{
		"file_path": filePath, "file_name": archiveName,
	})
	notifyArchiveResult(ctx, st, log, task, "已归档", "项目策划书已归档到 Nextcloud")
	log.Info("项目策划书已发布", "task", task.ID, "path", filePath)
	return nil
}

func markArchiveFailed(ctx context.Context, st *store.Store, log *slog.Logger, task *store.BoardTask, message string) error {
	subject := "产出"
	if len(task.Skills) == 0 {
		subject = "策划书"
	}
	_ = st.SetTaskArchive(ctx, task.ID, "待归档", message)
	_ = st.AddTaskEvent(ctx, task.ID, "run", subject+"归档失败，草稿已保留："+message, "", "系统", "warn", task.AttemptCount)
	notifyArchiveResult(ctx, st, log, task, "待归档", message)
	emit(ctx, st, log, "system", "", "task.archive_failed", "task", task.ID, task.ProjectID, map[string]any{
		"error": message,
	})
	return fmt.Errorf("%s", message)
}

func notifyArchiveResult(ctx context.Context, st *store.Store, log *slog.Logger, task *store.BoardTask, status, message string) {
	// 待归档属于待办；通知只发“已归档成功”。
	if status != "已归档" {
		return
	}
	subject := "产出"
	if len(task.Skills) == 0 {
		subject = "项目策划书"
	}
	for _, uid := range uniqueStrings([]string{task.OwnerID}) {
		_, _ = st.CreateNotification(ctx, uid, "task_archive_success",
			subject+status+"："+task.Name, message, "/tasks/"+task.ID,
			"task_archive_success:"+task.ID+":"+status)
	}
}

func applyPlan(ctx context.Context, st *store.Store, projectID string, doc *plandoc.Document) error {
	apply := store.PlanApplyFromDoc(*doc)
	if len(apply.Milestones) == 0 && apply.Budget == nil && apply.PlanStart == nil && len(apply.Risks) == 0 {
		return fmt.Errorf("策划书没有可回填的计划、预算或风险")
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
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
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
