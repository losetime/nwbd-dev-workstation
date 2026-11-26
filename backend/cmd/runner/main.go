// Command runner 是平台执行器：认领由智能体执行的任务，调用模型生成产出并完成任务。
//
// M2 只接「项目周报」：一条任务由任务类型和 executor_actor_id 指定给周报执行者，
// 负责人仍是项目经理，执行记录写入 run。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/model"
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

	client := model.New(cfg.ModelBaseURL, key, cfg.ModelName, cfg.ModelTimeout, cfg.ModelTLS12)
	agent, err := st.AgentByRole(ctx, "executor")
	if err != nil {
		log.Error("读取执行者失败", "error", err)
		os.Exit(1)
	}
	if agent == nil {
		log.Error("没有启用的执行者智能体")
		os.Exit(1)
	}
	reviewer, err := st.AgentByRole(ctx, "reviewer")
	if err != nil {
		log.Error("读取复核者失败", "error", err)
		os.Exit(1)
	}

	interval := time.Duration(cfg.RunnerIntervalSeconds) * time.Second
	if interval < time.Second {
		interval = 5 * time.Second
	}
	log.Info("平台执行 runner 已启动", "agent", agent.Name, "model", cfg.ModelName, "interval", interval)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if reviewer != nil {
			if task, err := st.ClaimReviewTask(ctx, reviewer.ID); err != nil {
				log.Error("认领复核任务失败", "error", err)
			} else if task != nil {
				reviewTask(ctx, st, log, client, reviewer, task)
				continue
			}
		}
		if evalRun, err := st.ClaimEvalRun(ctx); err != nil {
			log.Error("认领评测用例失败", "error", err)
		} else if evalRun != nil {
			runEval(ctx, st, log, client, evalRun)
			continue
		}
		if task, err := st.ClaimAgentTask(ctx, agent.ID); err != nil {
			log.Error("认领任务失败", "error", err)
		} else if task != nil {
			runTask(ctx, st, log, client, agent, reviewer, task)
		}
		select {
		case <-ctx.Done():
			log.Info("平台执行 runner 已停止")
			return
		case <-ticker.C:
		}
	}
}

