// Command reconcile 执行一次审批缓存补账（手工排障用）。
//
// 正常运行时，补账由 consumer 在 Stream 建连/重连事件中自动触发；
// 这里不再常驻循环，也不再自己扫描钉钉。
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/approvalcache"
	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/contractsync"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/logging"
	"nwbd-dev-workstation/internal/nextcloud"
	"nwbd-dev-workstation/internal/store"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		os.Exit(2)
	}
	log := logging.Setup(cfg.LogLevel)

	approval := dingtalk.NewApprovalClient(cfg)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("连接数据库失败", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	st := store.New(pool)
	cache := approvalcache.New(st, approval, cfg, log)
	dav := nextcloud.New(nextcloud.Config{
		BaseURL: cfg.NextcloudBase, User: cfg.NextcloudUser, Password: cfg.NextcloudPassword,
		Root: cfg.NextcloudRoot, Timeout: cfg.NextcloudTimeout,
	})
	if dav.Enabled() {
		contractsync.ConfigureFiles(&contractsync.FileSync{
			Store: st, DAV: dav, Commenter: cache, Cfg: cfg, Log: log,
		})
	}
	if err := cache.CatchUp(ctx); err != nil {
		log.Error("审批缓存补账失败", "error", err)
		os.Exit(1)
	}
	log.Info("审批缓存补账完成")
}
