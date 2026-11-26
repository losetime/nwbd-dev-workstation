package main

import "testing"

func TestParseApplicability(t *testing.T) {
	cases := []struct {
		raw        string
		applicable bool
		confident  bool
	}{
		{`{"applicable": false, "reason": "纯软件"}`, false, true},
		{`{"applicable": true, "reason": "有硬件"}`, true, true},
		{`{"applicable": "false", "reason": "纯软件"}`, false, true},
		{`{"applicable": "unknown", "reason": "证据不足"}`, true, false},
		{`not json`, true, false},
	}
	for _, c := range cases {
		applicable, confident, _ := parseApplicability(c.raw)
		if applicable != c.applicable || confident != c.confident {
			t.Fatalf("%s => %v/%v, want %v/%v", c.raw, applicable, confident, c.applicable, c.confident)
		}
	}
}
