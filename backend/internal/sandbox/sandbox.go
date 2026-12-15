// Package sandbox 在独立容器里执行技能任务。
//
// runner 是控制面：准备 workspace、启动一次性容器、回收结果；
// 沙箱是执行面：不连平台数据库、不认领任务，只读 workspace 里的输入和技能包。
package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Config 是沙箱执行配置。
type Config struct {
	Enabled   bool
	Image     string
	WorkRoot  string
	Network   string
	Memory    string
	CPUs      string
	PidsLimit int
	Timeout   time.Duration
	ExtraHost string
}

// InputFile 是一个技能输入文件。
type InputFile struct {
	Name    string
	Content []byte
}

// InputStatus 是传给技能的输入状态；skipped 表示上游任务按项目配置被跳过。
type InputStatus struct {
	Key              string   `json:"key"`
	Title            string   `json:"title"`
	Status           string   `json:"status"`
	Required         bool     `json:"required"`
	Source           string   `json:"source"`
	FromTaskType     string   `json:"from_task_type,omitempty"`
	SkippedTaskTypes []string `json:"skipped_task_types,omitempty"`
	Note             string   `json:"note,omitempty"`
}

// Job 描述一次技能执行。
type Job struct {
	TaskID       string
	RunID        string
	TaskName     string
	Stage        string
	SkillName    string
	SkillVersion int
	SkillSHA     string
	SkillDir     string
	Inputs       []InputFile
	// InputsOptional 为 true 时技能可以在没有输入文件的情况下执行。
	InputsOptional bool
	InputPlan      []InputStatus
	// ProjectConfig 是项目配置阶段快照（JSON），写入 /workspace/PROJECT_CONFIG.json。
	ProjectConfig  []byte
	Note           string
	ProjectBrief   string
	ModelBase      string
	ModelName      string
	ModelKey       string
	// Progress 由 runner 传入，沙箱执行期间定期收到一条当前步骤说明。
	Progress func(text string)
}

// Result 是沙箱返回的结果。
type Result struct {
	Status   string   // ok / needs_input / failed
	Message  string   // 给用户看的说明（缺什么输入、为什么失败）
	Files    []string // output/ 下的相对路径
	Logs     string   // 执行日志尾部
	Duration time.Duration
	WorkDir  string
}

// OutputFile 是读回的产出文件。
type OutputFile struct {
	Name    string
	Content []byte
}

// Runner 用 docker CLI 启动一次性沙箱容器。
type Runner struct {
	cfg Config
}

// NewRunner 构造沙箱执行器。
func NewRunner(cfg Config) *Runner {
	if cfg.WorkRoot == "" {
		cfg.WorkRoot = filepath.Join(os.TempDir(), "nwbd-workspaces")
	}
	if cfg.Image == "" {
		cfg.Image = "nwbd-sandbox:latest"
	}
	if cfg.Network == "" {
		cfg.Network = "host"
	}
	if cfg.Memory == "" {
		cfg.Memory = "4g"
	}
	if cfg.CPUs == "" {
		cfg.CPUs = "2"
	}
	if cfg.PidsLimit <= 0 {
		cfg.PidsLimit = 1024
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Minute
	}
	return &Runner{cfg: cfg}
}

// Enabled 表示沙箱是否可用。
func (r *Runner) Enabled() bool {
	return r != nil && r.cfg.Enabled
}

