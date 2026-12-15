package store

import (
	"testing"

	"nwbd-dev-workstation/internal/plandoc"
)

func TestPlanApplyFromDocRisks(t *testing.T) {
	doc := plandoc.Document{
		Risks: []plandoc.RiskRow{
			{Type: "进度", Description: "合同工期紧张", Solution: "提前启动长周期采购", Note: "依据合同工期条款"},
			{Type: "未知类型", Description: "数据迁移风险", Solution: ""},
			{Type: "技术", Description: "   ", Solution: "忽略空描述"},
		},
	}
	apply := PlanApplyFromDoc(doc)
	if len(apply.Risks) != 2 {
		t.Fatalf("风险数量 = %d, 期望 2: %+v", len(apply.Risks), apply.Risks)
	}
	first := apply.Risks[0]
	if first.Type != "进度" || first.Title != "合同工期紧张" || first.Action != "提前启动长周期采购" ||
		first.Description != "合同工期紧张\n备注：依据合同工期条款" || first.Level != "中" || first.SourceKey == "" {
		t.Fatalf("第一条风险映射错误: %+v", first)
	}
	second := apply.Risks[1]
	if second.Type != "其他" || second.SourceKey == "" || second.SourceKey == first.SourceKey {
		t.Fatalf("第二条风险映射错误: %+v", second)
	}
}
