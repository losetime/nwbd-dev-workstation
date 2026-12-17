// Command rebuild 基于本地审批缓存快照补建/修复项目（手工排障用）。
//
// 审批实例详情由 approvalcache 负责获取和维护；本命令不再直接访问钉钉审批接口。
//
//	rebuild -instance PROC-xxx:abc-123
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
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
	var (
		instance = flag.String("instance", "", "要重建的审批实例 ID（必须已在审批缓存中）")
		dryRun   = flag.Bool("dry-run", false, "只检查缓存状态，不写库、不建目录")
	)
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "配置不合法:", err)
		os.Exit(2)
	}
	log := logging.Setup(cfg.LogLevel)

	instanceID := strings.TrimSpace(*instance)
	if instanceID == "" {
		fmt.Fprintln(os.Stderr, "请通过 -instance 指定审批缓存中的审批实例")
		os.Exit(2)
	}
	if !cfg.HasNextcloudCredentials() {
		log.Error("未配置 Nextcloud 服务账号（NWBD_WS_NEXTCLOUD_USER / PASSWORD），无法重建")
		os.Exit(2)
	}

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
	contractsync.ConfigureFiles(&contractsync.FileSync{
		Store: st, DAV: dav, Commenter: cache, Cfg: cfg, Log: log,
	})

	row, err := st.GetApprovalCache(ctx, instanceID)
	if err != nil {
		log.Error("读取审批缓存失败", "instance", instanceID, "error", err)
		os.Exit(1)
	}
	if row == nil {
		log.Error("审批缓存中暂无该实例，请先等待 Stream 补账或执行 reconcile", "instance", instanceID)
		os.Exit(1)
	}
	if *dryRun {
		log.Info("缓存实例状态", "instance", instanceID, "biz_type", row.BizType, "status", row.Status, "result", row.Result)
		return
	}
	if err := cache.Apply(ctx, row, false); err != nil {
		log.Error("基于缓存重建项目失败", "instance", instanceID, "error", err)
		os.Exit(1)
	}
	log.Info("已基于缓存完成重建", "instance", instanceID)
}
