package main

import (
	"strings"
	"testing"
)

func TestParseReviewValidJSON(t *testing.T) {
	raw := `{"verdict":"通过","comments":"1. 章节完整。\n2. 数据一致。","evidence":{"key_points":["ok"]}}`
	verdict, comments, evidence := parseReview(raw)
	if verdict != "通过" {
		t.Fatalf("verdict = %q", verdict)
	}
	if !strings.Contains(comments, "章节完整") || strings.Contains(comments, "verdict") {
		t.Fatalf("comments = %q", comments)
	}
	if !strings.Contains(string(evidence), "key_points") {
		t.Fatalf("evidence = %s", evidence)
	}
}

func TestParseReviewBrokenJSONFallsBackToFields(t *testing.T) {
	// 模型多输出了一个 ]，整体 JSON 不合法，但字段内容可读。
	raw := `{"verdict":"返工","comments":"1. 缺第4章。\n2. 来源不清。","evidence":{"key_points":["缺章节"]}]}}`
	verdict, comments, _ := parseReview(raw)
	if verdict != "返工" {
		t.Fatalf("verdict = %q", verdict)
	}
	if !strings.Contains(comments, "缺第4章") || strings.Contains(comments, `"verdict"`) {
		t.Fatalf("comments = %q", comments)
	}
}

func TestTruncateKeepsRunes(t *testing.T) {
	got := truncate("中文测试内容", 3)
	if got != "中文测" {
		t.Fatalf("truncate = %q", got)
	}
}