// Run 执行一次技能任务。返回结果时 workspace 仍保留，调用方读完产出后调用 Cleanup。
func (r *Runner) Run(ctx context.Context, job Job) (*Result, error) {
	if !r.Enabled() {
		return nil, errors.New("沙箱未启用")
	}
	if job.SkillDir == "" {
		return nil, errors.New("没有可用的技能包目录")
	}
	if err := r.ensureImage(ctx); err != nil {
		return nil, err
	}

	dir := filepath.Join(r.cfg.WorkRoot, safeName(job.TaskID)+"-"+safeName(job.RunID))
	if err := os.MkdirAll(filepath.Join(dir, "inputs"), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "output"), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "logs"), 0o755); err != nil {
		return nil, err
	}
	// 技能包放到 opencode 的 skills 目录，让 CLI 按 SKILL.md 自动加载。
	skillTarget := filepath.Join(dir, ".opencode", "skills", safeName(job.SkillName))
	if err := copyDir(job.SkillDir, skillTarget); err != nil {
		return nil, fmt.Errorf("复制技能包失败：%w", err)
	}
	for _, input := range job.Inputs {
		name := safeFileName(input.Name)
		if name == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, "inputs", name), input.Content, 0o644); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "NOTES.md"), []byte(job.Note), 0o644); err != nil {
		return nil, err
	}
	if len(job.InputPlan) > 0 {
		raw, err := json.MarshalIndent(job.InputPlan, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "INPUT_PLAN.json"), raw, 0o644); err != nil {
			return nil, err
		}
	}
	if len(job.ProjectConfig) > 0 {
		if err := os.WriteFile(filepath.Join(dir, "PROJECT_CONFIG.json"), job.ProjectConfig, 0o644); err != nil {
			return nil, err
		}
	}
	prompt := buildPrompt(job)
	if err := os.WriteFile(filepath.Join(dir, "PROMPT.md"), []byte(prompt), 0o644); err != nil {
		return nil, err
	}
	if err := writeJobFile(dir, job); err != nil {
		return nil, err
	}

	name := containerName(job.TaskID, job.RunID)
	_, _ = r.docker(ctx, "rm", "-f", name)

	args := []string{
		"create", "--name", name,
		"--network", r.cfg.Network,
		"--memory", r.cfg.Memory,
		"--cpus", r.cfg.CPUs,
		"--pids-limit", fmt.Sprint(r.cfg.PidsLimit),
		"--security-opt", "no-new-privileges",
		"-e", "NWBD_MODEL_BASE=" + job.ModelBase,
		"-e", "NWBD_MODEL_NAME=" + job.ModelName,
		"-e", "NWBD_MODEL_KEY=" + job.ModelKey,
		"-e", "NWBD_SKILL_NAME=" + job.SkillName,
		"-e", "PYTHONIOENCODING=utf-8",
		"-e", "LANG=C.UTF-8",
		"-e", fmt.Sprintf("NWBD_SANDBOX_TIMEOUT_SECONDS=%d", sandboxInnerTimeout(r.cfg.Timeout)),
	}
	if job.InputsOptional {
		args = append(args, "-e", "NWBD_SKILL_INPUTS_OPTIONAL=1")
	}
	// 固定 opencode.ai 的地址：本地和部分云主机的 DNS 会解析到不可达节点。
	if host := strings.TrimSpace(r.cfg.ExtraHost); host != "" {
		args = append(args, "--add-host", host)
	}
	args = append(args, r.cfg.Image)
	if out, err := r.docker(ctx, args...); err != nil {
		return nil, fmt.Errorf("创建沙箱容器失败：%w（%s）", err, tail(out, 400))
	}
	defer func() { _, _ = r.docker(context.Background(), "rm", "-f", name) }()

	if out, err := r.docker(ctx, "cp", dir+string(os.PathSeparator)+".", name+":/workspace"); err != nil {
		return nil, fmt.Errorf("导入工作区失败：%w（%s）", err, tail(out, 400))
	}

	started := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	defer cancel()
	// 心跳：沙箱产出日志后，每 30 秒把最近一步写给 runner。
	if job.Progress != nil {
		stop := make(chan struct{})
		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-runCtx.Done():
					return
				case <-ticker.C:
					out, _ := r.docker(context.Background(), "logs", "--tail", "40", name)
					if line := lastProgressLine(out); line != "" {
						job.Progress(line)
					}
				}
			}
		}()
		defer close(stop)
	}

	startOut, startErr := r.docker(runCtx, "start", "-a", name)
	if runCtx.Err() != nil {
		// 超时或被中止（任务已废弃）都要把沙箱容器杀掉
		_, _ = r.docker(context.Background(), "kill", name)
	}
	result := &Result{Duration: time.Since(started), WorkDir: dir}
	timeoutMessage := ""

	// 把沙箱里 opencode 的日志也带出来，失败时才能看到卡在哪一步。
	_, _ = r.docker(context.Background(), "cp", name+":/workspace/logs/opencode.log",
		filepath.Join(dir, "logs", "opencode.log"))

	// 无论成功失败都尽量把产出、结果和日志取回来。
	_, _ = r.docker(context.Background(), "cp", name+":/workspace/output", filepath.Join(dir, "output"))
	_, _ = r.docker(context.Background(), "cp", name+":/workspace/result.json", filepath.Join(dir, "result.json"))
	logOut, _ := r.docker(context.Background(), "logs", name)
	logs := strings.TrimSpace(startOut + "\n" + logOut)
	if openLog, readErr := os.ReadFile(filepath.Join(dir, "logs", "opencode.log")); readErr == nil && len(openLog) > 0 {
		logs += "\n--- opencode.log ---\n" + string(openLog)
	}
	_ = os.WriteFile(filepath.Join(dir, "logs", "sandbox.log"), []byte(logs), 0o644)
	result.Logs = tail(logs, 8000)

	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		// 超时不再直接判失败：容器可能已经写完产出，只是没来得及写 result.json。
		timeoutMessage = fmt.Sprintf("沙箱执行到达 %s 上限后终止", r.cfg.Timeout)
	}
	if startErr != nil && result.Logs == "" {
		result.Status = "failed"
		result.Message = "沙箱启动失败：" + startErr.Error()
		return result, nil
	}

	files, err := collectOutput(dir)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		// 技能脚本常把成品写在 work/ 里再复制到 output；超时或漏复制时从 work 兜底回收。
		_, _ = r.docker(context.Background(), "cp", name+":/workspace/work", filepath.Join(dir, "work"))
		files = promoteWorkOutput(dir)
	}
	result.Files = files

	payload, err := os.ReadFile(filepath.Join(dir, "result.json"))
	if err != nil {
		// 沙箱没写 result.json：能产出文件就算成功，否则算失败。
		if len(files) > 0 {
			result.Status = "ok"
			result.Message = "沙箱产出：" + strings.Join(files, "、")
			if timeoutMessage != "" {
				result.Message += "（" + timeoutMessage + "，产出已回收）"
			}
			return result, nil
		}
		result.Status = "failed"
		if timeoutMessage != "" {
			result.Message = timeoutMessage
			return result, nil
		}
		result.Message = "沙箱没有返回 result.json" + errorHint(result.Logs)
		return result, nil
	}
	var parsed struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		result.Status = "failed"
		result.Message = "沙箱结果无法解析：" + err.Error()
		return result, nil
	}
	switch parsed.Status {
	case "ok", "needs_input", "failed":
		result.Status = parsed.Status
	default:
		result.Status = "failed"
	}
	result.Message = strings.TrimSpace(parsed.Message)
	if result.Status == "ok" && timeoutMessage != "" {
		result.Message += "（" + timeoutMessage + "，产出已回收）"
	}
	if result.Status == "ok" && len(files) == 0 {
		result.Status = "failed"
		result.Message = "沙箱报告成功但没有产出文件"
	}
	return result, nil
}

