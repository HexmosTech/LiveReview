// Package lrcconfig implements LiveReview's server-side enforcement of a
// repository's .lrc/ Repository Rules: concatenating .lrc/rules/*.md into a
// single instruction bundle for the AI prompt, and filtering reviewed diffs
// against .lrc/ignore.
//
// The .lrc/ tree arrives as part of the diff-review zip (see
// internal/api/diff_review.go), already extracted into a Bundle keyed by
// path relative to .lrc/ (e.g. "rules/design.md", "ignore"). git-lrc's
// internal/lrcrules package implements the same BuildRulesBundle
// concatenation rule for local, offline `lrc config check`/`preview`.
package lrcconfig

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/livereview/cmd/mrmodel/lib"
	"github.com/livereview/pkg/models"
	toml "github.com/pelletier/go-toml/v2"
	gitignore "github.com/sabhiram/go-gitignore"
)

// CharLimit is the maximum size, in bytes (UTF-8), of the concatenated rules
// bundle injected into the AI prompt. It is measured via len() on the bundle
// text, matching git-lrc's internal/lrcrules.CharLimit, so multi-byte
// characters count for more than one toward the limit. Bundles exceeding
// this are truncated (with a warning), never causing the review to fail.
const CharLimit = 3000

const rulesPrefix = "rules/"
const rulesReadmePath = rulesPrefix + "README.md"
const rulesInstructionsPath = rulesPrefix + "INSTRUCTIONS.md"
const ignorePath = "ignore"
const policySastTomlPath = "policy/sast.toml"
const sastTomlPath = "sast.toml"
const policyToolsTomlPath = "policy/tools.toml"
const toolsTomlPath = "tools.toml"

// Issue describes a problem found while processing a Bundle.
type Issue struct {
	Level   string // "error" | "warning"
	Path    string
	Message string
}

// Bundle holds the raw contents of a repository's .lrc/ directory, keyed by
// path relative to .lrc/ (e.g. "rules/design.md", "ignore").
// PolicyUpdatedAt carries the last-modified UTC timestamp of policy/sast.toml
// (or sast.toml / legacy tools.toml) when known, used to resolve conflicts with Repo UI settings.
type Bundle struct {
	Files           map[string][]byte
	PolicyUpdatedAt time.Time
}

// ResolveToolsPolicyPath returns the relative path within .lrc/ for the active
// SAST policy file ("policy/sast.toml" -> "sast.toml" -> "policy/tools.toml" -> "tools.toml").
func ResolveToolsPolicyPath(b Bundle) (string, bool) {
	if b.Files == nil {
		return "", false
	}
	for _, candidate := range []string{policySastTomlPath, sastTomlPath, policyToolsTomlPath, toolsTomlPath} {
		if _, ok := b.Files[candidate]; ok {
			return candidate, true
		}
	}
	return "", false
}

// BuildRulesBundle concatenates rules/*.md (direct children only),
// excluding rules/README.md and skipping empty/whitespace-only files.
// rules/INSTRUCTIONS.md, if present and non-empty, is placed first as the
// entry point; every other file follows in lexicographic order. Each
// included file is preceded by a "## rules/<name>.md" header. Returns the
// concatenated text, its character count, and a warning-level Issue if the
// result exceeds CharLimit. Exceeding CharLimit never fails the review here
// (see CharLimit) — callers truncate the text and surface the warning;
// git-lrc's internal/lrcrules package treats the same condition as an error
// for its offline `lrc config check`, where failing fast is appropriate.
func BuildRulesBundle(b Bundle) (string, int, []Issue) {
	var names []string
	hasInstructions := false
	for path := range b.Files {
		if path == rulesReadmePath {
			continue
		}
		if !strings.HasPrefix(path, rulesPrefix) || !strings.HasSuffix(path, ".md") {
			continue
		}
		if strings.Contains(strings.TrimPrefix(path, rulesPrefix), "/") {
			continue // skip nested directories, only direct children of rules/
		}
		if path == rulesInstructionsPath {
			hasInstructions = true
			continue
		}
		names = append(names, path)
	}
	sort.Strings(names)
	if hasInstructions {
		names = append([]string{rulesInstructionsPath}, names...)
	}

	var out strings.Builder
	for _, path := range names {
		trimmed := strings.TrimSpace(string(b.Files[path]))
		if trimmed == "" {
			continue
		}
		if out.Len() > 0 {
			out.WriteString("\n\n")
		}
		out.WriteString("## ")
		out.WriteString(path)
		out.WriteString("\n\n")
		out.WriteString(trimmed)
	}

	text := out.String()
	charCount := len(text)

	var issues []Issue
	if charCount > CharLimit {
		issues = append(issues, Issue{
			Level:   "warning",
			Path:    "rules",
			Message: fmt.Sprintf("concatenated rules bundle is %d characters, exceeding the %d character limit and will be truncated", charCount, CharLimit),
		})
	}

	return text, charCount, issues
}

