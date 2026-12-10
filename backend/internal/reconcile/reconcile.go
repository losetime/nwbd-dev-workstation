// Package reconcile 对账合同审批与项目目录。
//
// Stream 事件是主链路；本包只做低频兜底：每天扫最近两天，每月扫最近 30 天。
// 每单只调一次 GetInstance（RebuildInstance 复用已取到的实例），
// 一个月的调用量在几百次以内，远低于旧版 60 秒轮询。
package reconcile

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/contractsync"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/store"
)

// Stats 是一次对账的统计。
type Stats struct {
	Total   int
	OK      int
	Skipped int
	Failed  int
}

// Run 扫描 [start, end] 内的合同审批实例，按状态补建/修复项目目录。
func Run(
	ctx context.Context, st *store.Store, approval *dingtalk.ApprovalClient,
	processCode string, start, end time.Time, dryRun bool, log *slog.Logger,
) (Stats, error) {
	var stats Stats
	ids, err := approval.ListInstanceIDs(ctx, processCode, start, end)
	if err != nil {
		return stats, fmt.Errorf("枚举合同审批失败: %w", err)
	}
	stats.Total = len(ids)
	for _, id := range ids {
		inst, err := approval.GetInstance(ctx, id)
		if err != nil {
			log.Error("读取审批详情失败", "instance", id, "error", err)
			stats.Failed++
			continue
		}
		status := strings.ToUpper(inst.Status)
		if status == "TERMINATED" || (status == "COMPLETED" && strings.EqualFold(inst.Result, "refuse")) {
			stats.Skipped++
			continue
		}
		if dryRun {
			log.Info("待处理", "instance", id, "status", status, "title", inst.Title)
			continue
		}
		if err := contractsync.RebuildInstance(ctx, st, log, inst); err != nil {
			log.Error("对账失败", "instance", id, "error", err)
			stats.Failed++
			continue
		}
		stats.OK++
	}
	return stats, nil
}
