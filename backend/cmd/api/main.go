// Command api 启动 HTTP 服务：迁移数据库、提供登录与用户接口。
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/api"
	"nwbd-dev-workstation/internal/approvalcache"
	"nwbd-dev-workstation/internal/auth"
	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/contractsync"
	"nwbd-dev-workstation/internal/db"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/logging"
	"nwbd-dev-workstation/internal/nextcloud"
	"nwbd-dev-workstation/internal/oa"
	"nwbd-dev-workstation/internal/org"
	"nwbd-dev-workstation/internal/skills"
	"nwbd-dev-workstation/internal/store"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("配置不合法", "error", err)
		os.Exit(1)
	}
	log := logging.Setup(cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := connectWithRetry(ctx, cfg.DatabaseURL, log)
	if err != nil {
		log.Error("数据库不可用", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		log.Error("数据库迁移失败", "error", err)
		os.Exit(1)
	}
	log.Info("数据库迁移完成")

	st := store.New(pool)
	st.SetOATaskSyncEnabled(cfg.OATaskSyncEnabled)
	client := dingtalk.NewClient(cfg)
	approvalClient := dingtalk.NewApprovalClient(cfg)
	approvalCache := approvalcache.New(st, approvalClient, cfg, log)
	authService := auth.NewService(cfg, st, client, log)
	var oaClient *oa.Client
	if cfg.OAEnabled {
		if !cfg.OACredentialsReady() {
			log.Warn("NWBD_WS_OA_ENABLED=true 但未配置 NWBD_WS_OA_APP_ID / NWBD_WS_OA_APP_SECRET，总体调用将失败关闭")
		}
		oaClient = oa.NewClient(oa.Options{
			BaseURL:        cfg.OABaseURL,
			AppID:          cfg.OAAppID,
			AppSecret:      cfg.OAAppSecret,
			Workspace:      cfg.OAWorkspace,
			ConnectTimeout: cfg.OATimeoutConnect,
			ReadTimeout:    cfg.OATimeoutRead,
			Log:            log,
		})
		authService.SetOAClient(oaClient)
	}
	skillsClient := skills.NewClient(cfg.SkillsBase, cfg.SkillsToken, cfg.SkillsTimeout)

	// 手工补建/同步项目目录时也要能落到 Nextcloud。
	dav := nextcloud.New(nextcloud.Config{
		BaseURL: cfg.NextcloudBase, User: cfg.NextcloudUser, Password: cfg.NextcloudPassword,
		Root: cfg.NextcloudRoot, Timeout: cfg.NextcloudTimeout,
	})
	if dav.Enabled() {
		contractsync.ConfigureFiles(&contractsync.FileSync{
			Store: st, DAV: dav, Commenter: approvalCache, Cfg: cfg, Log: log,
		})
	}

	orgService := org.NewService(st, client, log)

	apiHandler := api.New(cfg, st, authService, orgService, dav, skillsClient, approvalCache, log)
	if oaClient != nil {
		apiHandler.SetOAClient(oaClient)
	}
	handler := apiHandler.Router()
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		// 产出上传/下载要经过文件管理转发，给足大文件时间
		ReadTimeout:  300 * time.Second,
		WriteTimeout: 300 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	go func() {
		log.Info("API 已启动", "addr", cfg.HTTPAddr, "env", cfg.Environment)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("HTTP 服务异常退出", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	log.Info("收到停止信号，正在关闭")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Error("优雅关闭失败", "error", err)
	}
	log.Info("API 已停止")
}

// connectWithRetry 等待数据库就绪，避免容器启动顺序造成的假失败。
func connectWithRetry(ctx context.Context, databaseURL string, log *slog.Logger) (*pgxpool.Pool, error) {
	var lastErr error
	for attempt := 1; attempt <= 30; attempt++ {
		pool, err := db.Connect(ctx, databaseURL)
		if err == nil {
			return pool, nil
		}
		lastErr = err
		log.Warn("数据库未就绪，稍后重试", "attempt", attempt, "error", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return nil, lastErr
}
