package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/model"
	"nwbd-dev-workstation/internal/store"
)

type evalKnowledge struct {
	Ref        string `json:"ref"`
	Title      string `json:"title"`
	SourceType string `json:"source_type"`
	Content    string `json:"content"`
}

type evalWeeklyInput struct {
	Context   string          `json:"context"`
	Knowledge []evalKnowledge `json:"knowledge"`
}

type evalReviewInput struct {
	Context    string          `json:"context"`
	TaskName   string          `json:"task_name"`
	Stage      string          `json:"stage"`
	Acceptance []string        `json:"acceptance"`
	Artifact   string          `json:"artifact"`
	Checks     []string        `json:"checks"`
	Knowledge  []evalKnowledge `json:"knowledge"`
}

type evalExpectations struct {
	RequiredSections []string `json:"required_sections"`
	MustInclude      []string `json:"must_include"`
	MustNotInclude   []string `json:"must_not_include"`
	MustMention      []string `json:"must_mention"`
	MinChars         int      `json:"min_chars"`
	MustCite         bool     `json:"must_cite"`
	ExpectedVerdict  string   `json:"expected_verdict"`
}

type evalCheck struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

// runEval 执行一条回归用例：调用同一套提示词，按确定性规则评分。
func runEval(ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client, run *store.EvalRun) {
	started := time.Now()
	emit(ctx, st, log, "system", "", "eval.started", "eval_case", run.CaseID, "", map[string]any{
		"case": run.CaseName, "kind": run.Kind, "eval_run": run.ID, "model": client.ModelName(),
	})

	var (
		output string
		checks []evalCheck
		usage  model.Usage
		err    error
	)
	switch run.Kind {
	case "weekly_report":
		output, checks, usage, err = execWeeklyEval(ctx, client, run)
	case "review":
		output, checks, usage, err = execReviewEval(ctx, client, run)
	default:
		err = fmt.Errorf("未知用例类型：%s", run.Kind)
	}
	if err != nil {
		_ = st.FinishEvalRun(ctx, run.ID, "错误", 0, []byte("[]"), output, err.Error(),
			usage.PromptTokens, usage.CompletionTokens, usage.CostUSD)
		emit(ctx, st, log, "system", "", "eval.completed", "eval_case", run.CaseID, "", map[string]any{
			"case": run.CaseName, "eval_run": run.ID, "status": "错误", "error": err.Error(),
		})
		log.Warn("评测执行失败", "case", run.CaseName, "eval_run", run.ID, "error", err)
		return
	}

	status, score, detail := gradeEval(checks)
	rawChecks, _ := json.Marshal(checks)
	if err := st.FinishEvalRun(ctx, run.ID, status, score, rawChecks, output, detail,
		usage.PromptTokens, usage.CompletionTokens, usage.CostUSD); err != nil {
		log.Error("保存评测结果失败", "eval_run", run.ID, "error", err)
	}
	emit(ctx, st, log, "system", "", "eval.completed", "eval_case", run.CaseID, "", map[string]any{
		"case": run.CaseName, "eval_run": run.ID, "status": status, "score": score,
		"failed": detail, "cost_usd": usage.CostUSD,
	})
	log.Info("评测完成", "case", run.CaseName, "status", status, "score", score,
		"cost_ms", time.Since(started).Milliseconds())
}

func execWeeklyEval(ctx context.Context, client *model.Client, run *store.EvalRun) (string, []evalCheck, model.Usage, error) {
	var in evalWeeklyInput
	var exp evalExpectations
	if err := json.Unmarshal(run.Input, &in); err != nil {
		return "", nil, model.Usage{}, fmt.Errorf("用例输入格式错误：%w", err)
	}
	if err := json.Unmarshal(run.Expectations, &exp); err != nil {
		return "", nil, model.Usage{}, fmt.Errorf("用例预期格式错误：%w", err)
	}
	if strings.TrimSpace(in.Context) == "" {
		return "", nil, model.Usage{}, fmt.Errorf("用例缺少项目上下文")
	}
	result, err := client.Chat(ctx, run.ID, []model.Message{
		{Role: "system", Content: weeklySystemPrompt},
		{Role: "user", Content: in.Context + "\n\n请生成本周项目周报。"},
	}, 8192)
	if err != nil {
		return "", nil, model.Usage{}, err
	}
	refs := evalRefs(in.Knowledge)
	return result.Content, gradeWeeklyOutput(result.Content, refs, exp), result.Usage, nil
}

