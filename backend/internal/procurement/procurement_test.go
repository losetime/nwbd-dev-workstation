package procurement

import (
	"strings"
	"testing"

	"nwbd-dev-workstation/internal/plandoc"
	"nwbd-dev-workstation/internal/store"
)

func testInput() Input {
	return Input{
		ProcessCode: "PROC-TEST",
		DeptID:      123,
		Manager: &store.Person{
			ID: "u1", Name: "张三", DingTalkUserID: "dt-zhangsan", DeptID: "123",
		},
		Project: &store.Project{
			ID: "p1", Code: "26HT001", Name: "课程考核系统",
			ContractInstanceID: "CONTRACT-INSTANCE-1",
		},
		Plan: &plandoc.Document{
			Hardware: []plandoc.EnvRow{
				{Name: "服务器", Count: "2", Config: "2C4G"},
				{Name: "交换机", Count: "1", Config: "24 口"},
			},
			Budget: []plandoc.BudgetRow{
				{Item: "硬件费用", Amount: "120000"},
				{Item: "直接人工", Amount: "80000"},
			},
		},
		Link:          "http://example.com/tasks/t1",
		Company:       "诺维北斗",
		Type:          "项目采购",
		ProjectNoMode: "relate",
		Labels:        DefaultLabels,
	}
}

func TestBuildFormValues(t *testing.T) {
	values, err := BuildFormValues(testInput())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := map[string]string{}
	for _, v := range values {
		got[v.Name] = v.Value
	}
	if got[DefaultLabels[KeyCompany]] != "诺维北斗" {
		t.Fatalf("company = %q", got[DefaultLabels[KeyCompany]])
	}
	if got[DefaultLabels[KeyApplicant]] != `["dt-zhangsan"]` {
		t.Fatalf("applicant = %q", got[DefaultLabels[KeyApplicant]])
	}
	if got[DefaultLabels[KeyDepartment]] != "123" {
		t.Fatalf("department = %q", got[DefaultLabels[KeyDepartment]])
	}
	if got[DefaultLabels[KeyProjectNo]] != "CONTRACT-INSTANCE-1" {
		t.Fatalf("project no = %q", got[DefaultLabels[KeyProjectNo]])
	}
	if got[DefaultLabels[KeyType]] != "项目采购" {
		t.Fatalf("type = %q", got[DefaultLabels[KeyType]])
	}
	if got[DefaultLabels[KeyAmount]] != "120000.00" {
		t.Fatalf("amount = %q", got[DefaultLabels[KeyAmount]])
	}
	if got[DefaultLabels[KeyList]] != "http://example.com/tasks/t1" {
		t.Fatalf("list = %q", got[DefaultLabels[KeyList]])
	}
	if !strings.Contains(got[DefaultLabels[KeyReason]], "共 2 项") {
		t.Fatalf("reason = %q", got[DefaultLabels[KeyReason]])
	}
}

func TestBuildFormValuesMissingAccount(t *testing.T) {
	in := testInput()
	in.Manager = &store.Person{ID: "u1", Name: "张三"}
	if _, err := BuildFormValues(in); err == nil {
		t.Fatal("expected error when manager has no dingtalk account")
	}
}

func TestBuildFormValuesMissingProjectNo(t *testing.T) {
	in := testInput()
	in.Project = &store.Project{ID: "p1", Name: "x"}
	if _, err := BuildFormValues(in); err == nil {
		t.Fatal("expected error when project has no contract instance")
	}
}

func TestBuildFormValuesCodeMode(t *testing.T) {
	in := testInput()
	in.ProjectNoMode = "code"
	values, err := BuildFormValues(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := map[string]string{}
	for _, v := range values {
		got[v.Name] = v.Value
	}
	if got[DefaultLabels[KeyProjectNo]] != "26HT001" {
		t.Fatalf("project no = %q", got[DefaultLabels[KeyProjectNo]])
	}
}

func TestParseAmount(t *testing.T) {
	cases := map[string]float64{
		"120000":  120000,
		"120,000": 120000,
		"12 万":    120000,
		"12.5万元":  125000,
	}
	for raw, want := range cases {
		got, ok := parseAmount(raw)
		if !ok || got != want {
			t.Fatalf("parseAmount(%q) = %v/%v, want %v", raw, got, ok, want)
		}
	}
	if _, ok := parseAmount("*"); ok {
		t.Fatal("wildcard should not parse")
	}
}
