// Package approvalsync 把钉钉审批状态回写到任务上。
//
// 原来这段逻辑挂在 worker 的每分钟轮询里；现在只由 consumer 的 Stream 事件触发，
// 轮询已删除（见 9a0c2a8 起逐步关闭轮询、本次彻底移除）。
package approvalsync

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/planapproval"
	"nwbd-dev-workstation/internal/store"
)

// ApplyTask 用审批实例的最新状态更新任务，并处理节点变化、退回重启、策划书通过、采购拒绝通知。
//
// 幂等：状态没变化时不写库；通知按 dedupe key 去重。
func ApplyTask(
	ctx context.Context, st *store.Store, log *slog.Logger,
	task *store.BoardTask, inst *dingtalk.ProcessInstance,
) (bool, error) {
	if task == nil || inst == nil {
		return false, nil
	}
	changed := false

	// 1. 04 当前节点：变化时更新并记录；03 评审退回 02 时给负责人一条重启待办。
	node := strings.TrimSpace(inst.CurrentNodeName)
	if node != "" && node != task.ApprovalNodeName {
		prev := task.ApprovalNodeName
		if err := st.SetTaskApprovalNode(ctx, task.ID, node); err != nil {
			log.Warn("更新审批节点失败", "task", task.ID, "error", err)
		} else {
			changed = true
		}
		_ = st.AddTaskEvent(ctx, task.ID, "approval", "04 当前节点："+node, "", "system", "info", task.AttemptCount)
		emit(ctx, st, log, "task.approval_node_changed", "task", task.ID, task.ProjectID, map[string]any{
			"from": prev, "to": node, "approval_instance": task.ApprovalInstanceID,
		})
		if strings.HasPrefix(prev, "03") && strings.HasPrefix(node, "02") {
			_ = st.RequestTaskRestart(ctx, task.ID)
			_ = st.AddTaskEvent(ctx, task.ID, "approval",
				"04 评审退回「02 项目策划（项目经理）」，等待负责人确认是否重启任务",
				"", "system", "warn", task.AttemptCount)
			notify(ctx, st, log, []string{task.OwnerID}, "task_restart_request",
				"04 评审退回，是否重启任务？", task.Name, "/tasks/"+task.ID,
				"task_restart_request:"+task.ID+":"+task.ApprovalInstanceID)
			emit(ctx, st, log, "task.restart_requested", "task", task.ID, task.ProjectID, map[string]any{
				"approval_instance": task.ApprovalInstanceID,
			})
		}
		log.Info("04 节点已同步", "task", task.ID, "from", prev, "to", node)
	}

	// 2. 审批状态。
	status := planapproval.StatusText(inst)
	if status == "" || status == task.ApprovalStatus {
		return changed, nil
	}
	if err := st.SetTaskApproval(ctx, task.ID, status, ""); err != nil {
		return changed, err
	}
	changed = true
	_ = st.AddTaskEvent(ctx, task.ID, "approval", "钉钉审批："+status, "", "system", "info", task.AttemptCount)
	emit(ctx, st, log, "approval.status_changed", "task", task.ID, task.ProjectID, map[string]any{
		"status": status, "approval_instance": task.ApprovalInstanceID,
	})
	log.Info("审批状态已同步", "task", task.ID, "status", status)

	// 3. 项目策划书审批通过且任务已完成 → 推进阶段。
	if status == "已通过" && task.Status == "已完成" && task.TaskTypeCode == store.TaskTypeProjectPlanCode {
		payload, _ := json.Marshal(map[string]any{"stage": task.Stage, "task_type_code": task.TaskTypeCode})
		if err := st.EmitEvent(ctx, store.EventInput{
			Type: "task.plan_approved", AggregateType: "task", AggregateID: task.ID,
			ProjectID: task.ProjectID, ActorType: "system", Payload: payload,
		}); err != nil {
			log.Warn("写入策划书通过事件失败", "task", task.ID, "error", err)
		}
	}

	// 4. 采购审批不阻塞流程：拒绝/撤销只通知项目经理和负责人。
	if task.TaskTypeCode == store.TaskTypeProcurementListCode && (status == "已拒绝" || status == "已撤销") {
		ids := []string{task.OwnerID}
		if managers, err := st.ProjectManagerIDs(ctx, task.ProjectID); err == nil {
			ids = append(ids, managers...)
		}
		notify(ctx, st, log, ids, "procurement_approval",
			"采购审批"+status, "采购审批"+status+"，采购生产阶段已推进，请线下跟进。",
			"/tasks/"+task.ID, "procurement_approval:"+task.ApprovalInstanceID)
		_ = st.AddTaskEvent(ctx, task.ID, "approval",
			"采购审批"+status+"，采购生产阶段已推进，请线下跟进", "", "system", "warn", task.AttemptCount)
	}
	return changed, nil
}

func emit(
	ctx context.Context, st *store.Store, log *slog.Logger,
	typ, aggregateType, aggregateID, projectID string, payload map[string]any,
) {
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte("{}")
	}
	if err := st.EmitEvent(ctx, store.EventInput{
		Type: typ, AggregateType: aggregateType, AggregateID: aggregateID,
		ProjectID: projectID, ActorType: "system", Payload: raw,
	}); err != nil {
		log.Warn("写入领域事件失败", "type", typ, "aggregate", aggregateID, "error", err)
	}
}

func notify(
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
