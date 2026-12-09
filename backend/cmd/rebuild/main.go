// Command rebuild 按审批实例补建/修复 Nextcloud 项目目录。
//
// 用于事件漏投、历史单据补建、以及目录被误删后的修复：
//
//	rebuild -instance PROC-xxx:abc-123
//	rebuild -from 2026-11-01 -to 2026-12-09
//	rebuild -from 2026-11-01 -dry-run
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/contractsync"
	"nwbd-dev-workstation/internal/db"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/logging"
	"nwbd-dev-workstation/internal/nextcloud"
	"nwbd-dev-workstation/internal/store"
)

func main() {
	var (
		instance = flag.String("instance", "", "只重建指定审批实例")
		from     = flag.String("from", "", "起始日期 YYYY-MM-DD，默认 30 天前")
		to       = flag.String("to", "", "结束日期 YYYY-MM-DD，默认今天")
		dryRun   = flag.Bool("dry-run", false, "只列出待处理实例，不写 Nextcloud")
	)
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "配置不合法:", err)
		os.Exit(2)
	}
	log := logging.Setup(cfg.LogLevel)

	if !cfg.HasNextcloudCredentials() {
		log.Error("未配置 Nextcloud 服务账号（NWBD_WS_NEXTCLOUD_USER / PASSWORD），无法重建")
		os.Exit(2)
	}
	approval := dingtalk.NewApprovalClient(cfg)
	if approval == nil {
		log.Error("缺少审批应用凭据，无法读取审批详情")
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("连接数据库失败", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	st := store.New(pool)
	if err := db.Migrate(ctx, pool); err != nil {
		log.Error("数据库迁移失败", "error", err)
		os.Exit(1)
	}

	dav := nextcloud.New(nextcloud.Config{
		BaseURL: cfg.NextcloudBase, User: cfg.NextcloudUser, Password: cfg.NextcloudPassword,
		Root: cfg.NextcloudRoot, Timeout: cfg.NextcloudTimeout,
	})
	contractsync.ConfigureFiles(&contractsync.FileSync{
		Store: st, DAV: dav, Approval: approval, Cfg: cfg, Log: log,
	})

	ids, err := collectInstances(ctx, approval, cfg, *instance, *from, *to)
	if err != nil {
		log.Error("获取审批实例失败", "error", err)
		os.Exit(1)
	}
	if len(ids) == 0 {
		log.Info("没有需要处理的实例")
		return
	}

	ok, skipped, failed := 0, 0, 0
	for _, id := range ids {
		inst, err := approval.GetInstance(ctx, id)
		if err != nil {
			log.Error("读取审批详情失败", "instance", id, "error", err)
			failed++
			continue
		}
		status := strings.ToUpper(inst.Status)
		if status == "TERMINATED" || (status == "COMPLETED" && strings.EqualFold(inst.Result, "refuse")) {
			skipped++
			continue
		}
		if *dryRun {
			log.Info("待处理", "instance", id, "status", status, "title", inst.Title)
			continue
		}

		if status == "COMPLETED" {
			err = contractsync.Apply(ctx, st, approval, log, id)
		} else {
			err = contractsync.Start(ctx, st, approval, log, id)
		}
		if err != nil {
			log.Error("重建失败", "instance", id, "error", err)
			failed++
		} else {
			ok++
		}
	}

	log.Info("重建完成", "total", len(ids), "ok", ok, "skipped", skipped, "failed", failed)
	if failed > 0 {
		os.Exit(1)
	}
}

// collectInstances 返回要处理的审批实例号：指定实例优先，否则按时间窗枚举。
func collectInstances(
	ctx context.Context, approval *dingtalk.ApprovalClient, cfg config.Config,
	instance, from, to string,
) ([]string, error) {
	if strings.TrimSpace(instance) != "" {
		return []string{strings.TrimSpace(instance)}, nil
	}

	start, err := parseDate(from, time.Now().AddDate(0, 0, -30))
	if err != nil {
		return nil, fmt.Errorf("-from 不合法: %w", err)
	}
	end, err := parseDate(to, time.Now())
	if err != nil {
		return nil, fmt.Errorf("-to 不合法: %w", err)
	}
	if end.Before(start) {
		return nil, fmt.Errorf("-to 早于 -from")
	}
	// 钉钉单次查询窗口上限 120 天。
	if end.Sub(start) > 119*24*time.Hour {
		return nil, fmt.Errorf("时间窗超过 119 天，请分次执行")
	}
	return approval.ListInstanceIDs(ctx, cfg.ContractProcessCode, start, end)
}

func parseDate(value string, fallback time.Time) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback, nil
	}
	return time.ParseInLocation("2006-01-02", value, time.Local)
}