// LoadIgnorePatterns parses .lrc/ignore (gitignore syntax). Returns nil
// patterns (with no issues) when the ignore file is absent or empty.
func LoadIgnorePatterns(b Bundle) ([]string, []Issue) {
	data, ok := b.Files[ignorePath]
	if !ok {
		return nil, nil
	}

	var patterns []string
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		patterns = append(patterns, line)
	}

	return patterns, nil
}

// FilterDiffs drops diffs whose NewPath (or OldPath, for deletions) matches
// an ignore pattern. Returns the kept diffs and the paths excluded.
func FilterDiffs(diffs []lib.LocalCodeDiff, patterns []string) ([]lib.LocalCodeDiff, []string) {
	if len(patterns) == 0 {
		return diffs, nil
	}

	matcher := gitignore.CompileIgnoreLines(patterns...)

	kept := make([]lib.LocalCodeDiff, 0, len(diffs))
	var excluded []string
	for _, d := range diffs {
		path := d.NewPath
		if strings.TrimSpace(path) == "" {
			path = d.OldPath
		}
		if matcher.MatchesPath(path) {
			excluded = append(excluded, path)
			continue
		}
		kept = append(kept, d)
	}

	return kept, excluded
}

// FilterCodeDiffs is the []*models.CodeDiff counterpart of FilterDiffs for
// webhook-triggered reviews where changes are fetched via provider API (not
// from a CLI-uploaded zip). Matching files are dropped; excluded paths are
// returned so callers can log them.
func FilterCodeDiffs(diffs []*models.CodeDiff, patterns []string) ([]*models.CodeDiff, []string) {
	if len(patterns) == 0 {
		return diffs, nil
	}

	matcher := gitignore.CompileIgnoreLines(patterns...)

	kept := make([]*models.CodeDiff, 0, len(diffs))
	var excluded []string
	for _, d := range diffs {
		if d == nil {
			continue
		}
		path := d.FilePath
		if strings.TrimSpace(path) == "" {
			path = d.OldFilePath
		}
		if matcher.MatchesPath(path) {
			excluded = append(excluded, path)
			continue
		}
		kept = append(kept, d)
	}

	return kept, excluded
}

// TruncateAtLineBoundary truncates text to at most limit bytes, breaking at
// the last newline before the limit so headers/sections aren't cut mid-line.
// limit is a byte count (UTF-8), matching CharLimit. If no newline is found
// before the limit, the cut point is moved back to the nearest UTF-8 rune
// boundary so the result is never invalid UTF-8.
func TruncateAtLineBoundary(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := strings.LastIndex(text[:limit], "\n")
	if cut <= 0 {
		for limit > 0 && !utf8.RuneStart(text[limit]) {
			limit--
		}
		return text[:limit]
	}
	return text[:cut]
}

// ToolRuleConfig represents per-tool configuration within policy/tools.toml or tools.toml
type ToolRuleConfig struct {
	Enabled  *bool    `toml:"enabled"`
	Category string   `toml:"category"`
	Include  []string `toml:"include"`
	Exclude  []string `toml:"exclude"`
}

// ToolsTomlRuleConfig is the JSON-friendly normalized rule config returned by ValidateToolsToml.
type ToolsTomlRuleConfig struct {
	Enabled  bool     `json:"enabled"`
	Include  []string `json:"include,omitempty"`
	Exclude  []string `json:"exclude,omitempty"`
	Category string   `json:"category,omitempty"`
}

// ToolsTomlValidationResult describes strict syntax + schema validation of tools.toml text.
type ToolsTomlValidationResult struct {
	Valid       bool                           `json:"valid"`
	Error       string                         `json:"error,omitempty"`
	ErrorLine   int                            `json:"error_line,omitempty"`
	ErrorColumn int                            `json:"error_column,omitempty"`
	EnabledMap  map[string]bool                `json:"enabled_map"`
	RuleConfigs map[string]ToolsTomlRuleConfig `json:"rule_configs"`
}