// ReadOutputs 读取产出文件。
func ReadOutputs(dir string, files []string) ([]OutputFile, error) {
	out := make([]OutputFile, 0, len(files))
	for _, rel := range files {
		clean := filepath.Clean(rel)
		if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			continue
		}
		content, err := os.ReadFile(filepath.Join(dir, "output", clean))
		if err != nil {
			return nil, err
		}
		out = append(out, OutputFile{Name: clean, Content: content})
	}
	return out, nil
}

// Cleanup 删除 workspace。输入文件在任务完成时另行清理。
func (r *Runner) Cleanup(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	_ = os.RemoveAll(dir)
}

func (r *Runner) ensureImage(ctx context.Context) error {
	if out, err := r.docker(ctx, "image", "inspect", r.cfg.Image, "--format", "{{.Id}}"); err != nil {
		return fmt.Errorf("沙箱镜像 %s 不存在，请先构建：%s", r.cfg.Image, tail(out, 200))
	}
	return nil
}

func (r *Runner) docker(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}

func collectOutput(dir string) ([]string, error) {
	root := filepath.Join(dir, "output")
	var files []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// promoteWorkOutput 从 work/ 里挑出可交付文件复制到 output/，返回相对路径。
func promoteWorkOutput(dir string) []string {
	work := filepath.Join(dir, "work")
	output := filepath.Join(dir, "output")
	deliverables := map[string]bool{".pptx": true, ".docx": true, ".pdf": true, ".xlsx": true}
	var out []string
	err := filepath.Walk(work, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		base := filepath.Base(path)
		ext := strings.ToLower(filepath.Ext(base))
		if !deliverables[ext] && !strings.EqualFold(base, "qa.md") {
			return nil
		}
		target := filepath.Join(output, base)
		content, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if err := os.WriteFile(target, content, 0o644); err != nil {
			return nil
		}
		out = append(out, base)
		return nil
	})
	if err != nil {
		return nil
	}
	sort.Strings(out)
	return out
}

