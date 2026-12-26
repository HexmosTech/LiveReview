package commentpolicy

import (
	"sort"
	"strings"

	"github.com/livereview/pkg/models"
)

// FilterTreeNode represents one node in the stable numeric review filter tree.
// Parent nodes hold the union of their children's comment indexes.
type FilterTreeNode struct {
	ID       int              `json:"id"`
	ParentID *int             `json:"parent_id,omitempty"`
	Key      string           `json:"key"`
	Label    string           `json:"label"`
	Comments []int            `json:"comments,omitempty"`
	Children []FilterTreeNode `json:"children,omitempty"`
}

type staticNodeDef struct {
	id       int
	parentID int
	key      string
	label    string
}

var staticSASTCategories = []staticNodeDef{
	{4, 3, "api & schemas", "API & Schemas"},
	{7, 3, "ci/cd pipeline", "CI/CD Pipeline"},
	{9, 3, "code quality", "Code Quality"},
	{13, 3, "dependency vulnerabilities", "Dependency Vulnerabilities"},
	{16, 3, "infrastructure & iac", "Infrastructure & IaC"},
	{19, 3, "secret scanning", "Secret Scanning"},
	{23, 3, "security scanning", "Security Scanning"},
}

var staticSASTTools = []staticNodeDef{
	{5, 4, "openapi", "openapi"},
	{6, 4, "spectral", "spectral"},
	{8, 7, "actionlint", "actionlint"},
	{10, 9, "eslint", "eslint"},
	{11, 9, "golangci-lint", "golangci-lint"},
	{12, 9, "ruff", "ruff"},
	{14, 13, "osv", "osv"},
	{15, 13, "trivy", "trivy"},
	{17, 16, "hadolint", "hadolint"},
	{18, 16, "tfsec", "tfsec"},
	{20, 19, "detect-secrets", "detect-secrets"},
	{21, 19, "gitleaks", "gitleaks"},
	{22, 19, "trufflehog", "trufflehog"},
	{24, 23, "bandit", "bandit"},
	{25, 23, "semgrep", "semgrep"},
}

var staticSeverityNodes = []staticNodeDef{
	{31, 30, "critical", "Critical"},
	{32, 30, "warning", "Warning"},
	{33, 30, "info", "Info"},
}

var staticConfidenceNodes = []staticNodeDef{
	{35, 34, "high", "High"},
	{36, 34, "medium", "Medium"},
	{37, 34, "low", "Low"},
}

var staticTypeNodes = []staticNodeDef{
	{39, 38, "bug", "Bug"},
	{40, 38, "risk", "Risk"},
	{41, 38, "optimization", "Optimization"},
	{42, 38, "code smell", "Code Smell"},
	{43, 38, "best practice", "Best Practice"},
	{44, 38, "technical debt", "Technical Debt"},
}

var staticClassificationDefs = []struct {
	id            int
	label         string
	subcategories []string
}{
	{61, "Security", []string{
		"Authentication", "Authorization", "Secrets Management", "Input Validation",
		"Injection Vulnerabilities", "Cryptography", "Dependency Vulnerabilities",
		"Data Exposure", "Session Management", "Security Logging & Auditing",
	}},
	{72, "Reliability", []string{
		"Error Handling", "Fault Tolerance", "Retry Logic", "Timeout Management",
		"Resilience Patterns", "Availability Risks", "Data Integrity", "Race Conditions",
		"Resource Cleanup", "Failure Recovery",
	}},
	{83, "Correctness", []string{
		"Logic Errors", "Edge Cases", "Data Validation", "State Management",
		"Concurrency Bugs", "Business Rule Violations", "Numerical Accuracy",
		"Null Handling", "Type Safety", "API Contract Violations",
	}},
	{94, "Performance", []string{
		"Database Efficiency", "Algorithmic Complexity", "Memory Usage", "CPU Utilization",
		"Network Efficiency", "Caching", "Concurrency", "Resource Contention",
		"Rendering Performance", "Startup Performance",
	}},
	{105, "Scalability", []string{
		"Horizontal Scaling", "Vertical Scaling", "Distributed Systems", "Load Balancing",
		"Capacity Planning", "Bottleneck Risks", "Concurrency Limits",
		"Service Growth Constraints", "Database Scaling", "Queue Backpressure",
	}},
	{116, "Compliance & Governance", []string{
		"Privacy", "Regulatory Compliance", "Auditability", "Data Retention",
		"Data Residency", "Licensing", "Policy Enforcement", "Access Controls",
		"Change Management", "Governance Standards",
	}},
	{127, "Maintainability", []string{
		"Code Complexity", "Readability", "Documentation", "Code Duplication", "Dead Code",
		"Naming Quality", "Testability", "Technical Debt", "Refactoring Opportunities",
		"Configuration Management", "UI/UX", "Accessibility",
	}},
	{140, "Architecture", []string{
		"Separation of Concerns", "Modularity", "Coupling", "Cohesion",
		"Layering Violations", "Dependency Management", "Service Boundaries",
		"Domain Modeling", "API Design", "Extensibility",
	}},
	{151, "Developer Experience", []string{
		"Testing", "CI/CD", "Build System", "Local Development", "Debuggability",
		"Observability", "Deployment Process", "Automation", "Developer Tooling",
		"Documentation Quality", "UI/UX", "Accessibility",
	}},
	{164, "Cost", []string{
		"Cloud Resource Waste", "Infrastructure Overprovisioning", "Storage Optimization",
		"Database Cost Optimization", "Excessive API Usage", "Third-Party Service Costs",
		"Redundant Computation", "LLM Token Consumption", "Caching Opportunities",
		"Data Transfer Costs",
	}},
}

