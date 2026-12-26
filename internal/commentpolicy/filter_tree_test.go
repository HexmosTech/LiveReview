package commentpolicy

import (
	"testing"

	"github.com/livereview/pkg/models"
)

func findNode(nodes []FilterTreeNode, id int) *FilterTreeNode {
	for i := range nodes {
		if nodes[i].ID == id {
			return &nodes[i]
		}
		if found := findNode(nodes[i].Children, id); found != nil {
			return found
		}
	}
	return nil
}

func TestBuildFilterTreeAggregatesParentsAndDynamicTools(t *testing.T) {
	comments := []*models.ReviewComment{
		{FilePath: "a.py", Line: 1, Severity: "critical", Confidence: "high", Type: "Risk", Category: "Security", Subcategory: "Secrets Management"},
		{FilePath: "b.py", Line: 2, Severity: "warning", Confidence: "medium", Type: "Risk", Category: "Security", Subcategory: "Authentication", Source: "tool", ToolName: "bandit"},
		{FilePath: "c.js", Line: 3, Severity: "info", Confidence: "low", Type: "Code Smell", Category: "Maintainability", Subcategory: "Dead Code", Source: "tool", ToolName: "customscan", ToolCategory: "Code Quality"},
	}

	tree := BuildFilterTree(comments)

	ai := findNode(tree, 2)
	if ai == nil || len(ai.Comments) != 1 || ai.Comments[0] != 0 {
		t.Fatalf("expected AI Review node 2 to have [0], got %+v", ai)
	}

	sast := findNode(tree, 3)
	if sast == nil || len(sast.Comments) != 2 || sast.Comments[0] != 1 || sast.Comments[1] != 2 {
		t.Fatalf("expected SAST Tools node 3 to aggregate [1, 2], got %+v", sast)
	}

	bandit := findNode(tree, 24)
	if bandit == nil || len(bandit.Comments) != 1 || bandit.Comments[0] != 1 {
		t.Fatalf("expected bandit node 24 to have [1], got %+v", bandit)
	}

	custom := findNode(tree, 175)
	if custom == nil || custom.Label != "customscan" || len(custom.Comments) != 1 || custom.Comments[0] != 2 {
		t.Fatalf("expected dynamic tool at ID 175, got %+v", custom)
	}

	security := findNode(tree, 61)
	if security == nil || len(security.Comments) != 2 || security.Comments[0] != 0 || security.Comments[1] != 1 {
		t.Fatalf("expected Security node 61 to aggregate [0, 1], got %+v", security)
	}
}
