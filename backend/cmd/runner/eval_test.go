package main

import "testing"

func TestGradeEvalAllPassed(t *testing.T) {
	status, score, detail := gradeEval([]evalCheck{{Name: "a", Passed: true}, {Name: "b", Passed: true}})
	if status != "通过" || score != 100 || detail != "" {
		t.Fatalf("全部通过应 100 分无明细，实际 %s %d %q", status, score, detail)
	}
}
