package store

import "testing"

func TestDefaultTaskEnabled(t *testing.T) {
	// 合同实施项目：核心任务默认生成
	for _, code := range []string{"TT01", "TT07", "TT10", "TT15", "TT17", "TT31", "TT32", "TT33", "TT34"} {
		if !DefaultTaskEnabled("合同实施项目", code) {
			t.Errorf("合同实施项目 %s 应默认生成", code)
		}
	}
	// 非核心任务默认跳过
	for _, code := range []string{"TT03", "TT09", "TT12", "TT13", "TT14", "TT16", "TT21", "TT22", "TT26", "TT27"} {
		if DefaultTaskEnabled("合同实施项目", code) {
			t.Errorf("合同实施项目 %s 应默认跳过", code)
		}
	}
	// 其它项目类型不受影响
	if !DefaultTaskEnabled("平台自建项目", "TT03") {
		t.Error("其它项目类型应保持全部生成")
	}
}