// ValidateToolsToml parses and strictly validates `.lrc/policy/tools.toml` using go-toml/v2
// and the supported tool rule schema (`enabled`, `include`, `exclude`, `category`, `[tools]`).
func ValidateToolsToml(tomlText string) ToolsTomlValidationResult {
	fail := func(line, col int, msg string) ToolsTomlValidationResult {
		formatted := msg
		if line > 0 && !strings.HasPrefix(msg, "Line ") {
			if col > 0 {
				formatted = fmt.Sprintf("Line %d (col %d): %s", line, col, msg)
			} else {
				formatted = fmt.Sprintf("Line %d: %s", line, msg)
			}
		}
		return ToolsTomlValidationResult{
			Valid:       false,
			Error:       formatted,
			ErrorLine:   line,
			ErrorColumn: col,
			EnabledMap:  map[string]bool{},
			RuleConfigs: map[string]ToolsTomlRuleConfig{},
		}
	}

	var raw map[string]interface{}
	if err := toml.Unmarshal([]byte(tomlText), &raw); err != nil {
		var derr *toml.DecodeError
		if errors.As(err, &derr) {
			line, col := derr.Position()
			return fail(line, col, derr.Error())
		}
		return fail(0, 0, err.Error())
	}

	enabledMap := make(map[string]bool)
	ruleConfigs := make(map[string]ToolsTomlRuleConfig)
	seenTools := make(map[string]bool)

	validateStringArray := func(val interface{}, key, section string) ([]string, string) {
		slice, ok := val.([]interface{})
		if !ok {
			return nil, fmt.Sprintf("`%s` in [%s] must be an array of strings, e.g. [\"**/*.py\"]", key, section)
		}
		out := make([]string, 0, len(slice))
		for _, item := range slice {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Sprintf("`%s` in [%s] must contain only strings", key, section)
			}
			out = append(out, s)
		}
		return out, ""
	}

	processToolEntry := func(rawToolName, sectionLabel string, val interface{}) string {
		toolName := strings.ToLower(strings.TrimSpace(rawToolName))
		if toolName == "" {
			return fmt.Sprintf("Empty tool name in [%s]", sectionLabel)
		}
		if seenTools[toolName] {
			return fmt.Sprintf("Duplicate configuration for tool %q", toolName)
		}
		seenTools[toolName] = true

		switch v := val.(type) {
		case bool:
			enabledMap[toolName] = v
			ruleConfigs[toolName] = ToolsTomlRuleConfig{Enabled: v}
			return ""
		case map[string]interface{}:
			cfg := ToolsTomlRuleConfig{Enabled: true}
			seenKeys := make(map[string]bool)
			for fieldKey, fieldVal := range v {
				lowerField := strings.ToLower(fieldKey)
				if seenKeys[lowerField] {
					return fmt.Sprintf("Duplicate key %q in [%s]", lowerField, sectionLabel)
				}
				seenKeys[lowerField] = true

				switch lowerField {
				case "enabled":
					b, ok := fieldVal.(bool)
					if !ok {
						return fmt.Sprintf("`enabled` in [%s] must be true or false", sectionLabel)
					}
					cfg.Enabled = b
				case "include":
					arr, errMsg := validateStringArray(fieldVal, "include", sectionLabel)
					if errMsg != "" {
						return errMsg
					}
					cfg.Include = arr
				case "exclude":
					arr, errMsg := validateStringArray(fieldVal, "exclude", sectionLabel)
					if errMsg != "" {
						return errMsg
					}
					cfg.Exclude = arr
				case "category":
					cat, ok := fieldVal.(string)
					if !ok {
						return fmt.Sprintf("`category` in [%s] must be a quoted string, e.g. \"security\"", sectionLabel)
					}
					cfg.Category = cat
				default:
					return fmt.Sprintf("Unknown key %q in [%s] (supported keys: enabled, include, exclude, category)", fieldKey, sectionLabel)
				}
			}
			enabledMap[toolName] = cfg.Enabled
			ruleConfigs[toolName] = cfg
			return ""
		default:
			if sectionLabel == "tools" {
				return fmt.Sprintf("Expected true/false or a [tools.%s] table under [tools]", rawToolName)
			}
			return fmt.Sprintf("Key %q must appear inside a [tool-name] or [tools] section", rawToolName)
		}
	}

	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		v := raw[k]
		if strings.EqualFold(k, "tools") {
			toolsMap, ok := v.(map[string]interface{})
			if !ok {
				return fail(0, 0, "[tools] must be a table of tool entries (e.g. ruff = true)")
			}
			subKeys := make([]string, 0, len(toolsMap))
			for sk := range toolsMap {
				subKeys = append(subKeys, sk)
			}
			sort.Strings(subKeys)
			for _, subK := range subKeys {
				label := "tools"
				if _, isTable := toolsMap[subK].(map[string]interface{}); isTable {
					label = "tools." + subK
				}
				if errMsg := processToolEntry(subK, label, toolsMap[subK]); errMsg != "" {
					return fail(0, 0, errMsg)
				}
			}
			continue
		}

		if errMsg := processToolEntry(k, k, v); errMsg != "" {
			return fail(0, 0, errMsg)
		}
	}

	return ToolsTomlValidationResult{
		Valid:       true,
		EnabledMap:  enabledMap,
		RuleConfigs: ruleConfigs,
	}
}

