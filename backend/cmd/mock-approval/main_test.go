package main

import (
	"testing"
	"time"
)

func TestProjectGroupsLockedAttachesApprovalsToProject(t *testing.T) {
	base := time.Date(2026, 12, 15, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	s := &server{instances: map[string]*instance{
		"contract-1": {
			ID: "contract-1", Title: "刘玉婷提交的03_销售合同签订", Status: "COMPLETED",
			Result: "agree", OriginatorID: "17125394869227702", CreateTime: base,
			ProcessCode: contractProcessCode(), Node: 1, Nodes: contractNodes,
			Form: []formValue{
				{Name: "项目代号", Value: "26HT900"},
				{Name: "合同名称", Value: "课程考核管理系统"},
				{Name: "甲方单位", Value: "陆军工程大学"},
				{Name: "合同金额（元）", Value: "996000"},
				{Name: "项目经理（项目部经理指派）", Value: "朱凯亮"},
			},
		},
		"plan-1": {
			ID: "plan-1", Title: "mock提交的04_项目策划流程", Status: "RUNNING",
			OriginatorID: "17361269875072498", CreateTime: base.Add(time.Minute),
			ProcessCode: planProcessCode(), Node: 2, Nodes: planningNodes,
			Form: []formValue{
				{Name: "项目名称", Value: "课程考核管理系统"},
				{Name: "项目代号", Value: "contract-1"},
				{Name: "客户单位", Value: "陆军工程大学"},
				{Name: "项目经理", Value: `["17361269875072498"]`},
			},
		},
		"proc-1": {
			ID: "proc-1", Title: "mock提交的采购审批", Status: "RUNNING",
			CreateTime: base.Add(2 * time.Minute), ProcessCode: procurementProcessCode(),
			Node: 1, Nodes: procurementNodes,
			Form: []formValue{{Name: "项目编号", Value: "contract-1"}},
		},
		"change-1": {
			ID: "change-1", Title: "mock提交的变更审批", Status: "COMPLETED", Result: "agree",
			CreateTime: base.Add(3 * time.Minute), ProcessCode: changeProcessCode(),
			Node: 1, Nodes: changeNodes,
			Form: []formValue{{Name: "项目代号", Value: "contract-1"}, {Name: "变更类型", Value: "经费变更"}},
		},
	}}
	groups := s.projectGroupsLocked()
	if len(groups) != 1 {
		t.Fatalf("expected 1 project group, got %d", len(groups))
	}
	g := groups[0]
	if g.ProjectCode != "26HT900" || g.Name != "课程考核管理系统" || g.Manager != "朱凯亮" {
		t.Fatalf("unexpected project metadata: %+v", g)
	}
	if len(g.Instances) != 4 {
		t.Fatalf("expected 4 approvals attached, got %d", len(g.Instances))
	}
	for _, inst := range g.Instances {
		if inst.ID == "plan-1" && (inst.Form[0].Name != "项目名称" || inst.Form[1].Value != "contract-1") {
			t.Fatalf("unexpected plan form: %+v", inst.Form)
		}
	}
}

func TestProjectGroupsLockedKeepsUnlinkedApproval(t *testing.T) {
	base := time.Date(2026, 12, 15, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	s := &server{instances: map[string]*instance{
		"plan-orphan": {
			ID: "plan-orphan", Title: "mock提交的04_项目策划流程", Status: "RUNNING",
			CreateTime: base, ProcessCode: planProcessCode(), Node: 0, Nodes: planningNodes,
			Form: []formValue{
				{Name: "项目名称", Value: "孤立项目"},
				{Name: "项目代号", Value: "MISSING-CONTRACT-1"},
			},
		},
	}}
	groups := s.projectGroupsLocked()
	if len(groups) != 1 {
		t.Fatalf("expected 1 unlinked project group, got %d", len(groups))
	}
	g := groups[0]
	if g.Name != "孤立项目" || g.ProjectCode != "MISSING-CONTRACT-1" || g.ContractInstanceID != "MISSING-CONTRACT-1" {
		t.Fatalf("unexpected unlinked project: %+v", g)
	}
	if len(g.Instances) != 1 || g.Instances[0].ID != "plan-orphan" {
		t.Fatalf("unexpected instances: %+v", g.Instances)
	}
}
