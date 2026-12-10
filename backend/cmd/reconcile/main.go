// Command reconcile 低频对账合同审批与项目目录，替代原来的 worker 轮询。
//
// 默认守护模式：
//   - 每天 02:10 扫 [昨天 00:00, 现在]
//   - 每月 1 号 02:40 扫 [30 天前, 现在]（1 号停机时 2、3 号启动会补跑）
//
// 手动执行：
//
//	reconcile -once all -dry-run
//	reconcile -once daily
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/contractsync"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/logging"
	"nwbd-dev-workstation/internal/nextcloud"
	"nwbd-dev-workstation/internal/reconcile"
	"nwbd-dev-workstation/internal/store"
)

func main() {
	var (
		once      = flag.String("once", "", "只跑一次：daily | monthly | all")
		dryRun    = flag.Bool("dry-run", false, "只列出待处理实例，不写库、不建目录")
		dailyAt   = flag.String("daily-at", envOr("RECONCILE_DAILY_AT", "02:10"), "每日对账时间 HH:MM")
		monthlyAt = flag.String("monthly-at", envOr("RECONCILE_MONTHLY_AT", "02:40"), "每月对账时间 HH:MM")
	)
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "配置不合法:", err)
		os.Exit(2)
	}
	log := logging.Setup(cfg.LogLevel)

	approval := dingtalk.NewApprovalClient(cfg)
	if approval == nil {
		log.Error("缺少审批应用凭据，无法对账")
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
	dav := nextcloud.New(nextcloud.Config{
		BaseURL: cfg.NextcloudBase, User: cfg.NextcloudUser, Password: cfg.NextcloudPassword,
		Root: cfg.NextcloudRoot, Timeout: cfg.NextcloudTimeout,
	})
	contractsync.ConfigureFiles(&contractsync.FileSync{
		Store: st, DAV: dav, Approval: approval, Cfg: cfg, Log: log,
	})

	run := func(start, end time.Time, label string) {
		stats, err := reconcile.Run(ctx, st, approval, cfg.ContractProcessCode, start, end, *dryRun, log)
		if err != nil {
			log.Error(label+"对账失败", "error", err)
			return
		}
		log.Info(label+"对账完成", "total", stats.Total, "ok", stats.OK,
			"skipped", stats.Skipped, "failed", stats.Failed)
	}
	runDaily := func() {
		now := time.Now()
		run(startOfDay(now).AddDate(0, 0, -1), now, "每日")
	}
	runMonthly := func() {
		now := time.Now()
		run(now.AddDate(0, 0, -30), now, "每月")
	}

	switch *once {
	case "daily":
		runDaily()
		return
	case "monthly":
		runMonthly()
		return
	case "all":
		runDaily()
		runMonthly()
		return
	case "":
		// 守护模式，见下
	default:
		fmt.Fprintln(os.Stderr, "-once 只能是 daily / monthly / all")
		os.Exit(2)
	}

	dailyClock, err := parseClock(*dailyAt)
	if err != nil {
		log.Warn("每日对账时间不合法，改用 02:10", "value", *dailyAt, "error", err)
		dailyClock = clock{2, 10}
	}
	monthlyClock, err := parseClock(*monthlyAt)
	if err != nil {
		log.Warn("每月对账时间不合法，改用 02:40", "value", *monthlyAt, "error", err)
		monthlyClock = clock{2, 40}
	}

	lastDaily, lastMonthly := "", ""
	check := func(now time.Time) {
		day := now.Format("2006-01-02")
		if lastDaily != day && !now.Before(dailyClock.at(now)) {
			lastDaily = day
			runDaily()
		}
		month := now.Format("2006-01")
		// 1 号 02:40 之后跑；容器在 1 号停机时，2、3 号启动会补跑一次。
		if now.Day() <= 3 && lastMonthly != month && !now.Before(monthlyClock.at(now)) {
			lastMonthly = month
			runMonthly()
		}
	}

	log.Info("对账服务已启动", "daily_at", dailyClock.String(), "monthly_at", monthlyClock.String(), "dry_run", *dryRun)
	check(time.Now())

	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Info("对账服务已停止")
			return
		case now := <-tick.C:
			check(now)
		}
	}
}

type clock struct{ hour, minute int }

func (c clock) String() string { return fmt.Sprintf("%02d:%02d", c.hour, c.minute) }

func (c clock) at(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), c.hour, c.minute, 0, 0, t.Location())
}

func parseClock(value string) (clock, error) {
	var c clock
	_, err := fmt.Sscanf(value, "%d:%d", &c.hour, &c.minute)
	if err != nil {
		return c, err
	}
	if c.hour < 0 || c.hour > 23 || c.minute < 0 || c.minute > 59 {
		return c, fmt.Errorf("时间超出范围")
	}
	return c, nil
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