// ParseToolRuleConfigs reads .lrc/policy/sast.toml (falling back to .lrc/sast.toml,
// .lrc/policy/tools.toml, or .lrc/tools.toml) from a Bundle.
// Returns a map of tool_name -> *ToolRuleConfig.
func ParseToolRuleConfigs(b Bundle) (map[string]*ToolRuleConfig, error) {
	policyPath, ok := ResolveToolsPolicyPath(b)
	if !ok {
		return nil, nil
	}
	data := b.Files[policyPath]
	if len(data) == 0 {
		return nil, nil
	}

	var raw map[string]interface{}
	if err := toml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", policyPath, err)
	}

	results := make(map[string]*ToolRuleConfig)

	processEntry := func(toolName string, val interface{}) {
		toolName = strings.ToLower(toolName)
		switch v := val.(type) {
		case bool:
			bVal := v
			results[toolName] = &ToolRuleConfig{Enabled: &bVal}
		case map[string]interface{}:
			cfg := &ToolRuleConfig{}
			if enabledRaw, exists := v["enabled"]; exists && enabledRaw != nil {
				if enabledVal, ok := enabledRaw.(bool); ok {
					cfg.Enabled = &enabledVal
				}
			}
			if catRaw, exists := v["category"]; exists && catRaw != nil {
				if catVal, ok := catRaw.(string); ok {
					cfg.Category = catVal
				}
			}
			if incRaw, exists := v["include"]; exists && incRaw != nil {
				if incSlice, ok := incRaw.([]interface{}); ok {
					for _, item := range incSlice {
						if str, isStr := item.(string); isStr {
							cfg.Include = append(cfg.Include, str)
						}
					}
				}
			}
			if excRaw, exists := v["exclude"]; exists && excRaw != nil {
				if excSlice, ok := excRaw.([]interface{}); ok {
					for _, item := range excSlice {
						if str, isStr := item.(string); isStr {
							cfg.Exclude = append(cfg.Exclude, str)
						}
					}
				}
			}
			results[toolName] = cfg
		}
	}

	for k, v := range raw {
		if k == "tools" {
			if toolsMap, ok := v.(map[string]interface{}); ok {
				for tName, tVal := range toolsMap {
					if _, exists := results[strings.ToLower(tName)]; !exists {
						processEntry(tName, tVal)
					}
				}
			}
		} else {
			processEntry(k, v)
		}
	}

	return results, nil
}

type toolRulePathMatcher struct {
	include *gitignore.GitIgnore
	exclude *gitignore.GitIgnore
}

func newToolRulePathMatcher(cfg *ToolRuleConfig) toolRulePathMatcher {
	var m toolRulePathMatcher
	if cfg == nil {
		return m
	}
	if len(cfg.Include) > 0 {
		m.include = gitignore.CompileIgnoreLines(cfg.Include...)
	}
	if len(cfg.Exclude) > 0 {
		m.exclude = gitignore.CompileIgnoreLines(cfg.Exclude...)
	}
	return m
}

func (m toolRulePathMatcher) hasFilters() bool {
	return m.include != nil || m.exclude != nil
}

func (m toolRulePathMatcher) matches(path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return false
	}
	if m.exclude != nil && m.exclude.MatchesPath(path) {
		return false
	}
	if m.include != nil {
		return m.include.MatchesPath(path)
	}
	return true
}

