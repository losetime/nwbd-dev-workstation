// Package taskpackage 负责把编码/自测试任务拆成可独立执行的模块任务包。
//
// 这里只做“模型拆解”这一层，不依赖 API 或 worker，方便两边复用。
package taskpackage

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"nwbd-dev-workstation/internal/model"
	"nwbd-dev-workstation/internal/store"
)

// Module 是模型拆解出的一个模块。
type Module struct {
	Name         string   `json:"name"`
	Path         string   `json:"path"`
	Allow        []string `json:"allow"`
	Deny         []string `json:"deny"`
	Requirements string   `json:"requirements"`
	Design       string   `json:"design"`
	Acceptance   []string `json:"acceptance"`
	Stack        struct {
		Language  string `json:"language"`
		Framework string `json:"framework"`
		Build     string `json:"build"`
		Test      string `json:"test"`
	} `json:"stack"`
}

const splitPrompt = `你是软件项目的开发负责人，负责把编码/自测试任务拆成可独立执行的模块任务包。

只输出 JSON，不要解释，不要 Markdown 代码块。格式：
{"modules":[{"name":"模块名","path":"代码目录/包路径","allow":["允许改动的目录或文件"],"deny":["禁止改动的目录"],"requirements":"该模块对应的需求要点（1-3句）","design":"该模块对应的设计要点（接口、数据表、关键约束）","acceptance":["可判定的验收项1","验收项2"],"stack":{"language":"","framework":"","build":"","test":""}}]}

规则：
1. 模块按业务能力划分，一个模块能独立编译、独立验收；通常 3-8 个模块。
2. 只输出与任务相关的模块，不要臆造需求里没有的功能。
3. 允许改动范围要具体到目录；公共基础库、依赖版本、数据库迁移默认放入 deny。
4. 验收项必须可判定（能编译、指定测试通过、接口签名不变等），不要写“体验良好”。
5. 信息不足时，按现有文档能推断的范围拆分，不要输出空模块。
6. 自测试任务：模块按“测试范围”拆分，验收项写测试覆盖点与通过标准。`

// Generate 调用模型生成模块清单；requirements/design 由调用方从上游文档抽取。
func Generate(
	ctx context.Context, client *model.Client,
	project *store.Project, task *store.BoardTask,
	requirements, design string,
) ([]Module, error) {
	if client == nil {
		return nil, fmt.Errorf("模型未配置")
	}
	result, err := client.Chat(ctx, "", []model.Message{
		{Role: "system", Content: splitPrompt},
		{Role: "user", Content: BuildInput(project, task, requirements, design)},
	}, 4096)
	if err != nil {
		return nil, err
	}
	return ParseModules(result.Content)
}

// BuildInput 组装拆包提示词。
func BuildInput(project *store.Project, task *store.BoardTask, requirements, design string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "项目：%s（%s，%s）\n", project.Name, project.Code, project.Type)
	fmt.Fprintf(&b, "当前阶段：%s\n", project.CurrentStage)
	fmt.Fprintf(&b, "任务：%s / %s\n", task.TaskType, task.Name)
	if strings.TrimSpace(task.Description) != "" {
		fmt.Fprintf(&b, "任务说明：%s\n", task.Description)
	}
	b.WriteString("\n=== 需求文档摘录 ===\n")
	if requirements == "" {
		b.WriteString("（未找到需求文档，请按任务名称和项目类型合理推断）\n")
	} else {
		b.WriteString(truncateRunes(requirements, 12000))
		b.WriteString("\n")
	}
	b.WriteString("\n=== 设计文档摘录 ===\n")
	if design == "" {
		b.WriteString("（未找到设计文档，请按需求摘录推断模块划分）\n")
	} else {
		b.WriteString(truncateRunes(design, 12000))
		b.WriteString("\n")
	}
	b.WriteString("\n请输出模块任务包 JSON。")
	return b.String()
}

// ParseModules 解析模型输出；只保留有名称的模块，并给空验收项补默认值。
func ParseModules(content string) ([]Module, error) {
	text := strings.TrimSpace(content)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	text = strings.TrimSpace(text)
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("模型没有返回 JSON")
	}
	var payload struct {
		Modules []Module `json:"modules"`
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &payload); err != nil {
		return nil, err
	}
	out := make([]Module, 0, len(payload.Modules))
	for _, m := range payload.Modules {
		m.Name = strings.TrimSpace(m.Name)
		if m.Name == "" {
			continue
		}
		if len(m.Acceptance) == 0 {
			m.Acceptance = []string{"构建通过", "相关测试通过"}
		}
		out = append(out, m)
	}
	return out, nil
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}
