package model

import "testing"

func TestChatCompletionsURL(t *testing.T) {
	cases := []struct {
		base string
		want string
	}{
		{"https://opencode.ai/inference/go", "https://opencode.ai/inference/go/openai/v1/chat/completions"},
		{"https://opencode.ai/inference/go/", "https://opencode.ai/inference/go/openai/v1/chat/completions"},
		{"https://ws-x.cn-beijing.maas.aliyuncs.com/compatible-mode/v1", "https://ws-x.cn-beijing.maas.aliyuncs.com/compatible-mode/v1/chat/completions"},
		{"https://api.example.com/v1/", "https://api.example.com/v1/chat/completions"},
	}
	for _, tc := range cases {
		if got := chatCompletionsURL(tc.base); got != tc.want {
			t.Fatalf("chatCompletionsURL(%q) = %q, want %q", tc.base, got, tc.want)
		}
	}
}
