// Package oasync 负责总体账号每日低频对账。
package oasync

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/oa"
	"nwbd-dev-workstation/internal/store"
)

// Reconciler 定时用总体只读花名册与本地账号对账。
type Reconciler struct {
	Store     *store.Store
	Client    *oa.Client
	Log       *slog.Logger
	Interval  time.Duration
	RunOnBoot bool
}

func (r *Reconciler) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

// Run 启动时先执行一次（可选），之后按间隔（默认 24h）执行；失败只记日志不崩溃。
func (r *Reconciler) Run(ctx context.Context) {
	if r.Store == nil || r.Client == nil {
		return
	}
	interval := r.Interval
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	r.log().Info("总体账号每日对账任务已启动", "interval_hours", interval.Hours())
	if r.RunOnBoot {
		if _, err := r.ReconcileOnce(ctx); err != nil && ctx.Err() == nil {
			r.log().Warn("总体账号对账失败，将在下个周期重试", "error", err)
		}
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := r.ReconcileOnce(ctx); err != nil && ctx.Err() == nil {
				r.log().Warn("总体账号对账失败，将在下个周期重试", "error", err)
			}
		}
	}
}

// ReconcileOnce 拉取部门与研发部在职人员花名册并应用本地对账。
func (r *Reconciler) ReconcileOnce(ctx context.Context) (*store.OAReconcileResult, error) {
	if r.Store == nil || r.Client == nil {
		return nil, fmt.Errorf("对账依赖未就绪")
	}
	depts, err := r.Client.DirectoryDepts(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取总体部门花名册失败：%w", err)
	}
	foundRD := false
	for _, d := range depts {
		if store.IsOADept(d.DeptName) {
			foundRD = true
			break
		}
	}
	if !foundRD {
		return nil, fmt.Errorf("总体部门花名册未找到研发部，跳过本次对账")
	}
	staff, err := r.Client.DirectoryStaffQuery(ctx, store.OADeptName, "")
	if err != nil {
		return nil, fmt.Errorf("读取研发部人员花名册失败：%w", err)
	}
	if len(staff) >= 500 {
		r.log().Warn("研发部花名册达到单次上限 500 条，可能存在截断，请按子单元核对", "count", len(staff))
	}
	roster := make([]store.OAReconcileStaff, 0, len(staff))
	for _, item := range staff {
		roster = append(roster, store.OAReconcileStaff{
			StaffID:   strings.TrimSpace(item.StaffID),
			Name:      strings.TrimSpace(item.Name),
			DeptID:    strings.TrimSpace(item.DeptID),
			SubUnitID: item.SubUnit(),
		})
	}
	result, err := r.Store.ApplyOAReconcile(ctx, roster)
	if err != nil {
		return nil, err
	}
	r.log().Info("总体账号对账完成",
		"local_total", result.LocalTotal,
		"matched", result.Matched,
		"updated", result.Updated,
		"disabled", result.Disabled,
		"already_disabled", result.AlreadyDisabled,
		"roster_not_local", result.RosterNotLocal,
		"disabled_names", strings.Join(result.DisabledNames, "、"),
		"roster_not_local_ids", strings.Join(result.RosterNotLocalID, ","))
	return &result, nil
}
