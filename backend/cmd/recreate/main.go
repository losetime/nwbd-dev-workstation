package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/contractsync"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/store"
)

func main() {
	if len(os.Args) < 2 {
		panic("usage: recreate <contract-instance-id>")
	}
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		panic(err)
	}
	defer pool.Close()
	st := store.New(pool)
	approval := dingtalk.NewApprovalClient(cfg)
	if approval == nil || !approval.Enabled() {
		panic("approval client not configured")
	}
	// 03 往往还停在后续审批节点，先按「项目部经理指派项目经理」节点提前建项目，
	// 审批已通过时再由 Apply 兜底。
	if err := contractsync.ApplyAssigned(ctx, st, approval, log, os.Args[1], ""); err != nil {
		panic(err)
	}
	if project, err := st.ProjectByContractInstance(ctx, os.Args[1]); err != nil {
		panic(err)
	} else if project == nil {
		if err := contractsync.Apply(ctx, st, approval, log, os.Args[1]); err != nil {
			panic(err)
		}
	}
	log.Info("contract project recreated", "instance", os.Args[1])
}
