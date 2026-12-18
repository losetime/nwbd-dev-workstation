package config

import "testing"

func TestOADefaultsAreOff(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.OAEnabled || cfg.OATaskSyncEnabled || cfg.OAReconcileEnabled {
		t.Fatalf("OA feature flags must default to false")
	}
	if cfg.OABaseURL != "https://workbench.nwbd.net" || cfg.OAWorkspace != "rd" {
		t.Fatalf("unexpected OA defaults: base=%q workspace=%q", cfg.OABaseURL, cfg.OAWorkspace)
	}
	if cfg.OATimeoutConnect.Seconds() != 5 || cfg.OATimeoutRead.Seconds() != 10 {
		t.Fatalf("unexpected OA timeouts: %v/%v", cfg.OATimeoutConnect, cfg.OATimeoutRead)
	}
	if cfg.OASSOSessionTTL().Hours() != 2 || cfg.OADingTalkSessionTTL().Hours() != 30*24 {
		t.Fatalf("unexpected session TTLs: %v/%v", cfg.OASSOSessionTTL(), cfg.OADingTalkSessionTTL())
	}
	if cfg.OACredentialsReady() {
		t.Fatalf("credentials must be empty by default")
	}
}

func TestOAEnvOverrides(t *testing.T) {
	t.Setenv("NWBD_WS_OA_ENABLED", "true")
	t.Setenv("NWBD_WS_OA_APP_ID", "wb_x")
	t.Setenv("NWBD_WS_OA_APP_SECRET", "secret")
	t.Setenv("NWBD_WS_OA_WORKSPACE", "rd2")
	t.Setenv("NWBD_WS_OA_TASK_SYNC_ENABLED", "true")
	t.Setenv("NWBD_WS_OA_RECONCILE_ENABLED", "true")
	t.Setenv("NWBD_WS_OA_SSO_SESSION_HOURS", "3")
	t.Setenv("NWBD_WS_OA_DINGTALK_SESSION_DAYS", "7")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.OAEnabled || !cfg.OATaskSyncEnabled || !cfg.OAReconcileEnabled || !cfg.OACredentialsReady() {
		t.Fatalf("OA env overrides not applied: %+v", cfg)
	}
	if cfg.OAWorkspace != "rd2" || cfg.OASSOSessionTTL().Hours() != 3 || cfg.OADingTalkSessionTTL().Hours() != 7*24 {
		t.Fatalf("OA workspace/TTL overrides not applied")
	}
}