func writeJobFile(dir string, job Job) error {
	payload := map[string]any{
		"task_id": job.TaskID,
		"run_id":  job.RunID,
		"name":    job.TaskName,
		"stage":   job.Stage,
		"skill": map[string]any{
			"name": job.SkillName, "version": job.SkillVersion, "sha256": job.SkillSHA,
		},
		"model": map[string]any{"name": job.ModelName},
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "job.json"), raw, 0o644)
}

func buildPrompt(job Job) string {
	var b strings.Builder
	b.WriteString("# 平台沙箱技能任务\n\n")
	fmt.Fprintf(&b, "任务：%s\n阶段：%s\n技能：%s（v%d）\n\n", job.TaskName, job.Stage, job.SkillName, job.SkillVersion)
	if strings.TrimSpace(job.ProjectBrief) != "" {
		b.WriteString("项目与任务背景：\n")
		b.WriteString(job.ProjectBrief)
		b.WriteString("\n\n")
	}
	b.WriteString("工作区约定：\n")
	b.WriteString("- 技能包（先完整读 SKILL.md）：/workspace/.opencode/skills/" + job.SkillName + "/\n")
	b.WriteString("- 输入文件：/workspace/inputs/（内容文档、样式模板等都在这里）\n")
	b.WriteString("- 用户备注：/workspace/NOTES.md\n")
	if len(job.InputPlan) > 0 {
		b.WriteString("- 输入状态：/workspace/INPUT_PLAN.json（status=skipped 表示上游任务已按项目配置跳过，不要求补充，按技能规则标注阶段跳过）\n")
	}
	if len(job.ProjectConfig) > 0 {
		b.WriteString("- 项目配置：/workspace/PROJECT_CONFIG.json（项目配置确认的有效阶段清单；涉及阶段/进度计划的文档必须严格按其中 stages 的顺序、数量、名称生成，不得包含未启用阶段）\n")
	}
	b.WriteString("- 产出目录：/workspace/output/（所有交付文件必须写在这里）\n\n")
	if len(job.InputPlan) > 0 {
		b.WriteString("输入状态清单：\n")
		for _, item := range job.InputPlan {
			extra := ""
			if item.FromTaskType != "" {
				extra = "，来源 " + item.FromTaskType
			}
			if len(item.SkippedTaskTypes) > 0 {
				extra += "，已跳过 " + strings.Join(item.SkippedTaskTypes, "、")
			}
			if item.Note != "" {
				extra += "，" + item.Note
			}
			fmt.Fprintf(&b, "- %s（%s）：%s%s\n", item.Title, item.Key, item.Status, extra)
		}
		b.WriteString("\n")
	}
	b.WriteString("执行规则（必须遵守）：\n")
	b.WriteString("1. 用户当前不在线，禁止提问、禁止等待确认；备注没有明确要求确认时，自行决定并继续。\n")
	b.WriteString("2. 缺少必要输入（例如没有内容文档或没有样式模板）时，不要猜测生成，直接输出一行 NEEDS_INPUT: <缺什么，需要用户补什么>，然后停止；输入状态为 skipped 的不算缺失，按技能规则标注阶段跳过。\n")
	b.WriteString("3. 按技能的脚本和流程执行，能跑脚本就不要手写替代实现；技能要求的检查结果写入 /workspace/output/qa.md。\n")
	b.WriteString("4. 最终产出文件名使用任务名，不要用英文占位名；完成后输出一行 DONE: <文件名>。\n")
	b.WriteString("5. 出现无法继续的错误时输出一行 FAILED: <原因>。\n")
	b.WriteString("6. 总时长控制在 25 分钟内：模板探测和内容映射各做一次，视觉 QA 只抽查关键页，不要反复全量重排；" +
		"时间不够时交付当前最好的完整版本，并在 qa.md 记录未完成的检查项。\n")
	b.WriteString("7. 正文里不要留「待明确」「待补充」「TODO」「XX」「占位」这类未完成表述；" +
		"缺数据时用输入文档里的事实或从项目背景推断并写清依据，确实无法确定的统一写进 qa.md 的「待确认」清单，不要放进正文。\n")
	b.WriteString("8. 封面和目录必须与产出页数、章节一一对应：目录列出的章节正文必须都有，正文页码与总页数一致。\n")
	return b.String()
}

