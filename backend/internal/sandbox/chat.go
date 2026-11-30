package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ChatRun 是一次任务对话执行。
type ChatRun struct {
	TaskID    string
	Message   string
	Session   string
	WorkDir   string
	Timeout   time.Duration
	ModelBase string
	ModelName string
	ModelKey  string
}

// ChatResult 是对话执行结果。
type ChatResult struct {
	Status   string
	Reply    string
	Message  string
	Session  string
	Logs     string
	WorkDir  string
	Duration time.Duration
}

// RunChat 在临时容器里执行一轮对话；工作区由调用方准备好，结果写回同一目录。
func (r *Runner) RunChat(ctx context.Context, in ChatRun) (*ChatResult, error) {
	if !r.Enabled() {
		return nil, errors.New("沙箱未启用")
	}
	if err := r.ensureImage(ctx); err != nil {
		return nil, err
	}
	timeout := in.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Minute
	}
	if err := os.WriteFile(filepath.Join(in.WorkDir, "CHAT_MESSAGE.txt"), []byte(in.Message), 0o644); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(in.WorkDir, "logs"), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(in.WorkDir, "output"), 0o755); err != nil {
		return nil, err
	}

	name := fmt.Sprintf("nwbd-chat-%s-%d", safeName(in.TaskID), time.Now().UnixNano())
	_, _ = r.docker(ctx, "rm", "-f", name)

	args := []string{
		"create", "--name", name,
		"--network", r.cfg.Network,
		"--memory", r.cfg.Memory,
		"--cpus", r.cfg.CPUs,
		"--pids-limit", fmt.Sprint(r.cfg.PidsLimit),
		"--security-opt", "no-new-privileges",
		"--entrypoint", "python3",
		"-e", "NWBD_MODEL_BASE=" + in.ModelBase,
		"-e", "NWBD_MODEL_NAME=" + in.ModelName,
		"-e", "NWBD_MODEL_KEY=" + in.ModelKey,
		"-e", "NWBD_CHAT_SESSION=" + in.Session,
		"-e", "PYTHONIOENCODING=utf-8",
		"-e", "LANG=C.UTF-8",
	}
	if host := strings.TrimSpace(r.cfg.ExtraHost); host != "" {
		args = append(args, "--add-host", host)
	}
	args = append(args, r.cfg.Image, "/app/chat.py")
	if out, err := r.docker(ctx, args...); err != nil {
		return nil, fmt.Errorf("创建对话容器失败：%w（%s）", err, tail(out, 300))
	}
	defer func() { _, _ = r.docker(context.Background(), "rm", "-f", name) }()

	if out, err := r.docker(ctx, "cp", in.WorkDir+string(os.PathSeparator)+".", name+":/workspace"); err != nil {
		return nil, fmt.Errorf("导入对话工作区失败：%w（%s）", err, tail(out, 300))
	}

	started := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, startErr := r.docker(runCtx, "start", "-a", name)
	result := &ChatResult{WorkDir: in.WorkDir, Duration: time.Since(started)}

	// 无论成功失败都取回工作区，超时也保留，方便继续。
	_, _ = r.docker(context.Background(), "cp", name+":/workspace/output", filepath.Join(in.WorkDir, "output"))
	_, _ = r.docker(context.Background(), "cp", name+":/workspace/.home", filepath.Join(in.WorkDir, ".home"))
	_, _ = r.docker(context.Background(), "cp", name+":/workspace/chat_result.json", filepath.Join(in.WorkDir, "chat_result.json"))
	result.Logs = tail(out, 4000)
	_ = os.WriteFile(filepath.Join(in.WorkDir, "logs", "chat.log"), []byte(out), 0o644)

	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		result.Status = "failed"
		result.Message = fmt.Sprintf("对话超过 %s，已终止；工作区已保留", timeout)
		return result, nil
	}
	if startErr != nil && strings.TrimSpace(out) == "" {
		result.Status = "failed"
		result.Message = "对话容器启动失败：" + startErr.Error()
		return result, nil
	}

	payload, err := os.ReadFile(filepath.Join(in.WorkDir, "chat_result.json"))
	if err != nil {
		result.Status = "failed"
		result.Message = "对话没有返回结果" + errorHint(result.Logs)
		return result, nil
	}
	var parsed struct {
		Status  string `json:"status"`
		Reply   string `json:"reply"`
		Message string `json:"message"`
		Session string `json:"session_id"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		result.Status = "failed"
		result.Message = "对话结果无法解析：" + err.Error()
		return result, nil
	}
	result.Status = parsed.Status
	if result.Status != "success" {
		result.Status = "failed"
	}
	result.Reply = strings.TrimSpace(parsed.Reply)
	result.Message = strings.TrimSpace(parsed.Message)
	result.Session = strings.TrimSpace(parsed.Session)
	if result.Session == "" {
		result.Session = in.Session
	}
	if result.Status == "success" && result.Reply == "" {
		result.Reply = "（没有返回文本，去 output/ 看看文件变更）"
	}
	return result, nil
}
