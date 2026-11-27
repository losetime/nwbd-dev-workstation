package main

import (
	"context"
	"fmt"
	"log/slog"

	"nwbd-dev-workstation/internal/store"
)

// runNotificationScan 把需要人处理的例外写成站内通知。
// 同一件事用 dedupe_key 去重，已处理的事项不会反复提醒。
func runNotificationScan(ctx context.Context, st *store.Store, log *slog.Logger) {
	decisions, err := st.ListPendingDecisions(ctx, 50)
	if err != nil {
		log.Warn("读取待确认提议失败", "error", err)
	} else {
		for _, item := range decisions {
			recipients := []string{}
			if item.Level == "L3" {
				recipients, _ = st.AdminUserIDs(ctx)
			} else {
				recipients, _ = st.ProjectManagerIDs(ctx, item.ProjectID)
			}
			notifyUsers(ctx, st, log, recipients, "decision",
				"待确认："+item.Title, item.Detail, projectLink(item.ProjectID),
				"decision:"+item.ID)
		}
	}

	reviews, err := st.ListReviewEscalations(ctx, 50)
	if err != nil {
		log.Warn("读取复核待确认失败", "error", err)
	} else {
		for _, item := range reviews {
			managers, _ := st.ProjectManagerIDs(ctx, item.ProjectID)
			recipients := append([]string{item.OwnerID}, managers...)
			notifyUsers(ctx, st, log, recipients, "review",
				"复核待确认："+item.Title, item.Detail, taskLink(item.TargetID),
				"review:"+item.ID)
		}
	}

	gates, err := st.ListGateRejections(ctx, 50)
	if err != nil {
		log.Warn("读取门禁驳回失败", "error", err)
	} else {
		for _, item := range gates {
			recipients, _ := st.ProjectManagerIDs(ctx, item.ProjectID)
			notifyUsers(ctx, st, log, recipients, "gate",
				"门禁驳回："+item.Title, item.Detail, projectLink(item.ProjectID),
				"gate:"+item.ID)
		}
	}

	failures, err := st.ListExecutionFailures(ctx, 50)
	if err != nil {
		log.Warn("读取执行失败失败", "error", err)
	} else {
		for _, item := range failures {
			managers, _ := st.ProjectManagerIDs(ctx, item.ProjectID)
			recipients := append([]string{item.OwnerID}, managers...)
			notifyUsers(ctx, st, log, recipients, "execution",
				"执行失败："+item.Title, item.Detail, taskLink(item.TargetID),
				"execution:"+item.TargetID)
		}
	}

	overdue, err := st.ListOverdueTasks(ctx, "", 200)
	if err != nil {
		log.Warn("读取逾期任务失败", "error", err)
	} else {
		for _, task := range overdue {
			body := fmt.Sprintf("%s · 阶段 %s · 计划完成 %s", task.ProjectName, task.Stage, task.PlanDue.Format("2006-01-02"))
			notifyUsers(ctx, st, log, []string{task.OwnerID}, "overdue",
				"任务已逾期："+task.Name, body, taskLink(task.ID),
				"overdue:"+task.ID+":"+task.PlanDue.Format("2006-01-02"))
		}
	}

	// 困难：待项目经理处理
	issues, err := st.ListPendingIssues(ctx, 100)
	if err != nil {
		log.Warn("读取待处理困难失败", "error", err)
	} else {
		for _, item := range issues {
			managers, _ := st.ProjectManagerIDs(ctx, item.ProjectID)
			body := item.ProjectName + " · 严重程度 " + item.Severity
			notifyUsers(ctx, st, log, managers, "issue",
				"困难待处理："+item.Title, body, "/help", "issue:"+item.ID)
		}
	}

	// 风险：高等级未解决，提醒负责人和项目经理
	risks, err := st.ListRiskRows(ctx, store.RiskFilter{Status: "未解决"})
	if err != nil {
		log.Warn("读取未解决风险失败", "error", err)
	} else {
		for i := range risks {
			risk := &risks[i]
			if risk.Level != "高" {
				continue
			}
			managers, _ := st.ProjectManagerIDs(ctx, risk.ProjectID)
			recipients := append([]string{risk.OwnerID}, managers...)
			notifyUsers(ctx, st, log, recipients, "risk",
				"高风险未解决："+risk.Title, risk.ProjectName, "/risks", "risk_high:"+risk.ID)
		}
	}

	// 审批：审批中提醒项目经理，出结果提醒申请人
	approvals, err := st.ListApprovalNotices(ctx, 100)
	if err != nil {
		log.Warn("读取审批提醒失败", "error", err)
	} else {
		for _, item := range approvals {
			label := "任务"
			if item.Kind == "change" {
				label = "变更"
			}
			key := "approval:" + item.Kind + ":" + item.ID + ":" + item.Status
			if item.Status == "审批中" {
				managers, _ := st.ProjectManagerIDs(ctx, item.ProjectID)
				notifyUsers(ctx, st, log, managers, "approval",
					label+"审批中："+item.Title, item.ProjectName, projectLink(item.ProjectID), key)
				continue
			}
			notifyUsers(ctx, st, log, []string{item.UserID}, "approval",
				label+"审批"+item.Status+"："+item.Title, item.ProjectName, projectLink(item.ProjectID), key)
		}
	}

	// 系统待办：例如「为项目创建项目策划任务」，现在只走通知
	systemTodos, err := st.ListPendingSystemTodos(ctx, 100)
	if err != nil {
		log.Warn("读取系统待办失败", "error", err)
	} else {
		for _, item := range systemTodos {
			notifyUsers(ctx, st, log, []string{item.UserID}, "system_todo",
				item.Title, item.ProjectName, projectLink(item.ProjectID), "system_todo:"+item.ID)
		}
	}
}

// notifyAssigned 任务派给某个人时提醒一次。
func notifyAssigned(
	ctx context.Context, st *store.Store, log *slog.Logger,
	userID, taskID, taskName, projectName, stage string, due string,
) {
	if userID == "" {
		return
	}
	body := projectName + " · 阶段 " + stage
	if due != "" {
		body += " · 计划完成 " + due
	}
	notifyUsers(ctx, st, log, []string{userID}, "task_assigned",
		"新任务："+taskName, body, taskLink(taskID),
		"task_assigned:"+taskID)
}

// notifyRework 复核退回返工时提醒任务负责人。
func notifyRework(
	ctx context.Context, st *store.Store, log *slog.Logger,
	userID, taskID, taskName string, round int, comments string,
) {
	if userID == "" {
		return
	}
	notifyUsers(ctx, st, log, []string{userID}, "task_rework",
		fmt.Sprintf("复核退回返工：%s（第 %d 轮）", taskName, round), comments, taskLink(taskID),
		fmt.Sprintf("task_rework:%s:%d", taskID, round))
}

func notifyUsers(
	ctx context.Context, st *store.Store, log *slog.Logger,
	userIDs []string, kind, title, body, link, key string,
) {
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

func taskLink(taskID string) string {
	if taskID == "" {
		return ""
	}
	return "/tasks/" + taskID
}

func projectLink(projectID string) string {
	if projectID == "" {
		return ""
	}
	return "/projects/" + projectID
}