func runTask(ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client, agent, reviewer *store.Actor, task *store.BoardTask) {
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

	contextText, counts, refs, err := buildContext(ctx, st, task)
	if err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "读取项目数据失败："+err.Error())
		return
	}
	result, err := client.Chat(ctx, runID, []model.Message{
		{Role: "system", Content: weeklySystemPrompt},
		{Role: "user", Content: contextText + "\n\n请生成本周项目周报。"},
	}, 8192)
	if err != nil {
		finishFailure(ctx, st, log, agent, task, runID, err.Error())
		return
	}
	report, usage := result.Content, result.Usage

	fileName := safeFileName(task.Name) + ".md"
	meta, _ := json.Marshal(map[string]any{
		"refs": refs, "query": task.Name + " " + task.Stage,
		"context": truncate(contextText, 12000),
	})
	art, err := st.AddArtifactWithContent(ctx, task.ID, task.AttemptCount, "", fileName, "",
		"text/markdown; charset=utf-8", int64(len(report)), []byte(report), "", meta)
	if err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "保存产出失败："+err.Error())
		return
	}
	if err := st.IndexKnowledge(ctx, store.KnowledgeInput{
		ProjectID: task.ProjectID, SourceType: "weekly_report", SourceID: art.ID,
		Title: fileName, Content: report,
		Metadata: map[string]any{"task_id": task.ID, "run_id": runID, "stage": task.Stage},
	}); err != nil {
		log.Warn("索引周报失败", "task", task.ID, "error", err)
	}
	summary := fmt.Sprintf("平台执行者已生成本周周报：里程碑 %d 个、任务 %d 项、风险 %d 项。",
		counts.Milestones, counts.Tasks, counts.Risks)

	if reviewer != nil && task.TaskTypeCode == weeklyReportTypeCode {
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
			"model": client.ModelName(), "prompt_tokens": usage.PromptTokens,
			"completion_tokens": usage.CompletionTokens, "cost_usd": usage.CostUSD,
		})
		log.Info("平台执行完成，等待复核", "task", task.ID, "run", runID, "round", task.ReviewRounds+1)
		return
	}

	if err := st.CompleteTask(ctx, task.ID, "已完成", summary, agent.Name); err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "完成任务失败："+err.Error())
		return
	}
	_ = st.FinishRun(ctx, runID, "成功", usage.PromptTokens, usage.CompletionTokens, usage.CostUSD, "")
	_ = st.ClearAgentTask(ctx, task.ID)
	_ = st.AddTaskEvent(ctx, task.ID, "done", "平台执行者已完成："+fileName, agent.ID, agent.Name, "success", task.AttemptCount)
	emit(ctx, st, log, "agent", agent.ID, "task.completed", "task", task.ID, task.ProjectID, map[string]any{
		"name": task.Name, "executor": agent.Name, "run_id": runID, "model": client.ModelName(),
		"prompt_tokens": usage.PromptTokens, "completion_tokens": usage.CompletionTokens, "cost_usd": usage.CostUSD,
	})
	log.Info("平台执行完成", "task", task.ID, "run", runID, "tokens", usage.PromptTokens+usage.CompletionTokens, "cost_usd", usage.CostUSD)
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
func reviewTask(ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client, reviewer *store.Actor, task *store.BoardTask) {
	runID, err := st.StartRun(ctx, store.RunInput{
		TaskID: task.ID, Attempt: task.AttemptCount, ExecutorActorID: reviewer.ID,
		ModelProvider: "opencode-go", ModelName: client.ModelName(),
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
		applyReviewOutcome(ctx, st, log, reviewer, task, runID, "返工",
			"没有找到可复核的产出，请执行者重新生成。", evidence, model.Usage{})
		return
	}
	content := string(art.Content)
	meta := parseArtifactMeta(art.Meta)
	refs := meta.Refs

	checks := []string{}
	if task.TaskTypeCode == weeklyReportTypeCode {
		checks = weeklyReportChecks(task, content)
	}
	if issues := citationChecks(content, refs); len(issues) > 0 {
		checks = append(checks, issues...)
	}
	if len(checks) > 0 {
		evidence, _ := json.Marshal(map[string]any{"checks": checks})
		applyReviewOutcome(ctx, st, log, reviewer, task, runID, "返工",
			"确定性检查未通过："+strings.Join(checks, "；")+"。", evidence, model.Usage{})
		return
	}

	// 没有生成时引用记录的人工产出，用检索结果作背景，但不做编号核对。
	var extraHits []store.KnowledgeHit
	if len(refs) == 0 {
		extraHits = mustKnowledge(ctx, st, task.ProjectID, task.Name+" "+task.Stage)
	}
	result, err := client.Chat(ctx, runID, []model.Message{
		{Role: "system", Content: reviewSystemPrompt},
		{Role: "user", Content: reviewUserPrompt(task, content, checks, refs, extraHits, meta.Context)},
	}, 4096)
	if err != nil {
		_ = st.FinishRun(ctx, runID, "失败", 0, 0, 0, err.Error())
		_ = st.DeferReview(ctx, task.ID)
		log.Warn("复核调用模型失败", "task", task.ID, "error", err)
		return
	}
	verdict, comments, evidence := parseReview(result.Content)
	applyReviewOutcome(ctx, st, log, reviewer, task, runID, verdict, comments, evidence, result.Usage)
}

const reviewSystemPrompt = `你是独立复核者，负责检查执行者的产出是否满足验收标准。
只根据给出的任务、验收标准、生成时的项目数据、项目资料和产出判断，不要臆测。
生成时的项目数据是执行者当时看到的事实来源，其中的日期、里程碑、状态、风险都可以作为依据，但产出不得与之矛盾。
如果产出使用了 [K1] 这样的引用，核对项目资料是否支持；没有依据的内容视为编造，判返工。
产出里的 [K#] 编号必须在给出的资料中存在，找不到就是无效引用，判返工。
只输出 JSON，不要代码围栏：
{"verdict":"通过"或"返工","comments":"给执行者的具体意见","evidence":{"key_points":["..."]}}
如果产出缺章节、数据与事实不符、或明显编造，必须判返工。`

func reviewUserPrompt(
	task *store.BoardTask, content string, checks []string,
	refs []store.KnowledgeRef, extraHits []store.KnowledgeHit, projectContext string,
) string {
	var b strings.Builder
	fmt.Fprintf(&b, "任务：%s\n阶段：%s\n", task.Name, task.Stage)
	if len(task.Acceptance) > 0 {
		fmt.Fprintf(&b, "验收标准：\n- %s\n", strings.Join(task.Acceptance, "\n- "))
	}
	if len(checks) > 0 {
		fmt.Fprintf(&b, "确定性检查问题：%s\n", strings.Join(checks, "；"))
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
	fmt.Fprintf(&b, "\n产出：\n%s\n", truncate(content, 12000))
	return b.String()
}

type artifactMeta struct {
	Refs    []store.KnowledgeRef `json:"refs"`
	Query   string               `json:"query"`
	Context string               `json:"context"`
}

func parseArtifactMeta(meta []byte) artifactMeta {
	var m artifactMeta
	if len(meta) == 0 || json.Unmarshal(meta, &m) != nil {
		return artifactMeta{}
	}
	return m
}

var citationPattern = regexp.MustCompile(`\[(K\d+)\]`)

// citationChecks 硬校验引用编号：产出里的 [K#] 必须存在于生成时提供的资料。
func citationChecks(content string, refs []store.KnowledgeRef) []string {
	if len(refs) == 0 {
		return nil
	}
	valid := make(map[string]bool, len(refs))
	for _, ref := range refs {
		valid[ref.Ref] = true
	}
	seen := map[string]bool{}
	var invalid []string
	for _, match := range citationPattern.FindAllStringSubmatch(content, -1) {
		ref := match[1]
		if !valid[ref] && !seen[ref] {
			seen[ref] = true
			invalid = append(invalid, "["+ref+"]")
		}
	}
	if len(invalid) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("引用了不存在的项目资料 %s（本次只提供 K1–%s）",
		strings.Join(invalid, "、"), refs[len(refs)-1].Ref)}
}

func mustKnowledge(ctx context.Context, st *store.Store, projectID, query string) []store.KnowledgeHit {
	hits, err := st.SearchKnowledge(ctx, projectID, query, 5)
	if err != nil {
		return nil
	}
	return hits
}

func weeklyReportChecks(task *store.BoardTask, content string) []string {
	var issues []string
	required := []string{"本周概览", "里程碑与进度", "本周完成", "下周计划", "风险与问题", "需要协调", "数据附录"}
	for _, heading := range required {
		if !strings.Contains(content, heading) {
			issues = append(issues, "缺少章节："+heading)
		}
	}
	if len([]rune(content)) < 300 {
		issues = append(issues, "正文过短")
	}
	if task.PlanStart != nil && !strings.Contains(content, task.PlanStart.Format("2006-01-02")) {
		issues = append(issues, "缺少本周开始日期")
	}
	if task.PlanDue != nil && !strings.Contains(content, task.PlanDue.Format("2006-01-02")) {
		issues = append(issues, "缺少本周结束日期")
	}
	return issues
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

// applyReviewOutcome 落复核结论并决定：完成 / 待确认 / 返工。
func applyReviewOutcome(
	ctx context.Context, st *store.Store, log *slog.Logger,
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
			if task.OwnerID != "" {
				_, _ = st.CreateNotification(ctx, task.OwnerID, "task_rework",
					fmt.Sprintf("复核退回返工：%s（第 %d 轮）", task.Name, round),
					truncate(comments, 500), "/tasks/"+task.ID,
					fmt.Sprintf("task_rework:%s:%d", task.ID, round))
			}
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

// reviewRequiresPM 高风险项目或关键阶段需要项目经理确认复核结果。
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

type contextCounts struct {
	Milestones int
	Tasks      int
	Risks      int
}

const weeklyReportTypeCode = "TT34"

const weeklySystemPrompt = `你是诺维研发部的项目经理助理，负责写项目周报。
只根据用户给出的项目数据写，不要编造；数据不足时写「待补充」。
如果使用了「项目资料」里的内容，用 [K1]、[K2] 这样的编号标注来源。
输出 Markdown，第一行是「# 项目名 项目周报（日期范围）」，然后必须包含以下二级标题：
## 一、本周概览
## 二、里程碑与进度
## 三、本周完成
## 四、下周计划
## 五、风险与问题
## 六、需要协调
## 七、数据附录
语言简洁，面向部门经理；不要输出代码块围栏，不要重复原始数据表。`

// buildContext 汇总项目、里程碑、任务、风险和上周周报，并带回资料引用。
func buildContext(ctx context.Context, st *store.Store, task *store.BoardTask) (string, contextCounts, []store.KnowledgeRef, error) {
	counts := contextCounts{}
	var refs []store.KnowledgeRef
	project, err := st.GetProject(ctx, task.ProjectID)
	if err != nil || project == nil {
		return "", counts, nil, fmt.Errorf("读取项目失败")
	}
	milestones, err := st.ListMilestones(ctx, task.ProjectID)
	if err != nil {
		return "", counts, nil, err
	}
	tasks, err := st.ListTasks(ctx, task.ProjectID)
	if err != nil {
		return "", counts, nil, err
	}
	risks, err := st.ListRisks(ctx, task.ProjectID)
	if err != nil {
		return "", counts, nil, err
	}

	start, end := weekRange(time.Now())
	hours, _ := st.WeekProjectHours(ctx, task.ProjectID, start, end)
	last, _ := st.LatestCompletedBoardTaskByType(ctx, task.ProjectID, weeklyReportTypeCode)

	var b strings.Builder
	fmt.Fprintf(&b, "## 项目\n")
	fmt.Fprintf(&b, "- 名称：%s\n- 编号：%s\n- 类型：%s\n- 当前阶段：%s\n- 状态：%s\n",
		project.Name, project.Code, project.Type, project.CurrentStage, project.Status)
	fmt.Fprintf(&b, "- 项目经理：%s\n- 计划：%s ~ %s\n\n",
		project.Managers, fmtDate(project.PlanStart), fmtDate(project.PlanEnd))

	if strings.TrimSpace(task.ExecutorFeedback) != "" {
		fmt.Fprintf(&b, "## 上轮复核意见（本轮必须逐条修改）\n%s\n\n", truncate(task.ExecutorFeedback, 1500))
	}

	fmt.Fprintf(&b, "## 里程碑\n")
	for _, m := range milestones {
		counts.Milestones++
		fmt.Fprintf(&b, "- %s｜%s｜计划完成 %s｜实际完成 %s\n",
			m.Stage, m.Status, fmtDate(m.PlanDue), fmtDate(m.ActualDone))
	}
	if counts.Milestones == 0 {
		b.WriteString("- 无\n")
	}

	fmt.Fprintf(&b, "\n## 任务\n")
	for _, t := range tasks {
		if t.ID == task.ID {
			continue // 不把正在生成的周报任务本身写进上下文
		}
		counts.Tasks++
		fmt.Fprintf(&b, "- %s｜%s｜负责人 %s｜计划 %s ~ %s｜状态 %s\n",
			t.Name, t.Stage, t.OwnerName, fmtDate(t.PlanStart), fmtDate(t.PlanDue), t.Status)
	}
	if counts.Tasks == 0 {
		b.WriteString("- 无\n")
	}

	fmt.Fprintf(&b, "\n## 风险\n")
	for _, r := range risks {
		counts.Risks++
		fmt.Fprintf(&b, "- %s｜%s级｜%s｜目标 %s\n", r.Title, r.Level, r.Status, fmtDate(r.TargetDate))
	}
	if counts.Risks == 0 {
		b.WriteString("- 无\n")
	}

	fmt.Fprintf(&b, "\n## 本周工时\n- 本周（%s ~ %s）项目工时合计 %.1f 小时\n",
		start.Format("2006-01-02"), end.AddDate(0, 0, -1).Format("2006-01-02"), hours)

	if last != nil && strings.TrimSpace(last.ResultSummary) != "" {
		fmt.Fprintf(&b, "\n## 上周周报摘要\n%s\n", truncate(last.ResultSummary, 800))
	}

	if hits, err := st.SearchKnowledge(ctx, task.ProjectID,
		task.Name+" "+task.Stage+" 项目进展 风险 计划", 6); err == nil && len(hits) > 0 {
		b.WriteString("\n## 项目资料（带引用）\n")
		refs = make([]store.KnowledgeRef, 0, len(hits))
		for i, hit := range hits {
			ref := fmt.Sprintf("K%d", i+1)
			fmt.Fprintf(&b, "[%s] %s（%s）：%s\n", ref, hit.Title, hit.SourceType, hit.Content)
			refs = append(refs, store.KnowledgeRef{
				Ref: ref, DocID: hit.DocID, Title: hit.Title,
				SourceType: hit.SourceType, Content: hit.Content,
			})
		}
	}
	return b.String(), counts, refs, nil
}

func weekRange(now time.Time) (time.Time, time.Time) {
	offset := (int(now.Weekday()) + 6) % 7
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -offset)
	return start, start.AddDate(0, 0, 7)
}

func fmtDate(value *time.Time) string {
	if value == nil {
		return "—"
	}
	return value.Format("2006-01-02")
}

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
