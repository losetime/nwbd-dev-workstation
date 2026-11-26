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

	client := model.New(cfg.ModelBaseURL, key, cfg.ModelName, cfg.ModelTimeout)
	agent, err := st.AgentByRole(ctx, "executor")
	if err != nil {
		log.Error("读取执行者失败", "error", err)
		os.Exit(1)
	}
	if agent == nil {
		log.Error("没有启用的执行者智能体")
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
		if task, err := st.ClaimAgentTask(ctx, agent.ID); err != nil {
			log.Error("认领任务失败", "error", err)
		} else if task != nil {
			runTask(ctx, st, log, client, agent, task)
		}
		select {
		case <-ctx.Done():
			log.Info("平台执行 runner 已停止")
			return
		case <-ticker.C:
		}
	}
}

func runTask(ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client, agent *store.Actor, task *store.BoardTask) {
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

	contextText, counts, err := buildContext(ctx, st, task)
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
	if _, err := st.AddArtifactWithContent(ctx, task.ID, task.AttemptCount, "", fileName, "",
		"text/markdown; charset=utf-8", int64(len(report)), []byte(report), ""); err != nil {
		finishFailure(ctx, st, log, agent, task, runID, "保存产出失败："+err.Error())
		return
	}
	summary := fmt.Sprintf("平台执行者已生成本周周报：里程碑 %d 个、任务 %d 项、风险 %d 项。",
		counts.Milestones, counts.Tasks, counts.Risks)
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

type contextCounts struct {
	Milestones int
	Tasks      int
	Risks      int
}

const weeklyReportTypeCode = "TT34"

const weeklySystemPrompt = `你是诺维研发部的项目经理助理，负责写项目周报。
只根据用户给出的项目数据写，不要编造；数据不足时写「待补充」。
输出 Markdown，第一行是「# 项目名 项目周报（日期范围）」，然后必须包含以下二级标题：
## 一、本周概览
## 二、里程碑与进度
## 三、本周完成
## 四、下周计划
## 五、风险与问题
## 六、需要协调
## 七、数据附录
语言简洁，面向部门经理；不要输出代码块围栏，不要重复原始数据表。`

// buildContext 汇总项目、里程碑、任务、风险和上周周报。
func buildContext(ctx context.Context, st *store.Store, task *store.BoardTask) (string, contextCounts, error) {
	counts := contextCounts{}
	project, err := st.GetProject(ctx, task.ProjectID)
	if err != nil || project == nil {
		return "", counts, fmt.Errorf("读取项目失败")
	}
	milestones, err := st.ListMilestones(ctx, task.ProjectID)
	if err != nil {
		return "", counts, err
	}
	tasks, err := st.ListTasks(ctx, task.ProjectID)
	if err != nil {
		return "", counts, err
	}
	risks, err := st.ListRisks(ctx, task.ProjectID)
	if err != nil {
		return "", counts, err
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
	return b.String(), counts, nil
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
