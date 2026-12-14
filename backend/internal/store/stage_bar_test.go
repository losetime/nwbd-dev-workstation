package store

import "testing"

// TestSkipTaskByRules 规则优先级：精确阶段规则 > 空阶段规则 > 项目类型默认值。
func TestSkipTaskByRules(t *testing.T) {
	const projectType = "合同实施项目"
	rules := map[string]map[string]bool{
		"p1": {
			"TT27\x00":         true,  // 空阶段规则：跳过
			"TT27\x00交付试用": false, // 精确阶段规则：不跳过（应压过空阶段规则）
		},
	}

	if skipTaskByRules(rules, "p1", "交付试用", "TT27", projectType) {
		t.Error("精确阶段规则应优先于空阶段规则")
	}
	if !skipTaskByRules(rules, "p1", "合同验收", "TT27", projectType) {
		t.Error("空阶段规则应作用于该类型的所有阶段")
	}
	// 无项目规则时回落到类型默认：TT27 默认跳过、TT01 默认生成。
	if !skipTaskByRules(rules, "p2", "交付试用", "TT27", projectType) {
		t.Error("无规则时应回落到类型默认（TT27 默认跳过）")
	}
	if skipTaskByRules(rules, "p2", "项目策划", "TT01", projectType) {
		t.Error("无规则时应回落到类型默认（TT01 默认生成）")
	}
}
