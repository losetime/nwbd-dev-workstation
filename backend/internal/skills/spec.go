package skills

import (
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// InputSpec 是技能声明的单个输入项。
//
// source 取值：
//   - platform：平台自动准备（kind=contract/plan/background）
//   - upstream：从上游任务产出带入（from 为空时取任务实际前置依赖）
//   - upload：必须由用户上传
//   - optional：可选补充
type InputSpec struct {
	Key         string   `yaml:"key" json:"key"`
	Title       string   `yaml:"title" json:"title"`
	Description string   `yaml:"description" json:"description"`
	Required    bool     `yaml:"required" json:"required"`
	Accept      []string `yaml:"accept" json:"accept"`
	Source      string   `yaml:"source" json:"source"`
	From        []string `yaml:"from" json:"from"`
	Kind        string   `yaml:"kind" json:"kind"`
	// Match 是 upstream 取件时的产出文件名包含过滤：同一上游任务有多个同扩展名
	// 产出时（如归零任务同时交付归零报告和修改版文档），用它精确命中要带入的文件。
	Match string `yaml:"match" json:"match,omitempty"`
	// SkipSections 是上游输入被平台标记为 skipped 时需要标注“阶段跳过”的正文章节号。
	SkipSections []string `yaml:"skip_sections" json:"skip_sections,omitempty"`
}

// Manifest 是 SKILL.md frontmatter 中平台关心的部分。
type Manifest struct {
	Name        string
	Description string
	// InputsDeclared 表示技能显式声明了 inputs；Inputs 为空且 Declared 为 true 表示 inputs: optional/none。
	InputsDeclared bool
	Inputs         []InputSpec
	// MultiOutput 表示技能会交付多份文件（outputs: multiple），平台保存全部交付物。
	MultiOutput bool
}

// ReadManifest 读取技能目录下的 SKILL.md 并解析 frontmatter。
func ReadManifest(dir string) (Manifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return Manifest{}, err
	}
	return ParseManifest(string(data))
}

// ParseManifest 解析 SKILL.md 文本。
func ParseManifest(text string) (Manifest, error) {
	var m Manifest
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return m, nil
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return m, nil
	}
	var raw struct {
		Name        string    `yaml:"name"`
		Description string    `yaml:"description"`
		Inputs      yaml.Node `yaml:"inputs"`
		Outputs     yaml.Node `yaml:"outputs"`
	}
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "\n")), &raw); err != nil {
		return m, err
	}
	m.Name = strings.TrimSpace(raw.Name)
	m.Description = strings.TrimSpace(raw.Description)
	if raw.Outputs.Kind == yaml.ScalarNode {
		switch strings.ToLower(strings.Trim(strings.TrimSpace(raw.Outputs.Value), `"'`)) {
		case "multiple", "multi", "all":
			m.MultiOutput = true
		}
	} else if raw.Outputs.Kind == yaml.SequenceNode {
		m.MultiOutput = true
	}

	switch raw.Inputs.Kind {
	case 0:
		return m, nil
	case yaml.ScalarNode:
		// 兼容旧写法：inputs: optional / none / required
		m.InputsDeclared = true
		return m, nil
	case yaml.SequenceNode:
		var specs []InputSpec
		if err := raw.Inputs.Decode(&specs); err != nil {
			return m, err
		}
		m.InputsDeclared = true
		for i := range specs {
			specs[i] = normalizeInputSpec(specs[i])
		}
		m.Inputs = specs
		return m, nil
	default:
		return m, nil
	}
}

func normalizeInputSpec(spec InputSpec) InputSpec {
	spec.Key = strings.TrimSpace(spec.Key)
	spec.Title = strings.TrimSpace(spec.Title)
	if spec.Title == "" {
		spec.Title = spec.Key
	}
	spec.Description = strings.TrimSpace(spec.Description)
	spec.Source = strings.ToLower(strings.TrimSpace(spec.Source))
	spec.Kind = strings.ToLower(strings.TrimSpace(spec.Kind))
	spec.Match = strings.TrimSpace(spec.Match)
	if spec.Source == "" {
		if spec.Required {
			spec.Source = "upload"
		} else {
			spec.Source = "optional"
		}
	}
	accept := make([]string, 0, len(spec.Accept))
	for _, ext := range spec.Accept {
		ext = strings.ToLower(strings.TrimSpace(ext))
		if ext == "" {
			continue
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		accept = append(accept, ext)
	}
	spec.Accept = accept
	for i := range spec.From {
		spec.From[i] = strings.ToUpper(strings.TrimSpace(spec.From[i]))
	}
	sections := make([]string, 0, len(spec.SkipSections))
	for _, sec := range spec.SkipSections {
		sec = strings.TrimSpace(sec)
		if sec != "" {
			sections = append(sections, sec)
		}
	}
	spec.SkipSections = sections
	return spec
}
