package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// remindTaskTemplate 给任务负责人生成「先下载模板」的通知与待办。
func remindTaskTemplate(
	ctx context.Context, st *store.Store, log *slog.Logger,
	projectID, taskID, ownerID, taskName string, tt *store.TaskType,
) {
	if tt == nil || strings.TrimSpace(tt.TemplatePath) == "" || ownerID == "" {
		return
	}
	if err := st.CreateTaskTemplateReminder(ctx, ownerID, projectID, taskID, taskName, tt.TemplatePath); err != nil {
		log.Warn("写任务模板提醒失败", "task", taskID, "error", err)
	}
}

// runNotificationScan 把一次性事件写成站内通知；待办类例外不进通知。
// 同一件事用 dedupe_key 去重，已处理的事项不会反复提醒。
func runNotificationScan(ctx context.Context, st *store.Store, log *slog.Logger) {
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

	// 系统待办：例如「为项目创建项目策划任务」，现在只走通知。
	// 已经在「我的待办」里展示的，不再复制到通知。
	systemTodos, err := st.ListPendingSystemTodos(ctx, 100)
	if err != nil {
		log.Warn("读取系统待办失败", "error", err)
	} else {
		for _, item := range systemTodos {
			if isTodoNotificationKind(item.Kind) {
				continue
			}
			notifyUsers(ctx, st, log, []string{item.UserID}, "system_todo",
				item.Title, item.ProjectName, projectLink(item.ProjectID), "system_todo:"+item.ID)
		}
	}
}

// isTodoNotificationKind 判断这类系统待办是否已经出现在「我的待办」列表里。
// 已进入待办的内容不再发站内通知，避免同一件事在待办和右上角各提醒一次。
// 新增待办类型时，如果它会被 listTodos 聚合成待办项，记得加到这里。
func isTodoNotificationKind(kind string) bool {
	switch kind {
	case "artifact_uploaded", "task_missing_owner", "early_start_blocked":
		return true
	}
	return false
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