// ShouldRunToolRuleForDiff determines whether a tool should run against the given local diffs based on ToolRuleConfig.
func ShouldRunToolRuleForDiff(cfg *ToolRuleConfig, diffs []lib.LocalCodeDiff) bool {
	if cfg == nil {
		return true
	}
	if cfg.Enabled != nil && !*cfg.Enabled {
		return false
	}
	if len(diffs) == 0 {
		return true
	}
	matcher := newToolRulePathMatcher(cfg)
	if !matcher.hasFilters() {
		return true
	}
	for _, d := range diffs {
		path := d.NewPath
		if path == "" {
			path = d.OldPath
		}
		if matcher.matches(path) {
			return true
		}
	}
	return false
}

// FilterLocalCodeDiffsForTool filters local code diffs according to a tool's ToolRuleConfig.
// It returns a new slice containing only the diffs for file paths that match inclusion and pass exclusion rules.
func FilterLocalCodeDiffsForTool(cfg *ToolRuleConfig, diffs []lib.LocalCodeDiff) []lib.LocalCodeDiff {
	if cfg == nil || len(diffs) == 0 {
		return diffs
	}
	if cfg.Enabled != nil && !*cfg.Enabled {
		return nil
	}
	matcher := newToolRulePathMatcher(cfg)
	if !matcher.hasFilters() {
		out := make([]lib.LocalCodeDiff, len(diffs))
		copy(out, diffs)
		return out
	}

	filtered := make([]lib.LocalCodeDiff, 0, len(diffs))
	for _, d := range diffs {
		path := d.NewPath
		if path == "" {
			path = d.OldPath
		}
		if matcher.matches(path) {
			filtered = append(filtered, d)
		}
	}
	return filtered
}

// FilterCodeDiffsForToolRule returns a new slice containing only the changed diffs matching
// a tool's enabled flag and include/exclude globs without mutating the input slice.
func FilterCodeDiffsForToolRule(cfg *ToolRuleConfig, diffs []*models.CodeDiff) []*models.CodeDiff {
	if len(diffs) == 0 {
		return nil
	}
	if cfg != nil && cfg.Enabled != nil && !*cfg.Enabled {
		return nil
	}
	matcher := newToolRulePathMatcher(cfg)
	if !matcher.hasFilters() {
		out := make([]*models.CodeDiff, 0, len(diffs))
		for _, d := range diffs {
			if d != nil {
				out = append(out, d)
			}
		}
		return out
	}

	filtered := make([]*models.CodeDiff, 0, len(diffs))
	for _, d := range diffs {
		if d == nil {
			continue
		}
		path := strings.TrimSpace(d.FilePath)
		if path == "" {
			path = strings.TrimSpace(d.OldFilePath)
		}
		if matcher.matches(path) {
			filtered = append(filtered, d)
		}
	}
	return filtered
}

// FormatLocalDiffs converts a slice of lib.LocalCodeDiff into a standard unified diff string.
func FormatLocalDiffs(diffs []lib.LocalCodeDiff) string {
	var b strings.Builder
	for _, d := range diffs {
		oldPath := d.OldPath
		if oldPath == "" {
			oldPath = d.NewPath
		}
		newPath := d.NewPath
		if newPath == "" {
			newPath = d.OldPath
		}

		b.WriteString(fmt.Sprintf("diff --git a/%s b/%s\n", oldPath, newPath))
		if d.OldPath == "/dev/null" || d.OldPath == "" {
			b.WriteString("new file mode 100644\n")
		} else if d.NewPath == "/dev/null" || d.NewPath == "" {
			b.WriteString("deleted file mode 100644\n")
		}
		for _, hunk := range d.Hunks {
			b.WriteString(fmt.Sprintf("@@ -%d,%d +%d,%d @@", hunk.OldStartLine, hunk.OldLineCount, hunk.NewStartLine, hunk.NewLineCount))
			if hunk.HeaderText != "" {
				b.WriteString(" " + hunk.HeaderText)
			}
			b.WriteString("\n")
			for _, line := range hunk.Lines {
				prefix := " "
				if line.LineType == "added" {
					prefix = "+"
				} else if line.LineType == "deleted" {
					prefix = "-"
				}
				b.WriteString(prefix + line.Content + "\n")
			}
		}
	}
	return b.String()
}
