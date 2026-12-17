package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"nwbd-dev-workstation/internal/sandbox"
)

// reapLoop 每天定时清理已退出的沙箱容器（孤儿容器）。
//
// 沙箱容器在 Run() 结束时靠 defer docker rm -f 回收；runner 执行期间被重启时
// defer 不执行，容器会留在 Exited 状态占磁盘。这里按配置时刻（默认 03:00）
// 每天清一次，判重与补跑逻辑与 reconcile 服务一致：每分钟 tick 一次，
// 当天没跑过且已过点即执行；启动时先 check 一次，覆盖"重启过、当天还没清"。
func reapLoop(ctx context.Context, sbx *sandbox.Runner, at string, log *slog.Logger) {
	reapAt, err := parseReapClock(at)
	if err != nil {
		log.Warn("沙箱清理时刻不合法，改用 03:00", "value", at, "error", err)
		reapAt = reapClock{3, 0}
	}

	last := ""
	check := func(now time.Time) {
		day := now.Format("2006-01-02")
		if last == day || now.Before(reapAt.at(now)) {
			return
		}
		last = day
		n, err := sbx.ReapExited(ctx)
		if err != nil {
			log.Warn("沙箱孤儿容器清理失败", "at", reapAt.String(), "removed", n, "error", err)
			return
		}
		if n > 0 {
			log.Info("已清理退出的沙箱容器", "count", n, "at", reapAt.String())
		}
	}

	log.Info("沙箱清理已启动", "daily_at", reapAt.String())
	check(time.Now())

	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			check(now)
		}
	}
}

type reapClock struct{ hour, minute int }

func (c reapClock) String() string { return fmt.Sprintf("%02d:%02d", c.hour, c.minute) }

func (c reapClock) at(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), c.hour, c.minute, 0, 0, t.Location())
}

func parseReapClock(value string) (reapClock, error) {
	t, err := time.Parse("15:04", value)
	if err != nil {
		return reapClock{}, fmt.Errorf("时间格式应为 HH:MM: %q", value)
	}
	return reapClock{t.Hour(), t.Minute()}, nil
}
