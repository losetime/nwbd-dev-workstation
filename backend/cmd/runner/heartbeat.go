package main

import (
	"context"
	"sync"
	"time"

	"nwbd-dev-workstation/internal/store"
)

// startRunHeartbeat 为一次执行启动独立心跳。
//
// 心跳只表示 runner 还在盯着这个 run，不依赖沙箱日志或模型输出；
// 进度文本仍由沙箱/模型侧单独更新。
func startRunHeartbeat(ctx context.Context, st *store.Store, runID string) func() {
	done := make(chan struct{})
	var once sync.Once
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		beat := func() {
			beatCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = st.TouchRun(beatCtx, runID)
		}
		beat()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				beat()
			}
		}
	}()
	return func() {
		once.Do(func() { close(done) })
	}
}