func containerName(taskID, runID string) string {
	tail := runID
	if len(tail) > 8 {
		tail = tail[len(tail)-8:]
	}
	return "nwbd-sbx-" + strings.ToLower(safeName(taskID)) + "-" + strings.ToLower(tail)
}

func safeName(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	out := b.String()
	if out == "" {
		out = "job"
	}
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

func safeFileName(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	name = filepath.Base(name)
	name = strings.ReplaceAll(name, string(os.PathSeparator), "_")
	if name == "." || name == ".." {
		return ""
	}
	return name
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, content, info.Mode().Perm()|0o200)
	})
}

func tail(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len(text) <= limit {
		return text
	}
	return "…" + text[len(text)-limit:]
}

var ansiPattern = regexp.MustCompile("\x1b\\[[0-9;]*[a-zA-Z]")

// lastProgressLine 从沙箱日志里取最近一条有效步骤，给待办页显示"当前在干嘛"。
func lastProgressLine(logs string) string {
	clean := ansiPattern.ReplaceAllString(logs, "")
	lines := strings.Split(clean, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(line, "[sandbox]") {
			continue
		}
		runes := []rune(line)
		if len(runes) > 160 {
			line = string(runes[:160]) + "…"
		}
		return line
	}
	return ""
}

func errorHint(logs string) string {
	if strings.TrimSpace(logs) == "" {
		return ""
	}
	return "：" + tail(logs, 600)
}

// CopyDir 复制目录（工作区/技能包复制给对话使用）。
func CopyDir(src, dst string) error { return copyDir(src, dst) }

// sandboxInnerTimeout 给沙箱内部执行留出 60 秒余量，先于 runner 超时退出并写日志。
func sandboxInnerTimeout(total time.Duration) int {
	seconds := int(total.Seconds()) - 60
	if seconds < 60 {
		seconds = int(total.Seconds())
	}
	if seconds < 1 {
		seconds = 60
	}
	return seconds
}
