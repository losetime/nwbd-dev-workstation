// Package approvalsync 把钉钉审批状态回写到任务上。
//
// 原来这段逻辑挂在 worker 的每分钟轮询里；现在只由 consumer 的 Stream 事件触发，
// 轮询已删除（见 9a0c2a8 起逐步关闭轮询、本次彻底移除）。
package approvalsync

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/planapproval"
	"nwbd-dev-workstation/internal/plandoc"
	"nwbd-dev-workstation/internal/store"
)

// ApplyTask 用审批实例的最新状态更新任务，并处理节点变化、退回重启、策划书通过、采购拒绝通知。
//
// 幂等：状态没变化时不写库；通知按 dedupe key 去重。
func ApplyTask(
	ctx context.Context, st *store.Store, log *slog.Logger,
	task *store.BoardTask, inst *dingtalk.ProcessInstance, force bool,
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
	if status == "" {
		return changed, nil
	}
	statusChanged := status != task.ApprovalStatus
	if statusChanged {
		if err := st.SetTaskApproval(ctx, task.ID, status, ""); err != nil {
			return changed, err
		}
		changed = true
		_ = st.AddTaskEvent(ctx, task.ID, "approval", "审批状态："+status, "", "system", "info", task.AttemptCount)
		emit(ctx, st, log, "approval.status_changed", "task", task.ID, task.ProjectID, map[string]any{
			"status": status, "approval_instance": task.ApprovalInstanceID,
		})
		log.Info("审批状态已同步", "task", task.ID, "status", status)
	}
	task.ApprovalStatus = status

	// 采购清单：审批通过后才完成任务；拒绝/撤销保持进行中，不推进阶段。
	if task.TaskTypeCode == store.TaskTypeProcurementListCode {
		switch status {
		case "已通过":
			if task.Status != "已完成" {
				_ = st.SetTaskArchive(ctx, task.ID, "已归档", "")
				if err := st.CompleteTask(ctx, task.ID, "已完成", "采购审批已通过", "系统"); err != nil {
					log.Warn("采购审批通过后完成任务失败", "task", task.ID, "error", err)
				} else {
					_ = st.AddTaskEvent(ctx, task.ID, "done", "采购审批已通过，任务完成", "", "system", "success", task.AttemptCount)
					emit(ctx, st, log, "task.completed", "task", task.ID, task.ProjectID, map[string]any{
						"stage": task.Stage, "task_type_code": task.TaskTypeCode,
						"summary": "采购审批已通过",
					})
				}
			}
		case "已拒绝", "已撤销":
			_ = st.SetTaskArchive(ctx, task.ID, "待审批", "采购审批"+status+"，任务未完成")
		}
	}

	// 3. 项目策划：审批通过后统一收尾（不依赖状态是否变化）
	if _, err := FinalizePlanTask(ctx, st, log, task, force); err != nil {
		return changed, err
	}

	// 4. 采购审批被拒绝/撤销时通知项目经理和负责人
	if task.TaskTypeCode == store.TaskTypeProcurementListCode && (status == "已拒绝" || status == "已撤销") {
		ids := []string{task.OwnerID}
		if managers, err := st.ProjectManagerIDs(ctx, task.ProjectID); err == nil {
			ids = append(ids, managers...)
		}
		notify(ctx, st, log, ids, "procurement_approval",
			"采购审批"+status, "采购审批"+status+"，任务保持进行中，请线下处理后重新发起。",
			"/tasks/"+task.ID, "procurement_approval:"+task.ApprovalInstanceID)
		_ = st.AddTaskEvent(ctx, task.ID, "approval",
			"采购审批"+status+"，任务保持进行中", "", "system", "warn", task.AttemptCount)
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

func finalizeApprovedPlanTask(ctx context.Context, st *store.Store, log *slog.Logger, task *store.BoardTask) error {
	plan, err := st.GetProjectPlan(ctx, task.ProjectID)
	if err != nil {
		return err
	}
	if plan == nil || len(plan.Parsed) == 0 || string(plan.Parsed) == "{}" {
		// 没有可回填的解析结果，仍允许完成任务（产出已归档）。
		log.Warn("项目策划审批通过但缺少可回填的策划书解析结果，仅完成任务", "task", task.ID, "project", task.ProjectID)
	} else {
		doc, err := plandoc.ParseJSON(string(plan.Parsed))
		if err != nil {
			return err
		}
		apply := store.PlanApplyFromDoc(*doc)
		if _, err := st.ApplyProjectPlan(ctx, task.ProjectID, apply); err != nil {
			return err
		}
	}
	if err := st.SetTaskArchive(ctx, task.ID, "已归档", ""); err != nil {
		log.Warn("更新项目策划归档状态失败", "task", task.ID, "error", err)
	}
	if err := st.CompleteTask(ctx, task.ID, "已完成", "项目策划书已归档并通过 04 审批，任务完成", "系统"); err != nil {
		return err
	}
	_ = st.AddTaskEvent(ctx, task.ID, "done", "04 审批通过，项目策划任务完成", "", "system", "success", task.AttemptCount)
	emit(ctx, st, log, "task.completed", "task", task.ID, task.ProjectID, map[string]any{
		"stage": task.Stage, "task_type_code": task.TaskTypeCode,
		"summary": "项目策划书已归档并通过 04 审批，任务完成", "plan": true, "approval_passed": true,
	})
	return nil
}

// maxPlanFinalizeAttempts 策划收尾失败最多重试次数（钉钉重推）。
const maxPlanFinalizeAttempts = 3

// FinalizePlanTask 审批已通过的策划任务：回填计划、归档并完成任务。
// force=true 时由人工/页面触发，不受重试上限限制。
func FinalizePlanTask(
	ctx context.Context, st *store.Store, log *slog.Logger,
	task *store.BoardTask, force bool,
) (bool, error) {
	if task == nil || task.TaskTypeCode != store.TaskTypeProjectPlanCode {
		return false, nil
	}
	if task.ApprovalStatus != "已通过" {
		return false, nil
	}
	if task.Status == "已完成" || task.Status == "已废弃" {
		emitPlanApproved(ctx, st, log, task)
		return false, nil
	}
	if task.ReviewStatus != "通过" {
		return false, nil
	}
	if err := finalizeApprovedPlanTask(ctx, st, log, task); err != nil {
		attempts, bumpErr := st.BumpPlanFinalizeAttempt(ctx, task.ID, err.Error())
		if bumpErr != nil {
			log.Warn("记录收尾失败次数失败", "task", task.ID, "error", bumpErr)
		}
		if force || attempts <= maxPlanFinalizeAttempts {
			return false, err
		}
		_ = st.AddTaskEvent(ctx, task.ID, "plan",
			fmt.Sprintf("项目策划收尾失败已达上限（%d 次）：%s", maxPlanFinalizeAttempts, err.Error()),
			"", "system", "warn", task.AttemptCount)
		ids := []string{task.OwnerID}
		if managers, mErr := st.ProjectManagerIDs(ctx, task.ProjectID); mErr == nil {
			ids = append(ids, managers...)
		}
		notify(ctx, st, log, ids, "plan_finalize_failed",
			"项目策划收尾失败", "审批已通过，但收尾连续失败，请人工处理："+err.Error(),
			"/tasks/"+task.ID, "plan_finalize_failed:"+task.ID)
		log.Error("项目策划收尾失败已达上限", "task", task.ID, "attempts", attempts, "error", err)
		return false, nil
	}
	_ = st.ResetPlanFinalize(ctx, task.ID)
	emitPlanApproved(ctx, st, log, task)
	return true, nil
}

// emitPlanApproved 触发下一阶段推进；同一任务只发一次。
func emitPlanApproved(ctx context.Context, st *store.Store, log *slog.Logger, task *store.BoardTask) {
	exists, err := st.HasDomainEvent(ctx, "task.plan_approved", task.ID)
	if err == nil && exists {
		return
	}
	payload, _ := json.Marshal(map[string]any{"stage": task.Stage, "task_type_code": task.TaskTypeCode})
	if err := st.EmitEvent(ctx, store.EventInput{
		Type: "task.plan_approved", AggregateType: "task", AggregateID: task.ID,
		ProjectID: task.ProjectID, ActorType: "system", Payload: payload,
	}); err != nil {
		log.Warn("写入策划书通过事件失败", "task", task.ID, "error", err)
	}
}
