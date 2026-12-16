package skills

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectPlanWriterManifestRequiresCostAssessment(t *testing.T) {
	path := filepath.Join("..", "..", "..", "docs", "skills", "project-plan-writer", "SKILL.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseManifest(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Inputs) != 2 {
		t.Fatalf("expected 2 declared inputs, got %+v", m.Inputs)
	}
	contract := m.Inputs[0]
	if contract.Key != "contract" || contract.Source != "platform" || !contract.Required || contract.Kind != "contract" {
		t.Fatalf("unexpected contract input: %+v", contract)
	}
	cost := m.Inputs[1]
	if cost.Key != "cost_assessment" || cost.Source != "upload" || !cost.Required || len(cost.Accept) != 1 || cost.Accept[0] != ".xlsx" {
		t.Fatalf("unexpected cost assessment input: %+v", cost)
	}
}
