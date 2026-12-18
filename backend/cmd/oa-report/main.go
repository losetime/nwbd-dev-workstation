// Command oa-report 全量上报研发部工作台能力清单到总体工作台。
//
// 用法：配置 NWBD_WS_OA_APP_ID / NWBD_WS_OA_APP_SECRET / NWBD_WS_OA_BASE_URL 后执行：
//
//	oa-report
//
// 请求体不包含 workspace（由凭据推导）；上报不等于授权，新能力需总体管理员裁决后生效。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/logging"
	"nwbd-dev-workstation/internal/oa"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "配置不合法：", err)
		os.Exit(1)
	}
	log := logging.Setup(cfg.LogLevel)
	if !cfg.OACredentialsReady() {
		fmt.Fprintln(os.Stderr, "未配置总体应用凭据：请设置 NWBD_WS_OA_APP_ID 与 NWBD_WS_OA_APP_SECRET")
		os.Exit(1)
	}
	client := oa.NewClient(oa.Options{
		BaseURL:        cfg.OABaseURL,
		AppID:          cfg.OAAppID,
		AppSecret:      cfg.OAAppSecret,
		Workspace:      cfg.OAWorkspace,
		ConnectTimeout: cfg.OATimeoutConnect,
		ReadTimeout:    cfg.OATimeoutRead,
		Log:            log,
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(maxInt(30, int(cfg.OATimeoutConnect.Seconds()+cfg.OATimeoutRead.Seconds())+5))*time.Second)
	defer cancel()
	caps := oa.RegistryCapabilities()
	result, err := client.ReportCapabilities(ctx, caps)
	if err != nil {
		fmt.Fprintln(os.Stderr, "能力上报失败：", err)
		os.Exit(1)
	}
	summary := map[string]any{
		"workspace":  client.Workspace(),
		"count":      len(caps),
		"registered": result.Registered,
		"added":      result.Added,
		"changed":    result.Changed,
		"unchanged":  result.Unchanged,
		"drift":      result.Drift,
	}
	pretty, _ := json.MarshalIndent(summary, "", "  ")
	fmt.Println(string(pretty))
	log.Info("能力清单全量上报完成", "workspace", client.Workspace(), "count", len(caps),
		"registered", result.Registered, "added", len(result.Added), "changed", len(result.Changed),
		"unchanged", len(result.Unchanged), "drift", len(result.Drift))
	if len(result.Added) > 0 || len(result.Changed) > 0 || len(result.Drift) > 0 {
		fmt.Println("提示：上报不等于授权，请总体管理员在「能力与菜单变更」中裁决并授权角色后生效。")
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
