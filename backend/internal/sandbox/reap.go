package sandbox

import (
	"context"
	"strings"
)

// ReapExited 清理已退出的一次性沙箱容器。
//
// 沙箱容器本该在 Run() 结束时由 defer docker rm -f 回收；若 runner 在执行期间
// 被重启或杀死，defer 不会执行，容器会以 Exited/Created 状态残留并占用磁盘。
// 这里按容器名前缀 nwbd-sbx 扫描，只删除已退出的容器，正在运行的一律不动。
func (r *Runner) ReapExited(ctx context.Context) (int, error) {
	out, err := r.docker(ctx, "ps", "-a",
		"--filter", "name=nwbd-sbx",
		"--filter", "status=exited",
		"--filter", "status=created",
		"--format", "{{.ID}}")
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, id := range strings.Fields(out) {
		if _, err := r.docker(ctx, "rm", "-f", id); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}