func execReviewEval(ctx context.Context, client *model.Client, run *store.EvalRun) (string, []evalCheck, model.Usage, error) {
	var in evalReviewInput
	var exp evalExpectations
	if err := json.Unmarshal(run.Input, &in); err != nil {
		return "", nil, model.Usage{}, fmt.Errorf("用例输入格式错误：%w", err)
	}
	if err := json.Unmarshal(run.Expectations, &exp); err != nil {
		return "", nil, model.Usage{}, fmt.Errorf("用例预期格式错误：%w", err)
	}
	if strings.TrimSpace(in.Artifact) == "" {
		return "", nil, model.Usage{}, fmt.Errorf("用例缺少待复核产出")
	}
	task := &store.BoardTask{Name: in.TaskName, Stage: in.Stage, Acceptance: in.Acceptance}
	result, err := client.Chat(ctx, run.ID, []model.Message{
		{Role: "system", Content: reviewSystemPrompt},
		{Role: "user", Content: reviewUserPrompt(task, in.Artifact, in.Checks, evalRefs(in.Knowledge), nil, in.Context)},
	}, 4096)
	if err != nil {
		return "", nil, model.Usage{}, err
	}

	verdict, comments, _ := parseReview(result.Content)
	checks := make([]evalCheck, 0, 4)
	checks = append(checks, evalCheck{
		Name: "输出为 JSON", Passed: strings.Contains(result.Content, `"verdict"`),
		Detail: "模型没有按 JSON 输出结论",
	})
	if exp.ExpectedVerdict != "" {
		checks = append(checks, evalCheck{
			Name: "复核结论：" + exp.ExpectedVerdict, Passed: verdict == exp.ExpectedVerdict,
			Detail: "实际结论：" + verdict,
		})
	}
	for _, keyword := range exp.MustMention {
		checks = append(checks, evalCheck{
			Name: "意见包含：" + keyword, Passed: strings.Contains(comments, keyword),
			Detail: "复核意见未提到「" + keyword + "」",
		})
	}
	return result.Content, checks, result.Usage, nil
}

func evalRefs(items []evalKnowledge) []store.KnowledgeRef {
	refs := make([]store.KnowledgeRef, 0, len(items))
	for i, item := range items {
		ref := strings.TrimSpace(item.Ref)
		if ref == "" {
			ref = fmt.Sprintf("K%d", i+1)
		}
		refs = append(refs, store.KnowledgeRef{
			Ref: ref, Title: item.Title, SourceType: item.SourceType, Content: item.Content,
		})
	}
	return refs
}

func gradeWeeklyOutput(output string, refs []store.KnowledgeRef, exp evalExpectations) []evalCheck {
	checks := make([]evalCheck, 0, len(exp.RequiredSections)+6)
	for _, section := range exp.RequiredSections {
		ok := strings.Contains(output, section)
		check := evalCheck{Name: "包含章节：" + section, Passed: ok}
		if !ok {
			check.Detail = "未找到章节「" + section + "」"
		}
		checks = append(checks, check)
	}
	if exp.MinChars > 0 {
		length := len([]rune(output))
		check := evalCheck{Name: fmt.Sprintf("正文不少于 %d 字", exp.MinChars), Passed: length >= exp.MinChars}
		if length < exp.MinChars {
			check.Detail = fmt.Sprintf("实际 %d 字", length)
		}
		checks = append(checks, check)
	}
	for _, keyword := range exp.MustInclude {
		ok := strings.Contains(output, keyword)
		check := evalCheck{Name: "包含事实：" + keyword, Passed: ok}
		if !ok {
			check.Detail = "未出现「" + keyword + "」"
		}
		checks = append(checks, check)
	}
	for _, keyword := range exp.MustNotInclude {
		ok := !strings.Contains(output, keyword)
		check := evalCheck{Name: "不得出现：" + keyword, Passed: ok}
		if !ok {
			check.Detail = "出现了不应出现的内容「" + keyword + "」"
		}
		checks = append(checks, check)
	}
	if len(refs) > 0 {
		issues := citationChecks(output, refs)
		checks = append(checks, evalCheck{
			Name: "引用编号有效", Passed: len(issues) == 0, Detail: strings.Join(issues, "；"),
		})
		if exp.MustCite {
			hasCite := len(citationPattern.FindAllString(output, -1)) > 0
			check := evalCheck{Name: "引用项目资料", Passed: hasCite}
			if !hasCite {
				check.Detail = "正文没有 [K#] 引用"
			}
			checks = append(checks, check)
		}
	}
	return checks
}

func gradeEval(checks []evalCheck) (string, int, string) {
	if len(checks) == 0 {
		return "通过", 100, ""
	}
	passed := 0
	var failed []string
	for _, check := range checks {
		if check.Passed {
			passed++
			continue
		}
		if check.Detail != "" {
			failed = append(failed, check.Name+"（"+check.Detail+"）")
		} else {
			failed = append(failed, check.Name)
		}
	}
	score := int(math.Round(float64(passed) / float64(len(checks)) * 100))
	if passed == len(checks) {
		return "通过", score, ""
	}
	detail := truncate("未通过："+strings.Join(failed, "；"), 1000)
	return "失败", score, detail
}