func intPtrVal(v int) *int {
	return &v
}

// BuildFilterTree constructs the stable numeric filter tree for a slice of
// review comments, aggregating child comment indexes up to parent nodes.
// Unknown tools or categories are appended deterministically starting at ID 175.
func BuildFilterTree(comments []*models.ReviewComment) []FilterTreeNode {
	toolIDByKey := make(map[string]int, len(staticSASTTools))
	for _, t := range staticSASTTools {
		toolIDByKey[t.key] = t.id
	}
	sastCatIDByKey := make(map[string]int, len(staticSASTCategories))
	for _, c := range staticSASTCategories {
		sastCatIDByKey[c.key] = c.id
	}
	sevIDByKey := make(map[string]int, len(staticSeverityNodes))
	for _, s := range staticSeverityNodes {
		sevIDByKey[s.key] = s.id
	}
	confIDByKey := make(map[string]int, len(staticConfidenceNodes))
	for _, c := range staticConfidenceNodes {
		confIDByKey[c.key] = c.id
	}
	typeIDByKey := make(map[string]int, len(staticTypeNodes))
	for _, t := range staticTypeNodes {
		typeIDByKey[t.key] = t.id
	}

	catIDByKey := make(map[string]int, len(staticClassificationDefs))
	subIDByCatAndKey := make(map[string]int, 110)
	for _, cat := range staticClassificationDefs {
		catKey := strings.ToLower(cat.label)
		catIDByKey[catKey] = cat.id
		for offset, sub := range cat.subcategories {
			subIDByCatAndKey[catKey+"|"+strings.ToLower(sub)] = cat.id + 1 + offset
		}
	}

	nodeComments := make(map[int][]int)
	addComment := func(nodeID, idx int) {
		nodeComments[nodeID] = append(nodeComments[nodeID], idx)
	}

	nextDynamicID := 175
	extraTools := make(map[string]staticNodeDef)
	extraToolsOrder := make([]string, 0)

	for i, c := range comments {
		if c == nil || c.IsInternal {
			continue
		}

		// Source -> AI or SAST tool
		tn := strings.ToLower(strings.TrimSpace(c.ToolName))
		if tn != "" {
			if id, ok := toolIDByKey[tn]; ok {
				addComment(id, i)
			} else {
				def, exists := extraTools[tn]
				if !exists {
					parentID := 3
					if tc := strings.ToLower(strings.TrimSpace(c.ToolCategory)); tc != "" {
						if cid, ok := sastCatIDByKey[tc]; ok {
							parentID = cid
						}
					}
					def = staticNodeDef{id: nextDynamicID, parentID: parentID, key: tn, label: strings.TrimSpace(c.ToolName)}
					nextDynamicID++
					extraTools[tn] = def
					extraToolsOrder = append(extraToolsOrder, tn)
				}
				addComment(def.id, i)
			}
		} else if strings.EqualFold(strings.TrimSpace(c.Source), "tool") {
			addComment(3, i)
		} else {
			addComment(2, i)
		}

		if id, ok := sevIDByKey[strings.ToLower(strings.TrimSpace(string(c.Severity)))]; ok {
			addComment(id, i)
		}
		if id, ok := confIDByKey[strings.ToLower(strings.TrimSpace(c.Confidence))]; ok {
			addComment(id, i)
		}
		if id, ok := typeIDByKey[strings.ToLower(strings.TrimSpace(c.Type))]; ok {
			addComment(id, i)
		}

		catKey := strings.ToLower(strings.TrimSpace(c.Category))
		if catID, ok := catIDByKey[catKey]; ok {
			subKey := strings.ToLower(strings.TrimSpace(c.Subcategory))
			if subID, ok := subIDByCatAndKey[catKey+"|"+subKey]; ok {
				addComment(subID, i)
			} else {
				addComment(catID, i)
			}
		}
	}

	sort.Strings(extraToolsOrder)

	// Build Source tree
	sastChildren := make([]FilterTreeNode, 0, len(staticSASTCategories))
	for _, cat := range staticSASTCategories {
		catNode := FilterTreeNode{
			ID:       cat.id,
			ParentID: intPtrVal(3),
			Key:      cat.key,
			Label:    cat.label,
		}
		for _, tool := range staticSASTTools {
			if tool.parentID != cat.id {
				continue
			}
			catNode.Children = append(catNode.Children, FilterTreeNode{
				ID:       tool.id,
				ParentID: intPtrVal(cat.id),
				Key:      tool.key,
				Label:    tool.label,
				Comments: nodeComments[tool.id],
			})
		}
		for _, key := range extraToolsOrder {
			extra := extraTools[key]
			if extra.parentID == cat.id {
				catNode.Children = append(catNode.Children, FilterTreeNode{
					ID:       extra.id,
					ParentID: intPtrVal(cat.id),
					Key:      extra.key,
					Label:    extra.label,
					Comments: nodeComments[extra.id],
				})
			}
		}
		sastChildren = append(sastChildren, catNode)
	}
	for _, key := range extraToolsOrder {
		extra := extraTools[key]
		if extra.parentID == 3 {
			sastChildren = append(sastChildren, FilterTreeNode{
				ID:       extra.id,
				ParentID: intPtrVal(3),
				Key:      extra.key,
				Label:    extra.label,
				Comments: nodeComments[extra.id],
			})
		}
	}

	sourceNode := FilterTreeNode{
		ID:    1,
		Key:   "source",
		Label: "Source",
		Children: []FilterTreeNode{
			{ID: 2, ParentID: intPtrVal(1), Key: "ai", Label: "AI Review", Comments: nodeComments[2]},
			{ID: 3, ParentID: intPtrVal(1), Key: "sast", Label: "SAST Tools", Comments: nodeComments[3], Children: sastChildren},
		},
	}

	sevNode := buildFlatGroupNode(30, "severity", "Severity", staticSeverityNodes, nodeComments)
	confNode := buildFlatGroupNode(34, "confidence", "Confidence", staticConfidenceNodes, nodeComments)
	typeNode := buildFlatGroupNode(38, "type", "Type", staticTypeNodes, nodeComments)

	classChildren := make([]FilterTreeNode, 0, len(staticClassificationDefs))
	for _, cat := range staticClassificationDefs {
		catNode := FilterTreeNode{
			ID:       cat.id,
			ParentID: intPtrVal(60),
			Key:      strings.ToLower(cat.label),
			Label:    cat.label,
			Comments: nodeComments[cat.id],
		}
		for offset, sub := range cat.subcategories {
			subID := cat.id + 1 + offset
			catNode.Children = append(catNode.Children, FilterTreeNode{
				ID:       subID,
				ParentID: intPtrVal(cat.id),
				Key:      strings.ToLower(sub),
				Label:    sub,
				Comments: nodeComments[subID],
			})
		}
		classChildren = append(classChildren, catNode)
	}
	classNode := FilterTreeNode{
		ID:       60,
		Key:      "classification",
		Label:    "Classification",
		Children: classChildren,
	}

	tree := []FilterTreeNode{sourceNode, sevNode, confNode, typeNode, classNode}
	for i := range tree {
		aggregateTreeComments(&tree[i])
	}
	return tree
}

func buildFlatGroupNode(id int, key, label string, defs []staticNodeDef, nodeComments map[int][]int) FilterTreeNode {
	children := make([]FilterTreeNode, 0, len(defs))
	for _, d := range defs {
		children = append(children, FilterTreeNode{
			ID:       d.id,
			ParentID: intPtrVal(id),
			Key:      d.key,
			Label:    d.label,
			Comments: nodeComments[d.id],
		})
	}
	return FilterTreeNode{
		ID:       id,
		Key:      key,
		Label:    label,
		Children: children,
	}
}

func aggregateTreeComments(node *FilterTreeNode) []int {
	if len(node.Children) == 0 {
		return node.Comments
	}
	seen := make(map[int]bool, len(node.Comments))
	merged := make([]int, 0, len(node.Comments))
	for _, idx := range node.Comments {
		if !seen[idx] {
			seen[idx] = true
			merged = append(merged, idx)
		}
	}
	for i := range node.Children {
		for _, idx := range aggregateTreeComments(&node.Children[i]) {
			if !seen[idx] {
				seen[idx] = true
				merged = append(merged, idx)
			}
		}
	}
	sort.Ints(merged)
	node.Comments = merged
	return merged
}
