package store

import (
	"context"
	"errors"
	"math"
	"time"

	"nwbd-dev-workstation/internal/metrics"

	"github.com/jackc/pgx/v5"
)

// ManualLaborAction 是需要计入人力工时的人工操作。
type ManualLaborAction string

const (
	LaborActionReview  ManualLaborAction = "review"  // 人工复核产出：0.5h
	LaborActionOther   ManualLaborAction = "other"   // 其他人工操作：0.25h
	laborReviewHours                      = 0.5
	laborOtherHours                       = 0.25
)

func laborActionHours(action ManualLaborAction) float64 {
	if action == LaborActionReview {
		return laborReviewHours
	}
	return laborOtherHours
}

// IsHumanLaborTask 人工/人机协同任务需要按人力工时统计。
func IsHumanLaborTask(executionMode string) bool {
	return executionMode == "human"
}

func (s *Store) taskHasTimesheet(ctx context.Context, taskID string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM timesheet WHERE task_id = $1)`, taskID).Scan(&exists)
	return exists, err
}

func (s *Store) firstInProgressAt(ctx context.Context, taskID string) (*time.Time, error) {
	var t time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT created_at FROM task_event
		WHERE task_id = $1
		  AND (
			(type = 'status' AND (message LIKE '%→ 进行中%' OR message LIKE '%-> 进行中%'))
			OR type = 'run'
			OR type = 'execution'
			OR type = 'chat'
		  )
		ORDER BY created_at ASC
		LIMIT 1
	`, taskID).Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		// 兜底：第一次 run 开始时间
		err = s.pool.QueryRow(ctx, `SELECT started_at FROM run WHERE task_id = $1 ORDER BY started_at ASC LIMIT 1`, taskID).Scan(&t)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) agentRunHours(ctx context.Context, taskID string) (float64, error) {
	var seconds float64
	err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(EXTRACT(EPOCH FROM (COALESCE(finished_at, now()) - started_at))), 0)
		FROM run
		WHERE task_id = $1 AND started_at IS NOT NULL
	`, taskID).Scan(&seconds)
	if err != nil {
		return 0, err
	}
	if seconds < 0 {
		seconds = 0
	}
	return seconds / 3600.0, nil
}

func roundHours(v float64) float64 {
	return math.Round(v*4) / 4 // 0.25h 精度
}

func laborDays(start, end time.Time) []time.Time {
	if end.Before(start) {
		end = start
	}
	// 复用 metrics.Workdays（周一到周五）
	days := metrics.Workdays(start, end)
	if len(days) == 0 {
		// 兜底：至少记到结束当天
		d := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, end.Location())
		days = []time.Time{d}
	}
	return days
}

// RecordManualLabor 记录一次人工操作工时。
// 仅对 Agent 任务自动记入固定工时；人工/人机协同任务的工时在完成时统一结算。
func (s *Store) RecordManualLabor(ctx context.Context, taskID string, action ManualLaborAction, actorID, actorName, reason string) error {
	task, err := s.GetBoardTask(ctx, taskID)
	if err != nil || task == nil {
		return err
	}
	if IsHumanLaborTask(task.ExecutionMode) {
		// 人工/人机协同任务在完成时按活跃时长统一结算，不在这里重复记。
		return nil
	}
	has, err := s.taskHasTimesheet(ctx, taskID)
	if err != nil {
		return err
	}
	// 已有手工工时不覆盖；自动工时允许累加。
	_ = has

	hours := laborActionHours(action)
	if hours <= 0 {
		return nil
	}

	day := time.Now()
	items := []TimesheetItem{{Date: day, Hours: hours}}
	total, err := s.AddTimesheets(ctx, task.ID, task.ProjectID, task.OwnerID, task.JobType, 0, items)
	if err != nil {
		return err
	}
	if total <= 0 {
		return nil
	}
	label := "人工操作"
	if action == LaborActionReview {
		label = "人工复核"
	}
	msg := "自动记录人力工时：" + label + " " + formatHours(total) + "h"
	if reason != "" {
		msg += "（" + reason + "）"
	}
	_ = s.AddTaskEvent(ctx, task.ID, "timesheet", msg, actorID, actorName, "info", task.AttemptCount)
	return nil
}

// AutoSettleLaborOnComplete 任务完成时自动结算人力工时。
func (s *Store) AutoSettleLaborOnComplete(ctx context.Context, taskID string, actorID, actorName string) error {
	task, err := s.GetBoardTask(ctx, taskID)
	if err != nil || task == nil {
		return err
	}
	if !IsHumanLaborTask(task.ExecutionMode) {
		return nil
	}
	has, err := s.taskHasTimesheet(ctx, taskID)
	if err != nil {
		return err
	}
	if has {
		return nil
	}

	end := time.Now()
	if task.FinishedAt != nil {
		end = *task.FinishedAt
	}
	startAt, err := s.firstInProgressAt(ctx, taskID)
	if err != nil {
		return err
	}
	start := end
	if startAt != nil {
		start = *startAt
	} else if task.PlanStart != nil {
		start = *task.PlanStart
	}
	if end.Before(start) {
		start = end
	}

	days := laborDays(start, end)
	// 活跃工时：按工作日计算，每天最多 8h
	activeCap := float64(len(days)) * 8.0
	estimate := task.EstimateHours
	active := activeCap
	if estimate > 0 {
		// 有预估时，用预估*2 作为防虚高上限（不低于 8h）
		upper := math.Min(activeCap, math.Max(estimate*2, 8))
		if upper > 0 {
			active = math.Min(active, upper)
		}
	}
	if active <= 0 {
		if estimate > 0 {
			active = math.Min(estimate, 8)
		} else {
			active = math.Min(2.0, activeCap)
		}
	}
	if active <= 0 {
		active = 0.25
	}

	agentHours, err := s.agentRunHours(ctx, taskID)
	if err != nil {
		return err
	}
	human := active - agentHours
	if human < 0.25 {
		human = 0.25
	}
	if human > activeCap {
		human = activeCap
	}
	human = roundHours(human)

	items := spreadHours(days, human)
	if len(items) == 0 {
		return nil
	}
	total, err := s.AddTimesheets(ctx, task.ID, task.ProjectID, task.OwnerID, task.JobType, 0, items)
	if err != nil {
		return err
	}
	if total <= 0 {
		return nil
	}
	msg := "自动结算人力工时：" + formatHours(total) + "h（工作日 " + strconvItoa(len(days)) + " 天，扣减 Agent 运行 " + formatHours(roundHours(agentHours)) + "h）"
	_ = s.AddTaskEvent(ctx, task.ID, "timesheet", msg, actorID, actorName, "info", task.AttemptCount)
	return nil
}

func spreadHours(days []time.Time, total float64) []TimesheetItem {
	if len(days) == 0 || total <= 0 {
		return nil
	}
	// 均摊到工作日，单日不超过 8h
	per := math.Min(8.0, total/float64(len(days)))
	per = roundHours(per)
	if per <= 0 {
		per = 0.25
	}
	items := make([]TimesheetItem, 0, len(days))
	remaining := total
	for i, d := range days {
		h := per
		if i == len(days)-1 {
			h = roundHours(remaining)
		}
		if h > 8 {
			h = 8
		}
		if h > remaining {
			h = roundHours(remaining)
		}
		if h <= 0 {
			continue
		}
		items = append(items, TimesheetItem{Date: d, Hours: h})
		remaining = roundHours(remaining - h)
		if remaining <= 0 {
			break
		}
	}
	// 如果还有剩余（因为8h上限），继续塞到前面的天
	for i := 0; remaining > 0 && i < len(days); i++ {
		// 简化：不再二次分配，避免复杂
		break
	}
	return items
}

func formatHours(v float64) string {
	// 最多2位小数，去掉无意义尾零
	if math.Abs(v-math.Round(v)) < 0.001 {
		return strconvItoa(int(math.Round(v)))
	}
	if math.Abs(v*10-math.Round(v*10)) < 0.001 {
		i := int(math.Round(v * 10))
		if i%10 == 0 {
			return strconvItoa(i / 10)
		}
		neg := ""
		if i < 0 {
			neg = "-"
			i = -i
		}
		return neg + strconvItoa(i/10) + "." + strconvItoa(i%10)
	}
	i := int(math.Round(v * 100))
	neg := ""
	if i < 0 {
		neg = "-"
		i = -i
	}
	whole := i / 100
	frac := i % 100
	s := neg + strconvItoa(whole) + "."
	if frac < 10 {
		s += "0"
	}
	s += strconvItoa(frac)
	if len(s) > 0 && s[len(s)-1] == '0' {
		s = s[:len(s)-1]
	}
	return s
}

func strconvItoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	buf := [20]byte{}
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
