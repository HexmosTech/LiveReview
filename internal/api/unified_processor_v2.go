package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	mrmodel "github.com/livereview/cmd/mrmodel/lib"
	"github.com/livereview/internal/aiconnectors"
	"github.com/livereview/internal/aidefault"
	"github.com/livereview/internal/aisanitize"
	coreprocessor "github.com/livereview/internal/core_processor"
	"github.com/livereview/internal/learnings"
	"github.com/livereview/internal/prompts"
	azuredevopsinput "github.com/livereview/internal/provider_input/azuredevops"
	giteainput "github.com/livereview/internal/provider_input/gitea"
	bitbucketmentions "github.com/livereview/internal/providers/bitbucket"
	azuredevopsutils "github.com/livereview/internal/providers/azuredevops"
	githubmentions "github.com/livereview/internal/providers/github"
	gitlabmentions "github.com/livereview/internal/providers/gitlab"
	gl "github.com/livereview/internal/providers/gitlab"
	"github.com/livereview/internal/reviewmodel"
	networkbitbucket "github.com/livereview/network/providers/bitbucket"
	networkgithub "github.com/livereview/network/providers/github"
	networkgitea "github.com/livereview/network/providers/gitea"
	storageaiconnectors "github.com/livereview/storage/aiconnectors"
	"github.com/livereview/internal/secretbox"
)

// Phase 7.1: Unified processor for provider-agnostic LLM processing
// Extracted from webhook_handler.go - provider-independent AI response generation

// UnifiedProcessorV2Impl implements the UnifiedProcessorV2 interface
type UnifiedProcessorV2Impl struct {
	server *Server // For accessing database operations and AI infrastructure
}

type bitbucketParentComment struct {
	User struct {
		Username  string `json:"username"`
		AccountID string `json:"account_id"`
		UUID      string `json:"uuid"`
	} `json:"user"`
}

// NewUnifiedProcessorV2 creates a new unified processor instance
func NewUnifiedProcessorV2(server *Server) UnifiedProcessorV2 {
	return &UnifiedProcessorV2Impl{
		server: server,
	}
}

func normalizeIdentifier(value string) string {
	if value == "" {
		return ""
	}
	trimmed := strings.TrimSpace(value)
	trimmed = strings.Trim(trimmed, "{}")
	return strings.ToLower(trimmed)
}

// CheckResponseWarrant determines if an event warrants an AI response (provider-agnostic)
// Extracted from checkAIResponseWarrant, checkUnifiedAIResponseWarrant
func (p *UnifiedProcessorV2Impl) CheckResponseWarrant(event UnifiedWebhookEventV2, botInfo *UnifiedBotUserInfoV2) (bool, ResponseScenarioV2) {
	hardFailure := func(reason, missing string) (bool, ResponseScenarioV2) {
		metadata := map[string]interface{}{
			"provider": event.Provider,
		}
		if missing != "" {
			metadata["missing"] = missing
		}
		log.Printf("[ERROR] Response warrant precondition failed: %s", reason)
		return false, ResponseScenarioV2{
			Type:       "hard_failure",
			Reason:     reason,
			Confidence: 0.0,
			Metadata:   metadata,
		}
	}

	if event.Comment == nil {
		return hardFailure("comment payload absent in webhook event", "event.comment")
	}

	commentBody := strings.TrimSpace(event.Comment.Body)
	if commentBody == "" {
		// Gitea Special Case: 'reviewed' action often has empty body but carries inline comments
		if event.Provider == "gitea" && event.Comment.Metadata != nil && event.Comment.Metadata["action"] == "reviewed" {
			log.Printf("[DEBUG] Empty body for Gitea 'reviewed' action; allowing warrant for review scan")
			return true, ResponseScenarioV2{
				Type:       "review_submission",
				Reason:     "Gitea review submission (requires scan of inline comments)",
				Confidence: 0.5, // Low confidence until we find a mention in the scan
				Metadata:   map[string]interface{}{"action": "reviewed"},
			}
		}
		return hardFailure("comment body empty; cannot evaluate warrant", "event.comment.body")
	}

	if botInfo == nil {
		return hardFailure("bot user info unavailable for warrant evaluation", "bot_info")
	}
	if strings.TrimSpace(botInfo.Username) == "" && strings.TrimSpace(botInfo.UserID) == "" {
		return hardFailure("bot user info missing identifiers", "bot_info.identifiers")
	}

	log.Printf("[DEBUG] Checking AI response warrant for comment by %s", event.Comment.Author.Username)
	log.Printf("[DEBUG] Comment content: %s", commentBody)
	log.Printf("[DEBUG] Bot info available: Username=%s, UserID=%s, Name=%s, Metadata=%v", botInfo.Username, botInfo.UserID, botInfo.Name, botInfo.Metadata)

	if event.Comment.InReplyToID != nil {
		log.Printf("[DEBUG] Comment is a reply, InReplyToID=%s", *event.Comment.InReplyToID)
	} else {
		log.Printf("[DEBUG] Comment is not a reply (InReplyToID is nil)")
	}

	if event.Comment.DiscussionID != nil && *event.Comment.DiscussionID != "" {
		log.Printf("[DEBUG] Comment discussion ID: %s", *event.Comment.DiscussionID)
	}

	contentType := p.classifyContentTypeV2(commentBody)
	responseType := p.determineResponseTypeV2(commentBody)

	makeMetadata := func() map[string]interface{} {
		return map[string]interface{}{
			"content_type":  contentType,
			"response_type": responseType,
		}
	}

	if p.isCommentAuthoredByBot(event, botInfo) {
		log.Printf("[DEBUG] Comment authored by registered bot user, skipping")
		metadata := makeMetadata()
		metadata["reason"] = "authored_by_bot"
		return false, ResponseScenarioV2{
			Type:       "no_response",
			Reason:     "comment authored by bot",
			Confidence: 0.0,
			Metadata:   metadata,
		}
	}

	// Replies take precedence to prevent missed follow-ups.
	isReply := event.Comment.InReplyToID != nil && *event.Comment.InReplyToID != ""
	if isReply {
		replyToBot, err := p.isReplyToBotComment(event, botInfo)
		if err != nil {
			log.Printf("[WARN] Failed to verify reply parent for provider %s: %v", event.Provider, err)
		}
		if replyToBot {
			metadata := makeMetadata()
			if event.Comment.InReplyToID != nil {
				metadata["in_reply_to"] = *event.Comment.InReplyToID
			}
			log.Printf("[DEBUG] Reply to AI bot comment detected")
			return true, ResponseScenarioV2{
				Type:       "bot_reply",
				Reason:     fmt.Sprintf("Reply to bot comment by %s", event.Comment.Author.Username),
				Confidence: 0.90,
				Metadata:   metadata,
			}
		}
	}

	isDirectMention := p.checkDirectBotMentionV2(event, botInfo)
	if isDirectMention {
		log.Printf("[DEBUG] Direct bot mention detected in comment")
		metadata := makeMetadata()
		return true, ResponseScenarioV2{
			Type:       "direct_mention",
			Reason:     fmt.Sprintf("Direct mention of bot by %s", event.Comment.Author.Username),
			Confidence: 0.95,
			Metadata:   metadata,
		}
	}

	if !isReply {
		log.Printf("[DEBUG] Top-level comment without direct mention, skipping per warrant policy")
		metadata := makeMetadata()
		metadata["reason"] = "top_level_not_addressed_to_bot"
		return false, ResponseScenarioV2{
			Type:       "no_response",
			Reason:     "comment not directed at bot",
			Confidence: 0.0,
			Metadata:   metadata,
		}
	}

	log.Printf("[DEBUG] Reply present but parent not bot and no direct mention; skipping")
	metadata := makeMetadata()
	metadata["reason"] = "reply_not_directed_to_bot"
	return false, ResponseScenarioV2{
		Type:       "no_response",
		Reason:     "comment not directed at bot",
		Confidence: 0.0,
		Metadata:   metadata,
	}
}

func (p *UnifiedProcessorV2Impl) isCommentAuthoredByBot(event UnifiedWebhookEventV2, botInfo *UnifiedBotUserInfoV2) bool {
	if botInfo == nil || event.Comment == nil {
		return false
	}

	botIdentifiers := map[string]string{}
	if botInfo.UserID != "" {
		botIdentifiers[normalizeIdentifier(botInfo.UserID)] = botInfo.UserID
	}
	if botInfo.Metadata != nil {
		if accountID, ok := botInfo.Metadata["account_id"].(string); ok && accountID != "" {
			botIdentifiers[normalizeIdentifier(accountID)] = accountID
		}
		if uuid, ok := botInfo.Metadata["uuid"].(string); ok && uuid != "" {
			botIdentifiers[normalizeIdentifier(uuid)] = uuid
		}
	}

	authorIdentifiers := map[string]string{}
	if event.Comment.Author.ID != "" {
		authorIdentifiers[normalizeIdentifier(event.Comment.Author.ID)] = event.Comment.Author.ID
	}
	if event.Comment.Author.Metadata != nil {
		if accountID, ok := event.Comment.Author.Metadata["account_id"].(string); ok && accountID != "" {
			authorIdentifiers[normalizeIdentifier(accountID)] = accountID
		}
		if uuid, ok := event.Comment.Author.Metadata["uuid"].(string); ok && uuid != "" {
			authorIdentifiers[normalizeIdentifier(uuid)] = uuid
		}
	}
	if event.Comment.Metadata != nil {
		if accountID, ok := event.Comment.Metadata["account_id"].(string); ok && accountID != "" {
			authorIdentifiers[normalizeIdentifier(accountID)] = accountID
		}
		if uuid, ok := event.Comment.Metadata["user_uuid"].(string); ok && uuid != "" {
			authorIdentifiers[normalizeIdentifier(uuid)] = uuid
		}
	}

	for normalizedAuthor, rawAuthor := range authorIdentifiers {
		if normalizedAuthor == "" {
			continue
		}
		if rawBot, found := botIdentifiers[normalizedAuthor]; found {
			log.Printf("[DEBUG] Author matches bot identifier (%s vs %s)", rawAuthor, rawBot)
			return true
		}
	}

	if botInfo.Username != "" && strings.EqualFold(event.Comment.Author.Username, botInfo.Username) {
		log.Printf("[DEBUG] Author username %s matches bot username", event.Comment.Author.Username)
		return true
	}

	return false
}

// ProcessCommentReply processes comment reply flow using original working logic
func (p *UnifiedProcessorV2Impl) ProcessCommentReply(ctx context.Context, event UnifiedWebhookEventV2, timeline *UnifiedTimelineV2, orgID int64) (string, *LearningMetadataV2, *OperationUsageV2, error) {
	if event.Comment == nil {
		return "", nil, nil, fmt.Errorf("no comment in event for reply processing")
	}

	log.Printf("[INFO] Processing comment reply for %s provider using original contextual logic", event.Provider)

	// Build artifact for context (Phase 1 + Phase A + Phase B)
	var artifact *mrmodel.UnifiedArtifact
	if p.server.DB() != nil {
		provider := strings.ToLower(event.Provider)
		switch provider {
		case "gitlab":
			log.Printf("[DEBUG] Building GitLab artifact for contextual response")
			var err error
			artifact, err = p.buildGitLabArtifactFromEvent(ctx, event, orgID)
			if err != nil {
				return "", nil, nil, fmt.Errorf("failed to build GitLab artifact: %w", err)
			}
		case "github":
			log.Printf("[DEBUG] Building GitHub artifact for contextual response")
			var err error
			artifact, err = p.buildGitHubArtifactFromEvent(ctx, event, orgID)
			if err != nil {
				return "", nil, nil, fmt.Errorf("failed to build GitHub artifact: %w", err)
			}
		case "bitbucket":
			log.Printf("[DEBUG] Building Bitbucket artifact for contextual response")
			var err error
			artifact, err = p.buildBitbucketArtifactFromEvent(ctx, event, orgID)
			if err != nil {
				return "", nil, nil, fmt.Errorf("failed to build Bitbucket artifact: %w", err)
			}
		case "gitea":
			log.Printf("[DEBUG] Building Gitea artifact for contextual response")
			var err error
			artifact, err = p.buildGiteaArtifactFromEvent(ctx, event, orgID)
			if err != nil {
				return "", nil, nil, fmt.Errorf("failed to build Gitea artifact: %w", err)
			}
		case "azuredevops":
			log.Printf("[DEBUG] Building Azure DevOps artifact for contextual response")
			var err error
			artifact, err = p.buildAzureDevOpsArtifactFromEvent(ctx, event, orgID)
			if err != nil {
				return "", nil, nil, fmt.Errorf("failed to build Azure DevOps artifact: %w", err)
			}
		}
	}

	// Use the original sophisticated contextual response logic
	response, learning, aiUsage := p.buildContextualResponseWithLearningV2(ctx, event, timeline, orgID, artifact)
	billableLOC := calculateBillableLOCFromArtifactDiffs(artifact)
	var usage *OperationUsageV2
	if aiUsage != nil && billableLOC > 0 {
		usage = &OperationUsageV2{
			BillableLOC:    billableLOC,
			Chargeable:     true,
			Provider:       aiUsage.Provider,
			Model:          aiUsage.Model,
			PricingVersion: aiUsage.PricingVersion,
			InputTokens:    aiUsage.InputTokens,
			OutputTokens:   aiUsage.OutputTokens,
			CostUSD:        aiUsage.CostUSD,
		}
	}

	return response, learning, usage, nil
}

func calculateBillableLOCFromArtifactDiffs(artifact *mrmodel.UnifiedArtifact) int64 {
	if artifact == nil || len(artifact.Diffs) == 0 {
		return 0
	}

	var total int64
	for _, diff := range artifact.Diffs {
		if diff == nil {
			continue
		}
		for _, hunk := range diff.Hunks {
			for _, line := range hunk.Lines {
				if line.LineType == "added" || line.LineType == "deleted" {
					total++
				}
			}
		}
	}

	return total
}

// buildCommentReplyPromptWithLearning creates LLM prompt with learning instructions
func (p *UnifiedProcessorV2Impl) buildCommentReplyPromptWithLearning(event UnifiedWebhookEventV2, timeline *UnifiedTimelineV2, artifact *mrmodel.UnifiedArtifact, repoRulesSection string) string {
	staticPrompt := &strings.Builder{}

	// Core context
	staticPrompt.WriteString("You are LiveReviewBot, an AI code review assistant.\n\n")
	staticPrompt.WriteString("CONTEXT:\n")
	staticPrompt.WriteString(fmt.Sprintf("- Repository: %s\n", event.Repository.Name))
	if event.MergeRequest != nil {
		staticPrompt.WriteString(fmt.Sprintf("- MR/PR title: %s\n", event.MergeRequest.Title))
	}

	// Inject repository rules (from .lrc/rules) if present.
	if repoRulesSection != "" {
		staticPrompt.WriteString("\n")
		staticPrompt.WriteString(repoRulesSection)
	}

	// Build timeline section separately
	timelineSection := &strings.Builder{}
	if timeline != nil && len(timeline.Items) > 0 {
		timelineSection.WriteString("\nRECENT CONVERSATION ACROSS THREAD (for context only, do not respond to prior messages unless they are referenced in the current comment):\n")
		for _, item := range timeline.Items {
			if item.Comment != nil {
				content := item.Comment.Body
				if len(content) > 100 {
					content = content[:100]
				}
				timelineSection.WriteString(fmt.Sprintf("- %s: %s\n", item.Comment.Author.Username, content))
			}
		}
	}

	// Build instructions section
	instructionsSection := &strings.Builder{}
	instructionsSection.WriteString("\nCURRENT COMMENT (reply only to this message unless explicitly asked otherwise):\n")
	instructionsSection.WriteString(fmt.Sprintf("@%s wrote: %s\n", event.Comment.Author.Username, event.Comment.Body))
	if event.Repository.Name != "" {
		instructionsSection.WriteString(fmt.Sprintf("Repository path: %s\n", event.Repository.FullName))
	}

	// Add code context if this is an inline comment
	if event.Comment.Position != nil {
		instructionsSection.WriteString("\nCode context:\n")
		instructionsSection.WriteString(fmt.Sprintf("- File: %s\n", event.Comment.Position.FilePath))
		instructionsSection.WriteString(fmt.Sprintf("- Line: %d\n", event.Comment.Position.LineNumber))
		if event.Comment.Position.LineType != "" {
			instructionsSection.WriteString(fmt.Sprintf("- Line type: %s\n", event.Comment.Position.LineType))
		}

		// Extract actual code lines from artifact diffs if available
		if artifact != nil {
			codeLines := p.extractCodeLinesFromDiff(artifact, event.Comment.Position.FilePath, event.Comment.Position.LineNumber)
			if len(codeLines) > 0 {
				instructionsSection.WriteString("\nCode snippet:\n```\n")
				for _, line := range codeLines {
					instructionsSection.WriteString(line)
					instructionsSection.WriteString("\n")
				}
				instructionsSection.WriteString("```\n")
			}
		}
	}

	instructionsSection.WriteString("\nTASK:\n")
	instructionsSection.WriteString("Answer the CURRENT COMMENT directly. Keep the reply focused on the exact question or concern that was raised. Reference surrounding code or prior discussion only when it improves the specific answer.\n")
	instructionsSection.WriteString("- Do not summarise unrelated feedback or earlier conversations unless the user explicitly asked for it.\n")
	instructionsSection.WriteString("- If the user asks \"what is this about?\" or similar, explain the referenced code fragment plainly and briefly.\n")
	instructionsSection.WriteString("- Stay concise, professional, and actionable.\n\n")

	// LEARNING INSTRUCTIONS
	instructionsSection.WriteString("LEARNING EXTRACTION:\n")
	instructionsSection.WriteString("IMPORTANT: Look for team policies, coding standards, and preferences that should be remembered for future interactions.\n\n")
	instructionsSection.WriteString("EXTRACT LEARNING when you see phrases like:\n")
	instructionsSection.WriteString("- \"our team prefers...\", \"we generally...\", \"in our team...\"\n")
	instructionsSection.WriteString("- \"we don't use...\", \"we always...\", \"our standard is...\"\n")
	instructionsSection.WriteString("- \"team policy\", \"coding standard\", \"house rule\"\n")
	instructionsSection.WriteString("- User correcting you about team practices\n")
	instructionsSection.WriteString("- Specific technology choices: \"we use X instead of Y\"\n\n")
	instructionsSection.WriteString("LEARNING EXAMPLES:\n")
	instructionsSection.WriteString("✓ \"our team prefers assertion-based error management\" → Extract team policy about assertions\n")
	instructionsSection.WriteString("✓ \"we don't use magic numbers, always use constants\" → Extract coding standard\n")
	instructionsSection.WriteString("✓ \"in our codebase, we use TypeScript instead of JavaScript\" → Extract technology preference\n")
	instructionsSection.WriteString("✗ \"this code has a bug\" → No learning (just reporting an issue)\n")
	instructionsSection.WriteString("✗ \"can you explain this function?\" → No learning (just asking for help)\n\n")
	instructionsSection.WriteString("If you identify a learning, add this JSON block at the end of your response:\n")
	instructionsSection.WriteString("```learning\n")
	instructionsSection.WriteString("{\n")
	instructionsSection.WriteString(`  "type": "team_policy|coding_standard|preference|rule",` + "\n")
	instructionsSection.WriteString(`  "title": "Brief descriptive title of what you learned",` + "\n")
	instructionsSection.WriteString(`  "content": "Full description of the team's practice, preference, or rule",` + "\n")
	instructionsSection.WriteString(`  "tags": ["relevant", "keywords", "for_searching"],` + "\n")
	instructionsSection.WriteString(`  "scope": "org|repo",` + "\n")
	instructionsSection.WriteString(`  "confidence": <integer 1-5, where 5=very confident this is a team standard, 1=uncertain>` + "\n")
	instructionsSection.WriteString("}\n```\n\n")
	instructionsSection.WriteString("Only include learning block if there's genuinely something worth learning. Most responses won't have learnings. Never repeat a previously acknowledged learning unless this comment introduces new guidance.\n\n")
	instructionsSection.WriteString("RESPONSE:\n")

	// Calculate tokens for static parts
	staticText := staticPrompt.String()
	timelineText := timelineSection.String()
	instructionsText := instructionsSection.String()

	staticTokens := estimateTokens(staticText)
	timelineTokens := estimateTokens(timelineText)
	instructionsTokens := estimateTokens(instructionsText)

	// Build final prompt with MR context that uses remaining budget
	prompt := &strings.Builder{}
	prompt.WriteString(staticText)

	// Add MR context from artifact if available
	if artifact != nil {
		log.Printf("[DEBUG] Injecting MR context from artifact into prompt")
		// Pass the calculated static costs to formatArtifactForPrompt
		mrContext := p.formatArtifactForPromptWithBudget(artifact, staticTokens+timelineTokens+instructionsTokens)
		if mrContext != "" {
			prompt.WriteString("\n")
			prompt.WriteString(mrContext)
			prompt.WriteString("\n")
		}
	}

	prompt.WriteString(timelineText)
	prompt.WriteString(instructionsText)

	if event.Comment != nil {
		builder := coreprocessor.UnifiedContextBuilderV2{}
		if codeContext, err := builder.ExtractCodeContext(*event.Comment, event.Provider); err == nil && codeContext != "" {
			prompt.WriteString("\nHere is the full MR context:\n")
			prompt.WriteString("\nFull Code and Comments CONTEXT for the MR:\n")
			prompt.WriteString(codeContext)
			prompt.WriteString("\n")
		}
	}

	return prompt.String()
}

// buildContextualResponseWithLearningV2 creates response using LLM with learning instructions
func (p *UnifiedProcessorV2Impl) buildContextualResponseWithLearningV2(ctx context.Context, event UnifiedWebhookEventV2, timeline *UnifiedTimelineV2, orgID int64, artifact *mrmodel.UnifiedArtifact) (string, *LearningMetadataV2, *OperationUsageV2) {
	repoRulesSection := prompts.BuildRepoRulesSection(ctx)
	prompt := p.buildCommentReplyPromptWithLearning(event, timeline, artifact, repoRulesSection)

	var relevantLearnings []*learnings.Learning
	if orgID != 0 {
		repoID := event.Repository.FullName
		if repoID == "" {
			repoID = event.Repository.Name
		}

		title := ""
		description := ""
		if event.MergeRequest != nil {
			title = event.MergeRequest.Title
			description = event.MergeRequest.Description
		}

		fetched, err := p.fetchRelevantLearnings(ctx, orgID, repoID, nil, title, description)
		if err != nil {
			log.Printf("[WARN] Failed to fetch relevant learnings: %v", err)
		} else {
			relevantLearnings = fetched
		}
	}

	prompt = p.appendLearningsToPrompt(prompt, relevantLearnings)

	// write the prompt into a file for debugging
	if false {
		err := os.WriteFile("debug_prompt.txt", []byte(prompt), 0644)
		if err != nil {
			log.Printf("[WARN] Failed to write debug prompt to file: %v", err)
		}
	}

	if ctx == nil {
		ctx = context.Background()
	}

	llmResponse, learning, usage, err := p.generateLLMResponseWithLearning(ctx, prompt, event, orgID)
	if err != nil {
		log.Printf("[ERROR] LLM generation failed: %v", err)
		// Return generic error to user to avoid exposing internal API errors
		return "⚠️ Failed to generate AI response\nThis issue has been logged and will be investigated.", nil, nil
	}

	return llmResponse, learning, usage
}

func (p *UnifiedProcessorV2Impl) fetchRelevantLearnings(ctx context.Context, orgID int64, repoID string, changedFiles []string, title, description string) ([]*learnings.Learning, error) {
	if p.server == nil || p.server.learningsService == nil || orgID == 0 {
		return nil, nil
	}

	if ctx == nil {
		ctx = context.Background()
	}

	return p.server.learningsService.ListActiveByOrg(ctx, orgID)
}

func (p *UnifiedProcessorV2Impl) appendLearningsToPrompt(prompt string, items []*learnings.Learning) string {
	if len(items) == 0 {
		return prompt
	}

	section := p.formatLearningsSection(items)
	if section == "" {
		return prompt
	}

	if !strings.HasSuffix(prompt, "\n") {
		prompt += "\n"
	}

	return prompt + section
}

func (p *UnifiedProcessorV2Impl) formatLearningsSection(items []*learnings.Learning) string {
	if len(items) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("=== Org learnings ===\n")
	b.WriteString("Incorporate the following established org guidance when drafting your reply:\n")
	for _, item := range items {
		b.WriteString(fmt.Sprintf("- [%s] %s\n", item.ShortID, item.Title))
		if body := truncateLearningBodyV2(item.Body, 260); body != "" {
			b.WriteString("  ")
			b.WriteString(body)
			b.WriteString("\n")
		}
		if len(item.Tags) > 0 {
			b.WriteString("  Tags: ")
			b.WriteString(strings.Join(item.Tags, ", "))
			b.WriteString("\n")
		}
	}
	b.WriteString("\n")
	return b.String()
}

func truncateLearningBodyV2(body string, limit int) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}

	if limit > 0 && len(body) > limit {
		body = body[:limit]
		if idx := strings.LastIndex(body, " "); idx > limit-40 {
			body = body[:idx]
		}
		body = strings.TrimSpace(body) + "..."
	}

	return body
}

// extractCodeLinesFromDiff extracts code lines around a specific line number from the diff
func (p *UnifiedProcessorV2Impl) extractCodeLinesFromDiff(artifact *mrmodel.UnifiedArtifact, filePath string, lineNumber int) []string {
	if artifact == nil || len(artifact.Diffs) == 0 {
		return nil
	}

	// Find the diff for the specified file
	var targetDiff *mrmodel.LocalCodeDiff
	for i := range artifact.Diffs {
		if artifact.Diffs[i].NewPath == filePath || artifact.Diffs[i].OldPath == filePath {
			targetDiff = artifact.Diffs[i]
			break
		}
	}

	if targetDiff == nil {
		return nil
	}

	// Extract lines from hunks that contain or are near the target line
	var result []string
	const contextLines = 3 // Show 3 lines before and after

	for _, hunk := range targetDiff.Hunks {
		for i, line := range hunk.Lines {
			// Check if this line matches our target (use NewLineNo for new/context lines)
			lineNo := line.NewLineNo
			if line.LineType == "deleted" {
				lineNo = line.OldLineNo
			}

			// If this line is within context range of our target
			if lineNo >= lineNumber-contextLines && lineNo <= lineNumber+contextLines {
				// Include a few lines before and after
				startIdx := max(0, i-contextLines)
				endIdx := min(len(hunk.Lines), i+contextLines+1)

				for j := startIdx; j < endIdx; j++ {
					diffLine := hunk.Lines[j]
					linePrefix := " "
					if diffLine.LineType == "added" {
						linePrefix = "+"
					} else if diffLine.LineType == "deleted" {
						linePrefix = "-"
					}

					displayLineNo := diffLine.NewLineNo
					if diffLine.LineType == "deleted" {
						displayLineNo = diffLine.OldLineNo
					}

					result = append(result, fmt.Sprintf("%s %d: %s", linePrefix, displayLineNo, diffLine.Content))
				}
				return result // Found our context, return it
			}
		}
	}

	return nil
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ProcessFullReview processes full review flow when bot is assigned as reviewer
// Extracted from triggerReviewFor* functions (to be implemented in future phases)
func (p *UnifiedProcessorV2Impl) ProcessFullReview(ctx context.Context, event UnifiedWebhookEventV2, timeline *UnifiedTimelineV2) ([]UnifiedReviewCommentV2, *LearningMetadataV2, *OperationUsageV2, error) {
	// TODO: Implement full review processing in Phase 7.2
	// This will extract review logic from the monolithic handler
	return nil, nil, nil, fmt.Errorf("full review processing not yet implemented")
}

// Helper methods (extracted from webhook_handler.go)

func (p *UnifiedProcessorV2Impl) isReplyToBotComment(event UnifiedWebhookEventV2, botInfo *UnifiedBotUserInfoV2) (bool, error) {
	if event.Comment == nil || botInfo == nil {
		return false, nil
	}

	if event.Comment.InReplyToID == nil || *event.Comment.InReplyToID == "" {
		return false, nil
	}

	replyToID := *event.Comment.InReplyToID
	switch event.Provider {
	case "github":
		return p.checkGitHubParentCommentAuthor(event, replyToID, botInfo)
	case "bitbucket":
		return p.checkBitbucketParentCommentAuthor(event, replyToID, botInfo)
	case "gitlab":
		return p.checkGitLabDiscussionForBotReply(event, botInfo)
	default:
		return false, fmt.Errorf("reply detection not implemented for provider %s", event.Provider)
	}
}

func (p *UnifiedProcessorV2Impl) checkGitHubParentCommentAuthor(event UnifiedWebhookEventV2, parentID string, botInfo *UnifiedBotUserInfoV2) (bool, error) {
	if p.server == nil || p.server.githubProviderV2 == nil {
		return false, fmt.Errorf("github provider unavailable for parent lookup")
	}

	repoFullName := event.Repository.FullName
	if repoFullName == "" {
		return false, fmt.Errorf("missing repository full name for GitHub reply detection")
	}

	token, err := p.server.githubProviderV2.FindIntegrationTokenForEvent(&event)
	if err != nil || token == nil {
		return false, fmt.Errorf("failed to find GitHub token: %w", err)
	}

	var apiURL string
	if event.Comment.Position != nil && event.Comment.Position.FilePath != "" {
		apiURL = fmt.Sprintf("https://api.github.com/repos/%s/pulls/comments/%s", repoFullName, parentID)
	} else {
		apiURL = fmt.Sprintf("https://api.github.com/repos/%s/issues/comments/%s", repoFullName, parentID)
	}

	req, err := networkgithub.NewRequest(http.MethodGet, apiURL, nil)
	if err != nil {
		return false, err
	}

	req.Header.Set("Authorization", "Bearer "+token.PatToken)
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("User-Agent", "LiveReview-Bot")

	client := networkgithub.NewHTTPClient(30 * time.Second)
	resp, err := networkgithub.Do(client, req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return false, fmt.Errorf("GitHub API error getting parent comment (status %d): %s", resp.StatusCode, string(body))
	}

	var parent struct {
		User struct {
			Login string `json:"login"`
			ID    int64  `json:"id"`
		} `json:"user"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&parent); err != nil {
		return false, err
	}

	if parent.User.Login == "" {
		return false, nil
	}

	if botInfo.Username != "" && strings.EqualFold(parent.User.Login, botInfo.Username) {
		return true, nil
	}

	if botInfo.UserID != "" && fmt.Sprintf("%d", parent.User.ID) == botInfo.UserID {
		return true, nil
	}

	return false, nil
}

func (p *UnifiedProcessorV2Impl) checkBitbucketParentCommentAuthor(event UnifiedWebhookEventV2, parentID string, botInfo *UnifiedBotUserInfoV2) (bool, error) {
	if p.server == nil || p.server.bitbucketProviderV2 == nil {
		return false, fmt.Errorf("bitbucket provider unavailable for parent lookup")
	}

	if event.Comment.Metadata == nil {
		return false, fmt.Errorf("missing Bitbucket metadata for reply detection")
	}

	workspace, _ := event.Comment.Metadata["workspace"].(string)
	repository, _ := event.Comment.Metadata["repository"].(string)

	prNumber := ""
	switch value := event.Comment.Metadata["pr_number"].(type) {
	case string:
		prNumber = value
	case int:
		prNumber = fmt.Sprintf("%d", value)
	case float64:
		prNumber = fmt.Sprintf("%d", int(value))
	}
	if prNumber == "" && event.MergeRequest != nil {
		prNumber = event.MergeRequest.ID
	}

	if workspace == "" || repository == "" || prNumber == "" {
		return false, fmt.Errorf("insufficient Bitbucket metadata for reply detection")
	}

	token, err := p.server.bitbucketProviderV2.FindIntegrationTokenForRepo(event.Repository.FullName)
	if err != nil || token == nil {
		return false, fmt.Errorf("failed to find Bitbucket token: %w", err)
	}

	email := ""
	if token.Metadata != nil {
		if raw, ok := token.Metadata["email"]; ok {
			switch v := raw.(type) {
			case string:
				email = v
			case []byte:
				email = string(v)
			}
		}
	}
	if email == "" {
		return false, fmt.Errorf("bitbucket email missing in token metadata")
	}

	apiURL := fmt.Sprintf("https://api.bitbucket.org/2.0/repositories/%s/%s/pullrequests/%s/comments/%s", workspace, repository, prNumber, parentID)
	req, err := networkbitbucket.NewRequestWithContext(context.Background(), http.MethodGet, apiURL, nil)
	if err != nil {
		return false, err
	}

	req.SetBasicAuth(email, token.PatToken)
	req.Header.Set("Accept", "application/json")

	client := networkbitbucket.NewHTTPClient(10 * time.Second)
	resp, err := networkbitbucket.Do(client, req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return false, fmt.Errorf("Bitbucket API error getting parent comment (status %d): %s", resp.StatusCode, string(body))
	}

	var parent bitbucketParentComment
	if err := json.NewDecoder(resp.Body).Decode(&parent); err != nil {
		return false, err
	}

	if botInfo.Username != "" && strings.EqualFold(parent.User.Username, botInfo.Username) {
		return true, nil
	}

	if botInfo.Metadata != nil {
		if accountID, ok := botInfo.Metadata["account_id"].(string); ok && accountID != "" {
			if normalizeIdentifier(parent.User.AccountID) == normalizeIdentifier(accountID) {
				return true, nil
			}
		}
		if uuid, ok := botInfo.Metadata["uuid"].(string); ok && uuid != "" {
			if normalizeIdentifier(parent.User.UUID) == normalizeIdentifier(uuid) {
				return true, nil
			}
		}
	}

	if botInfo.UserID != "" {
		if normalizeIdentifier(parent.User.AccountID) == normalizeIdentifier(botInfo.UserID) {
			return true, nil
		}
	}

	return false, nil
}

func (p *UnifiedProcessorV2Impl) checkGitLabDiscussionForBotReply(event UnifiedWebhookEventV2, botInfo *UnifiedBotUserInfoV2) (bool, error) {
	if event.Comment == nil || event.Comment.DiscussionID == nil || *event.Comment.DiscussionID == "" {
		return false, nil
	}

	log.Printf("[DEBUG] GitLab discussion reply checking not yet implemented for discussion %s", *event.Comment.DiscussionID)
	return false, nil
}

// checkDirectBotMentionV2 checks for direct @mentions of the bot using provider-aware helpers.
func (p *UnifiedProcessorV2Impl) checkDirectBotMentionV2(event UnifiedWebhookEventV2, botInfo *UnifiedBotUserInfoV2) bool {
	if botInfo == nil || event.Comment == nil {
		return false
	}

	body := event.Comment.Body
	switch strings.ToLower(event.Provider) {
	case "github":
		return githubmentions.DetectDirectMention(body, botInfo)
	case "gitlab":
		return gitlabmentions.DetectDirectMention(body, botInfo)
	case "bitbucket":
		return bitbucketmentions.DetectDirectMention(body, botInfo)
	case "azuredevops":
		// Body has already had the @<GUID> mention token stripped (for clean
		// LLM prompts/display) - detection needs the untouched raw content.
		raw, _ := event.Comment.Metadata["raw_content"].(string)
		if raw == "" {
			raw = body
		}
		return azureDevOpsMention(raw, botInfo)
	default:
		return fallbackUsernameMention(body, botInfo)
	}
}

// azureDevOpsMention detects a direct mention of the bot in Azure DevOps
// comment content. Unlike other providers, Azure DevOps does not render
// mentions as plain "@username" text - the raw comment content stores them
// as an "@<GUID>" identity token (e.g. "@<908a0455-ed58-4942-af05-...>"),
// confirmed against a live captured webhook payload. Falls back to a plain
// "@username" substring check too, in case that ever changes.
func azureDevOpsMention(commentBody string, botInfo *UnifiedBotUserInfoV2) bool {
	if botInfo == nil {
		return false
	}
	if userID := strings.TrimSpace(botInfo.UserID); userID != "" {
		mentionToken := "@<" + strings.ToLower(userID) + ">"
		if strings.Contains(strings.ToLower(commentBody), mentionToken) {
			return true
		}
	}
	return fallbackUsernameMention(commentBody, botInfo)
}

func fallbackUsernameMention(commentBody string, botInfo *UnifiedBotUserInfoV2) bool {
	if botInfo == nil {
		return false
	}

	username := strings.TrimSpace(botInfo.Username)
	if username == "" {
		return false
	}

	mentionPattern := "@" + strings.ToLower(username)
	return strings.Contains(strings.ToLower(commentBody), mentionPattern)
}

// classifyContentTypeV2 classifies the type of content in a comment
// Extracted from classifyContentType
func (p *UnifiedProcessorV2Impl) classifyContentTypeV2(commentBody string) string {
	commentLower := strings.ToLower(commentBody)

	if strings.Contains(commentLower, "documentation") || strings.Contains(commentLower, "document") {
		return "documentation"
	}
	if strings.Contains(commentLower, "error") || strings.Contains(commentLower, "bug") {
		return "error_report"
	}
	if strings.Contains(commentLower, "performance") || strings.Contains(commentLower, "slow") {
		return "performance"
	}
	if strings.Contains(commentLower, "security") || strings.Contains(commentLower, "vulnerable") {
		return "security"
	}
	if strings.Contains(commentLower, "?") || strings.Contains(commentLower, "question") {
		return "question"
	}
	if strings.Contains(commentLower, "help") || strings.Contains(commentLower, "explain") {
		return "help_request"
	}

	return "general"
}

// determineResponseTypeV2 determines the appropriate response type
// Extracted from determineResponseType
func (p *UnifiedProcessorV2Impl) determineResponseTypeV2(commentBody string) string {
	commentLower := strings.ToLower(commentBody)

	if strings.Contains(commentLower, "brief") || strings.Contains(commentLower, "quick") {
		return "brief_acknowledgment"
	}
	if strings.Contains(commentLower, "explain") || strings.Contains(commentLower, "detail") {
		return "detailed_response"
	}
	if strings.Contains(commentLower, "how") || strings.Contains(commentLower, "implement") {
		return "implementation_guidance"
	}

	return "contextual_analysis"
}

// buildUnifiedPromptV2 builds a provider-agnostic prompt for AI processing
// Unified version of buildGeminiPromptEnhanced
func (p *UnifiedProcessorV2Impl) buildUnifiedPromptV2(event UnifiedWebhookEventV2, timeline *UnifiedTimelineV2) string {
	var prompt strings.Builder

	// Context header
	prompt.WriteString("You are an AI code review assistant. ")
	prompt.WriteString(fmt.Sprintf("Analyzing a %s comment from %s.\n\n", event.Provider, event.Comment.Author.Username))

	// Repository and MR context
	if event.MergeRequest != nil {
		prompt.WriteString(fmt.Sprintf("**Repository:** %s\n", event.Repository.FullName))
		prompt.WriteString(fmt.Sprintf("**Merge Request:** %s\n", event.MergeRequest.Title))
		prompt.WriteString(fmt.Sprintf("**Description:** %s\n\n", event.MergeRequest.Description))
	}

	// Comment content
	prompt.WriteString(fmt.Sprintf("**Comment by @%s:**\n", event.Comment.Author.Username))
	prompt.WriteString(fmt.Sprintf("%s\n\n", event.Comment.Body))

	// Timeline context if available
	if timeline != nil && len(timeline.Items) > 0 {
		prompt.WriteString("**Recent Activity:**\n")

		// Show last few timeline items for context
		start := 0
		if len(timeline.Items) > 5 {
			start = len(timeline.Items) - 5
		}

		for i := start; i < len(timeline.Items); i++ {
			item := timeline.Items[i]
			switch item.Type {
			case "commit":
				if item.Commit != nil {
					prompt.WriteString(fmt.Sprintf("- Commit: %s\n", item.Commit.Message))
				}
			case "comment":
				if item.Comment != nil {
					prompt.WriteString(fmt.Sprintf("- Comment by @%s: %s\n",
						item.Comment.Author.Username,
						p.truncateString(item.Comment.Body, 100)))
				}
			}
		}
		prompt.WriteString("\n")
	}

	// Code position context if available
	if event.Comment.Position != nil {
		prompt.WriteString("**Code Context:**\n")
		prompt.WriteString(fmt.Sprintf("File: %s\n", event.Comment.Position.FilePath))
		if event.Comment.Position.LineNumber > 0 {
			prompt.WriteString(fmt.Sprintf("Line: %d\n", event.Comment.Position.LineNumber))
		}
		prompt.WriteString("\n")
	}

	// Response guidance
	prompt.WriteString("Please provide a helpful, technical response that:\n")
	prompt.WriteString("1. Addresses the specific question or concern\n")
	prompt.WriteString("2. Provides actionable guidance when appropriate\n")
	prompt.WriteString("3. Maintains a professional, collaborative tone\n")
	prompt.WriteString("4. Focuses on code quality and best practices\n\n")

	return prompt.String()
}

// generateLLMResponseWithLearning generates LLM response and extracts learning
func (p *UnifiedProcessorV2Impl) generateLLMResponseWithLearning(ctx context.Context, prompt string, event UnifiedWebhookEventV2, orgID int64) (string, *LearningMetadataV2, *OperationUsageV2, error) {
	// Try to get LLM response
	llmResponse, usage, err := p.generateLLMResponseV2(ctx, prompt, orgID)
	if err != nil {
		return "", nil, nil, err
	}

	// Extract learning from LLM response
	learning := p.extractLearningFromLLMResponse(llmResponse, event, orgID)

	// Clean response by removing learning block
	cleanResponse := p.cleanResponseFromLearningBlock(llmResponse)
	if usage != nil {
		outputTokens := int64(estimateTokens(cleanResponse))
		usage.OutputTokens = &outputTokens
		if usage.InputTokens != nil {
			cost := estimateUsageCostUSD(usage.Provider, *usage.InputTokens, outputTokens)
			usage.CostUSD = &cost
		}
	}

	return cleanResponse, learning, usage, nil
}

// generateLLMResponseV2 uses the actual AI connectors infrastructure
func (p *UnifiedProcessorV2Impl) generateLLMResponseV2(ctx context.Context, prompt string, orgID int64) (string, *OperationUsageV2, error) {
	if p.server == nil || p.server.db == nil {
		return "", nil, fmt.Errorf("server or database not available")
	}

	// Get available AI connectors. Comment replies always use the Leader
	// connector: with Adaptive Review on by default, orgs commonly have both
	// a leader and a helper connector, and an unfiltered "first connector"
	// pick could non-deterministically land on the (cheaper, less capable)
	// helper connector depending on display order.
	storage := aiconnectors.NewStorage(p.server.db)
	connectors, err := storage.GetConnectorsByRole(ctx, orgID, storageaiconnectors.AIConnectorRoleLeader)
	if err != nil {
		return "", nil, fmt.Errorf("failed to get AI connectors: %w", err)
	}

	if len(connectors) == 0 {
		return "", nil, fmt.Errorf("no Leader AI connector configured for organization %d", orgID)
	}
	// AppSumo orgs: replies follow the same AI rules as their reviews (own key first, our model only while
	// the free allowance lasts).
	if connectors, err = p.server.appSumoConnectorOrder(ctx, orgID, connectors); err != nil {
		return "", nil, err
	}

	// Use the first available leader connector (could be enhanced with priority logic)
	connectorRecord := connectors[0]
	var options aiconnectors.ConnectorOptions

	if connectorRecord.ProviderName == aidefault.ProviderName {
		tier := connectorRecord.GetSelectedModel()
		if tier == "" {
			tier = "default"
		}
		var resolveErr error
		options, resolveErr = aidefault.ResolveConnectorOptions(ctx, p.server.db, tier)
		if resolveErr != nil {
			return "", nil, fmt.Errorf("failed to resolve managed AI options for tier %s: %w", tier, resolveErr)
		}
	} else {
		options = storage.GetConnectorOptions(ctx, connectorRecord)
	}

	// Create connector client
	client, err := aiconnectors.NewConnector(ctx, options)
	if err != nil {
		return "", nil, fmt.Errorf("failed to create AI connector for %s: %w", connectorRecord.ProviderName, err)
	}

	// Generate response
	response, err := client.Call(ctx, prompt)
	if err != nil {
		return "", nil, fmt.Errorf("AI connector call failed for %s: %w", connectorRecord.ProviderName, err)
	}

	// Success!
	response = p.applyPostOutputSanitization(ctx, response, connectorRecord.ProviderName)
	model := strings.TrimSpace(options.ModelConfig.Model)
	if model == "" {
		model = storage.GetDefaultModel(ctx, options.Provider)
	}
	inputTokens := int64(estimateTokens(prompt))
	usage := &OperationUsageV2{
		Chargeable:     true,
		Provider:       strings.TrimSpace(connectorRecord.ProviderName),
		Model:          model,
		PricingVersion: "v1_prompt_response_estimate",
		InputTokens:    &inputTokens,
	}

	log.Printf("[DEBUG] Generated LLM response using %s connector", connectorRecord.ProviderName)
	return response, usage, nil
}

func (p *UnifiedProcessorV2Impl) applyPostOutputSanitization(ctx context.Context, response string, providerName string) string {
	sanitized := response
	var report aisanitize.SanitizationReport

	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("[WARN] Output sanitization panic for provider=%s: %v", providerName, recovered)
				sanitized = response
				report = aisanitize.SanitizationReport{}
			}
		}()
		sanitized, report = aisanitize.SanitizationPostflight(ctx, response)
	}()

	if report.PIIRedactError {
		log.Printf("[WARN] Output sanitization internal error for provider=%s pii_redact_error=%t", providerName, report.PIIRedactError)
	}
	if report.Sanitized {
		log.Printf("[DEBUG] Output sanitization applied provider=%s secrets_redacted=%d pii_redacted=%t", providerName, report.SecretsRedacted, report.PIIRedacted)
	}
	return sanitized
}

// extractLearningFromLLMResponse extracts structured learning from LLM response
func (p *UnifiedProcessorV2Impl) extractLearningFromLLMResponse(response string, event UnifiedWebhookEventV2, orgID int64) *LearningMetadataV2 {
	// Look for learning JSON block in response (handle multiple possible formats)
	learningBlockStart := strings.Index(response, "```learning")
	if learningBlockStart == -1 {
		// Try alternative format
		learningBlockStart = strings.Index(response, "```json")
		if learningBlockStart == -1 {
			return nil // No learning block found
		}
	}

	// Find the end of the code block
	searchStart := learningBlockStart + 10 // Skip past ```learning or ```json
	learningBlockEnd := strings.Index(response[searchStart:], "```")
	if learningBlockEnd == -1 {
		log.Printf("[WARN] Learning block not properly closed")
		return nil // Invalid learning block
	}

	// Extract JSON content - handle various newline patterns
	jsonStartOffset := strings.Index(response[learningBlockStart:], "\n")
	if jsonStartOffset == -1 {
		jsonStartOffset = strings.Index(response[learningBlockStart:], "{")
		if jsonStartOffset == -1 {
			log.Printf("[WARN] No JSON content found in learning block")
			return nil
		}
		jsonStartOffset = learningBlockStart + jsonStartOffset
	} else {
		jsonStartOffset = learningBlockStart + jsonStartOffset + 1
	}

	jsonEnd := searchStart + learningBlockEnd
	jsonContent := strings.TrimSpace(response[jsonStartOffset:jsonEnd])

	log.Printf("[DEBUG] Extracted JSON content: %s", jsonContent)

	// Parse JSON with flexible struct
	var learningData struct {
		Type       string   `json:"type"`
		Title      string   `json:"title"`
		Content    string   `json:"content"`
		Tags       []string `json:"tags"`
		Scope      string   `json:"scope"`
		Confidence int      `json:"confidence"`
	}

	err := json.Unmarshal([]byte(jsonContent), &learningData)
	if err != nil {
		log.Printf("[WARN] Failed to parse learning JSON: %v", err)
		log.Printf("[DEBUG] Raw JSON content: %q", jsonContent)
		return nil
	}

	// Validate required fields
	if learningData.Type == "" || learningData.Title == "" || learningData.Content == "" {
		log.Printf("[WARN] Learning JSON missing required fields: type=%s, title=%s, content=%s",
			learningData.Type, learningData.Title, learningData.Content)
		return nil
	}

	// Convert to LearningMetadataV2
	learning := &LearningMetadataV2{
		Type:       learningData.Type,
		Content:    fmt.Sprintf("%s: %s", learningData.Title, learningData.Content),
		Tags:       learningData.Tags,
		Confidence: float64(learningData.Confidence),
		Context:    "", // Will be set below
		OrgID:      orgID,
		Metadata:   map[string]interface{}{},
	}

	// Create comprehensive source context from webhook event
	sourceContext := map[string]interface{}{
		"provider":   event.Provider,
		"repository": event.Repository.Name,
	}

	// Add repository details
	if event.Repository.WebURL != "" {
		sourceContext["repository_url"] = event.Repository.WebURL
	}
	if event.Repository.FullName != "" {
		sourceContext["repository_full_name"] = event.Repository.FullName
	}

	// Collect source URLs
	var sourceURLs []string

	// Add MR-specific context
	if event.MergeRequest != nil {
		sourceContext["mr_number"] = event.MergeRequest.Number
		sourceContext["mr_title"] = event.MergeRequest.Title
		sourceContext["mr_id"] = event.MergeRequest.ID
		sourceContext["source_branch"] = event.MergeRequest.SourceBranch
		sourceContext["target_branch"] = event.MergeRequest.TargetBranch
		if event.MergeRequest.Author.Username != "" {
			sourceContext["mr_author"] = event.MergeRequest.Author.Username
		}
		if event.MergeRequest.WebURL != "" {
			sourceURLs = append(sourceURLs, event.MergeRequest.WebURL)
		}
	}

	// Add comment-specific context
	if event.Comment != nil {
		sourceContext["comment_id"] = event.Comment.ID
		sourceContext["comment_author"] = event.Comment.Author.Username
		if event.Comment.DiscussionID != nil {
			sourceContext["discussion_id"] = *event.Comment.DiscussionID
		}
		if event.Comment.WebURL != "" {
			sourceURLs = append(sourceURLs, event.Comment.WebURL)
		}

		// Add file position details if available
		if event.Comment.Position != nil {
			sourceContext["file_path"] = event.Comment.Position.FilePath
			sourceContext["line_number"] = event.Comment.Position.LineNumber
			sourceContext["line_type"] = event.Comment.Position.LineType
			if event.Comment.Position.StartLine != nil {
				sourceContext["line_start"] = *event.Comment.Position.StartLine
			}
			if event.Comment.Position.EndLine != nil {
				sourceContext["line_end"] = *event.Comment.Position.EndLine
			}
		}
	}

	// Store in learning metadata
	learning.Metadata["source_context"] = sourceContext
	learning.Metadata["source_urls"] = sourceURLs
	learning.Context = fmt.Sprintf("Repository: %s, Provider: %s", event.Repository.Name, event.Provider)

	log.Printf("[DEBUG] Extracted learning: type=%s, title=%s", learningData.Type, learningData.Title)
	return learning
}

// cleanResponseFromLearningBlock removes learning JSON block from response
func (p *UnifiedProcessorV2Impl) cleanResponseFromLearningBlock(response string) string {
	// Look for learning block (handle multiple formats)
	learningBlockStart := strings.Index(response, "```learning")
	if learningBlockStart == -1 {
		// Try alternative format where learning might be in ```json block
		// But only remove if it contains learning-like content
		jsonStart := strings.Index(response, "```json")
		if jsonStart != -1 {
			// Check if it contains learning content
			jsonEnd := strings.Index(response[jsonStart+7:], "```")
			if jsonEnd != -1 {
				jsonContent := response[jsonStart+7 : jsonStart+7+jsonEnd]
				if strings.Contains(jsonContent, "\"type\"") &&
					(strings.Contains(jsonContent, "team_policy") ||
						strings.Contains(jsonContent, "coding_standard") ||
						strings.Contains(jsonContent, "preference")) {
					learningBlockStart = jsonStart
				}
			}
		}
	}

	if learningBlockStart == -1 {
		return response // No learning block found
	}

	// Find end of learning block - search from a bit after the start
	searchStart := learningBlockStart + 10
	learningBlockEnd := strings.Index(response[searchStart:], "```")
	if learningBlockEnd == -1 {
		return response // Invalid block
	}

	// Remove the entire learning block
	endPos := searchStart + learningBlockEnd + 3
	cleanResponse := response[:learningBlockStart] + response[endPos:]
	return strings.TrimSpace(cleanResponse)
}

// Utility helper methods

// truncateString truncates a string to maxLength with ellipsis
func (p *UnifiedProcessorV2Impl) truncateString(s string, maxLength int) string {
	if len(s) <= maxLength {
		return s
	}
	return s[:maxLength-3] + "..."
}

// =====================================================================================
// Phase 1 - Iteration 1: GitLab MR Context Integration
// =====================================================================================

// buildGitLabArtifactFromEvent builds UnifiedArtifact from webhook event
// Copies pattern from cli.go runGitLab function
func (p *UnifiedProcessorV2Impl) buildGitLabArtifactFromEvent(ctx context.Context, event UnifiedWebhookEventV2, orgID int64) (*mrmodel.UnifiedArtifact, error) {
	if event.Repository.WebURL == "" || event.MergeRequest == nil {
		return nil, fmt.Errorf("missing required fields for MR URL construction")
	}

	// Get MR number - prioritize Number field (IID), fallback to ID
	var mrNumber string
	if event.MergeRequest.Number > 0 {
		mrNumber = fmt.Sprintf("%d", event.MergeRequest.Number)
	} else if event.MergeRequest.ID != "" {
		mrNumber = event.MergeRequest.ID
	} else {
		return nil, fmt.Errorf("missing MR number/ID")
	}

	// Construct MR URL from event
	mrURL := event.Repository.WebURL + "/-/merge_requests/" + mrNumber
	log.Printf("[DEBUG] Constructed MR URL: %s (org_id=%d)", mrURL, orgID)

	// Extract GitLab base URL from repository URL
	// event.Repository.WebURL is like "https://git.apps.hexmos.com/hexmos/liveapi"
	// We need just "https://git.apps.hexmos.com"
	var gitlabBaseURL string
	if idx := strings.Index(event.Repository.WebURL, "://"); idx != -1 {
		// Find the first slash after the protocol
		remaining := event.Repository.WebURL[idx+3:]
		if slashIdx := strings.Index(remaining, "/"); slashIdx != -1 {
			gitlabBaseURL = event.Repository.WebURL[:idx+3+slashIdx]
		} else {
			gitlabBaseURL = event.Repository.WebURL
		}
	} else {
		return nil, fmt.Errorf("invalid repository URL format: %s", event.Repository.WebURL)
	}

	gitlabBaseURL = strings.TrimRight(gitlabBaseURL, "/")
	log.Printf("[DEBUG] Extracted GitLab base URL: %s", gitlabBaseURL)

	// Look up GitLab PAT from integration_tokens table using base URL and org_id
	query := `SELECT pat_token FROM integration_tokens 
	          WHERE provider IN ('gitlab', 'GitLab', 'gitlab-self-hosted', 'gitlab-com') 
	          AND RTRIM(provider_url, '/') = $1 
	          AND org_id = $2
	          LIMIT 1`

	var patToken string
	err := p.server.db.QueryRow(query, gitlabBaseURL, orgID).Scan(&patToken)
	if err != nil {
		return nil, fmt.Errorf("failed to find GitLab PAT for %s (org %d): %w", gitlabBaseURL, orgID, err)
	}

	if err := secretbox.DecryptFields(&patToken); err != nil {
		return nil, fmt.Errorf("decrypt GitLab PAT for %s (org %d): %w", gitlabBaseURL, orgID, err)
	}

	log.Printf("[DEBUG] Found GitLab PAT for %s", gitlabBaseURL)

	// Create GitLab provider (following cli.go pattern)
	cfg := gl.GitLabConfig{URL: gitlabBaseURL, Token: patToken}
	provider, err := gl.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to init gitlab provider: %w", err)
	}

	// Create mrModel instance
	mrModel := &mrmodel.MrModelImpl{}
	mrModel.EnableArtifactWriting = false // Don't write to disk

	// Fetch GitLab data (following cli.go pattern)
	_, diffs, commits, discussions, standaloneNotes, err := mrModel.FetchGitLabData(provider, mrURL)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch GitLab data: %w", err)
	}

	log.Printf("[DEBUG] Fetched GitLab data: commits=%d discussions=%d notes=%d diffs=%d",
		len(commits), len(discussions), len(standaloneNotes), len(diffs))

	// Build unified artifact (following cli.go pattern)
	artifact, err := mrModel.BuildGitLabUnifiedArtifact(commits, discussions, standaloneNotes, diffs, "")
	if err != nil {
		return nil, fmt.Errorf("failed to build GitLab artifact 2: %w", err)
	}

	return artifact, nil
}

// buildGitHubArtifactFromEvent builds UnifiedArtifact from GitHub webhook event
// Copies pattern from cli.go runGitHub function
func (p *UnifiedProcessorV2Impl) buildGitHubArtifactFromEvent(ctx context.Context, event UnifiedWebhookEventV2, orgID int64) (*mrmodel.UnifiedArtifact, error) {
	if event.Repository.WebURL == "" || event.MergeRequest == nil {
		return nil, fmt.Errorf("missing required fields for PR URL construction")
	}

	// Parse GitHub PR URL from event
	// event.Repository.WebURL is like "https://github.com/owner/repo"
	// We need owner, repo, and PR number

	// Extract owner and repo from WebURL
	// Format: https://github.com/owner/repo
	var owner, repo string
	if idx := strings.Index(event.Repository.WebURL, "github.com/"); idx != -1 {
		remainder := event.Repository.WebURL[idx+len("github.com/"):]
		parts := strings.Split(remainder, "/")
		if len(parts) >= 2 {
			owner = parts[0]
			repo = parts[1]
		} else {
			return nil, fmt.Errorf("invalid GitHub repository URL format: %s", event.Repository.WebURL)
		}
	} else {
		return nil, fmt.Errorf("not a GitHub URL: %s", event.Repository.WebURL)
	}

	// Get PR number
	var prNumber string
	if event.MergeRequest.Number > 0 {
		prNumber = fmt.Sprintf("%d", event.MergeRequest.Number)
	} else if event.MergeRequest.ID != "" {
		prNumber = event.MergeRequest.ID
	} else {
		return nil, fmt.Errorf("missing PR number/ID")
	}

	log.Printf("[DEBUG] Extracted GitHub PR info: owner=%s, repo=%s, pr=%s, org_id=%d", owner, repo, prNumber, orgID)

	// Use the connector that received this event (never "some GitHub connector of the org": an org can have
	// several, e.g. two GitHub App installations, and only one can see this repository). For a GitHub App
	// connector the token is a valid installation token.
	if p.server == nil || p.server.githubProviderV2 == nil {
		return nil, fmt.Errorf("github provider unavailable for artifact build")
	}
	integrationToken, err := p.server.githubProviderV2.FindIntegrationTokenForEvent(&event)
	if err != nil || integrationToken == nil {
		return nil, fmt.Errorf("failed to find GitHub connector for org %d: %w", orgID, err)
	}
	patToken := integrationToken.PatToken

	log.Printf("[DEBUG] Found GitHub token for connector %d", integrationToken.ID)

	// Create mrModel instance
	mrModel := &mrmodel.MrModelImpl{}
	mrModel.EnableArtifactWriting = false // Don't write to disk

	// Build GitHub artifact (following cli.go pattern)
	artifact, err := mrModel.BuildGitHubArtifact(owner, repo, prNumber, patToken, "")
	if err != nil {
		return nil, fmt.Errorf("failed to build GitHub artifact: %w", err)
	}

	log.Printf("[DEBUG] Built GitHub artifact: timeline=%d participants=%d diffs=%d",
		len(artifact.Timeline), len(artifact.Participants), len(artifact.Diffs))

	return artifact, nil
}

// buildBitbucketArtifactFromEvent builds UnifiedArtifact from Bitbucket webhook event
// Copies pattern from cli.go runBitbucket function
func (p *UnifiedProcessorV2Impl) buildBitbucketArtifactFromEvent(ctx context.Context, event UnifiedWebhookEventV2, orgID int64) (*mrmodel.UnifiedArtifact, error) {
	if event.Repository.WebURL == "" || event.MergeRequest == nil {
		return nil, fmt.Errorf("missing required fields for PR URL construction")
	}

	// For Bitbucket, we need the full PR URL and PR ID
	// event.Repository.WebURL is like "https://bitbucket.org/workspace/repo"
	// PR URL format: https://bitbucket.org/workspace/repo/pull-requests/123

	// Get PR ID/number
	var prID string
	if event.MergeRequest.Number > 0 {
		prID = fmt.Sprintf("%d", event.MergeRequest.Number)
	} else if event.MergeRequest.ID != "" {
		prID = event.MergeRequest.ID
	} else {
		return nil, fmt.Errorf("missing PR number/ID")
	}

	// Construct full PR URL
	// event.Repository.WebURL should already contain workspace/repo
	prURL := strings.TrimRight(event.Repository.WebURL, "/") + "/pull-requests/" + prID

	log.Printf("[DEBUG] Constructed Bitbucket PR URL: %s (org_id=%d)", prURL, orgID)

	// Look up Bitbucket credentials from integration_tokens table, filtered by org_id
	// Also fetch metadata to extract the email associated with this token
	query := `SELECT pat_token, COALESCE(metadata, '{}') FROM integration_tokens 
	          WHERE provider IN ('bitbucket', 'Bitbucket') 
	          AND org_id = $1
	          LIMIT 1`

	var patToken, metadataJSON string
	err := p.server.DB().QueryRow(query, orgID).Scan(&patToken, &metadataJSON)
	if err != nil {
		return nil, fmt.Errorf("failed to find Bitbucket PAT for org %d: %w", orgID, err)
	}

	if err := secretbox.DecryptFields(&patToken); err != nil {
		return nil, fmt.Errorf("decrypt Bitbucket PAT for org %d: %w", orgID, err)
	}

	log.Printf("[DEBUG] Found Bitbucket PAT for org %d", orgID)

	// Extract email from metadata (set during token registration) — required for Basic Auth
	var tokenMetadata map[string]interface{}
	if metadataJSON != "" && metadataJSON != "{}" {
		if jsonErr := json.Unmarshal([]byte(metadataJSON), &tokenMetadata); jsonErr != nil {
			log.Printf("[WARN] Failed to parse Bitbucket token metadata for org %d: %v", orgID, jsonErr)
		}
	}
	botEmail, _ := tokenMetadata["email"].(string)
	if botEmail == "" {
		return nil, fmt.Errorf("Bitbucket token for org %d is missing 'email' in metadata; re-connect the integration", orgID)
	}
	log.Printf("[DEBUG] Using Bitbucket email from token metadata: %s", botEmail)

	// Create Bitbucket provider (following cli.go pattern)
	provider, err := bitbucketmentions.NewBitbucketProvider(patToken, botEmail, prURL)
	if err != nil {
		return nil, fmt.Errorf("failed to init bitbucket provider: %w", err)
	}

	// Create mrModel instance
	mrModel := &mrmodel.MrModelImpl{}
	mrModel.EnableArtifactWriting = false // Don't write to disk

	// Build Bitbucket artifact (following cli.go pattern)
	artifact, err := mrModel.BuildBitbucketArtifact(ctx, provider, prID, prURL, "")
	if err != nil {
		return nil, fmt.Errorf("failed to build Bitbucket artifact: %w", err)
	}

	log.Printf("[DEBUG] Built Bitbucket artifact: timeline=%d participants=%d diffs=%d",
		len(artifact.Timeline), len(artifact.Participants), len(artifact.Diffs))

	return artifact, nil
}

// buildGiteaArtifactFromEvent builds UnifiedArtifact for Gitea webhook replies.
// It fetches a PR patch and parses it into the canonical local diff representation
// so LOC counting remains provider-agnostic.
func (p *UnifiedProcessorV2Impl) buildGiteaArtifactFromEvent(ctx context.Context, event UnifiedWebhookEventV2, orgID int64) (*mrmodel.UnifiedArtifact, error) {
	if p == nil || p.server == nil || p.server.DB() == nil {
		return nil, fmt.Errorf("server database is unavailable")
	}
	if event.MergeRequest == nil {
		return nil, fmt.Errorf("missing merge request payload")
	}

	var (
		token *giteainput.IntegrationToken
		err   error
	)
	if connectorID, ok := parseInt64MetadataValue(event.MergeRequest.Metadata, "connector_id"); ok && connectorID > 0 {
		token, _, err = giteainput.FindIntegrationTokenByConnectorID(p.server.DB(), connectorID)
		if err != nil {
			log.Printf("[WARN] Gitea token lookup by connector_id failed for connector=%d org=%d: %v", connectorID, orgID, err)
			return nil, fmt.Errorf("gitea integration token lookup failed (positive connector ID provided but lookup failed)")
		}
	} else {
		token, _, err = giteainput.FindIntegrationTokenForGiteaRepo(p.server.DB(), event.Repository.FullName)
		if err != nil {
			log.Printf("[WARN] Gitea token lookup by repository failed for repo=%s org=%d: %v", event.Repository.FullName, orgID, err)
			return nil, fmt.Errorf("gitea integration token lookup failed (connector ID not provided or lookup failed)")
		}
	}
	log.Printf("[DEBUG] Building Gitea artifact for repo=%s org_id=%d", event.Repository.FullName, orgID)

	patchURL := ""
	// Construct the official API patch URL which reliably accepts PAT authentication.
	// We prioritize this over the UI-based patch_url often found in webhook metadata.
	baseURL := strings.TrimRight(token.ProviderURL, "/")
	repoFullName := event.Repository.FullName
	prNumber := event.MergeRequest.Number

	if baseURL != "" && repoFullName != "" && prNumber > 0 {
		patchURL = fmt.Sprintf("%s/api/v1/repos/%s/pulls/%d.patch",
			baseURL, repoFullName, prNumber)
	}

	// Fallback to metadata or web URL if API URL construction is not possible
	if patchURL == "" {
		if event.MergeRequest.Metadata != nil {
			if rawPatchURL, ok := event.MergeRequest.Metadata["patch_url"].(string); ok {
				patchURL = strings.TrimSpace(rawPatchURL)
			}
		}
		if patchURL == "" {
			if webURL := strings.TrimSpace(event.MergeRequest.WebURL); webURL != "" {
				patchURL = strings.TrimRight(webURL, "/") + ".patch"
			}
		}
	}
	if patchURL == "" {
		return nil, fmt.Errorf("missing gitea patch URL")
	}

	client := networkgitea.NewHTTPClient(20 * time.Second)
	log.Printf("[DEBUG] Fetching Gitea patch from URL: %s", patchURL)
	patchContent, err := networkgitea.FetchPatchContent(ctx, client, patchURL, token.PatToken)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch gitea patch: %w", err)
	}

	parser := mrmodel.NewLocalParser()
	localDiffs, err := parser.Parse(patchContent)
	if err != nil {
		return nil, fmt.Errorf("failed to parse gitea patch: %w", err)
	}

	artifactDiffs := make([]*mrmodel.LocalCodeDiff, 0, len(localDiffs))
	for i := range localDiffs {
		diffCopy := localDiffs[i]
		artifactDiffs = append(artifactDiffs, &diffCopy)
	}

	return &mrmodel.UnifiedArtifact{
		Provider:     "gitea",
		Diffs:        artifactDiffs,
		Timeline:     []reviewmodel.TimelineItem{},
		Participants: []reviewmodel.AuthorInfo{},
	}, nil
}

// buildAzureDevOpsArtifactFromEvent builds UnifiedArtifact for Azure DevOps webhook replies.
// Azure DevOps has no server-side unified-diff endpoint, so the per-file diffs
// computed by the provider (client-side, via go-difflib) are reassembled into a
// synthetic multi-file patch and run back through the same LocalParser used by
// the other providers, keeping LOC counting provider-agnostic.
func (p *UnifiedProcessorV2Impl) buildAzureDevOpsArtifactFromEvent(ctx context.Context, event UnifiedWebhookEventV2, orgID int64) (*mrmodel.UnifiedArtifact, error) {
	if p == nil || p.server == nil || p.server.DB() == nil {
		return nil, fmt.Errorf("server database is unavailable")
	}
	if event.MergeRequest == nil {
		return nil, fmt.Errorf("missing merge request payload")
	}

	var (
		token *azuredevopsinput.IntegrationToken
		err   error
	)
	if connectorID, ok := parseInt64MetadataValue(event.MergeRequest.Metadata, "connector_id"); ok && connectorID > 0 {
		token, _, err = azuredevopsinput.FindIntegrationTokenByConnectorID(p.server.DB(), connectorID)
		if err != nil {
			log.Printf("[WARN] Azure DevOps token lookup by connector_id failed for connector=%d org=%d: %v", connectorID, orgID, err)
			return nil, fmt.Errorf("azure devops integration token lookup failed (positive connector ID provided but lookup failed)")
		}
	} else {
		token, _, err = azuredevopsinput.FindIntegrationTokenForAzureDevOpsRepo(p.server.DB(), event.Repository.FullName)
		if err != nil {
			log.Printf("[WARN] Azure DevOps token lookup by repository failed for repo=%s org=%d: %v", event.Repository.FullName, orgID, err)
			return nil, fmt.Errorf("azure devops integration token lookup failed (connector ID not provided or lookup failed)")
		}
	}
	log.Printf("[DEBUG] Building Azure DevOps artifact for repo=%s org_id=%d", event.Repository.FullName, orgID)

	org, err := azuredevopsutils.OrgNameFromURL(token.ProviderURL)
	if err != nil {
		return nil, fmt.Errorf("failed to derive Azure DevOps org name: %w", err)
	}
	mrID := fmt.Sprintf("%s/%s/%d", org, event.Repository.FullName, event.MergeRequest.Number)

	provider, err := azuredevopsutils.NewProvider(azuredevopsutils.Config{BaseURL: token.ProviderURL, Token: token.PatToken})
	if err != nil {
		return nil, fmt.Errorf("failed to construct azure devops provider: %w", err)
	}

	diffs, err := provider.GetMergeRequestChanges(ctx, mrID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch azure devops changes: %w", err)
	}

	var patch strings.Builder
	for _, d := range diffs {
		oldPath := d.OldFilePath
		if oldPath == "" {
			oldPath = d.FilePath
		}
		patch.WriteString(fmt.Sprintf("diff --git a/%s b/%s\n", oldPath, d.FilePath))
		for _, hunk := range d.Hunks {
			patch.WriteString(hunk.Content)
			patch.WriteString("\n")
		}
	}

	parser := mrmodel.NewLocalParser()
	localDiffs, err := parser.Parse(patch.String())
	if err != nil {
		return nil, fmt.Errorf("failed to parse azure devops patch: %w", err)
	}

	artifactDiffs := make([]*mrmodel.LocalCodeDiff, 0, len(localDiffs))
	for i := range localDiffs {
		diffCopy := localDiffs[i]
		artifactDiffs = append(artifactDiffs, &diffCopy)
	}

	return &mrmodel.UnifiedArtifact{
		Provider:     "azuredevops",
		Diffs:        artifactDiffs,
		Timeline:     []reviewmodel.TimelineItem{},
		Participants: []reviewmodel.AuthorInfo{},
	}, nil
}

func parseInt64MetadataValue(metadata map[string]interface{}, key string) (int64, bool) {
	if metadata == nil || strings.TrimSpace(key) == "" {
		return 0, false
	}
	value, ok := metadata[key]
	if !ok {
		return 0, false
	}

	switch typed := value.(type) {
	case int:
		return int64(typed), true
	case int64:
		return typed, true
	case int32:
		return int64(typed), true
	case float64:
		return int64(typed), true
	case float32:
		return int64(typed), true
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

// estimateTokens provides rough token count estimate (1 token ≈ 4 characters for English)
func estimateTokens(text string) int {
	return len(text) / 4
}

func estimateUsageCostUSD(provider string, inputTokens, outputTokens int64) float64 {
	inputRate, outputRate := providerTokenRates(provider)
	costUSD := (float64(inputTokens) * inputRate) + (float64(outputTokens) * outputRate)
	return math.Round(costUSD*1e6) / 1e6
}

func providerTokenRates(provider string) (float64, float64) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai":
		return 0.000005, 0.000015
	case "gemini", "googleai":
		return 0.0000035, 0.0000105
	case "claude", "anthropic":
		return 0.000015, 0.000075
	case "deepseek", "openrouter":
		return 0.000001, 0.000002
	case "ollama", "local":
		return 0, 0
	default:
		return 0.000005, 0.000015
	}
}

// formatArtifactForPromptWithBudget converts UnifiedArtifact to text for LLM prompt
// Uses token budget approach - calculates actual token usage and allocates rest to diffs
func (p *UnifiedProcessorV2Impl) formatArtifactForPromptWithBudget(artifact *mrmodel.UnifiedArtifact, staticCost int) string {
	if artifact == nil {
		return ""
	}

	const totalPromptBudget = 200000 // Total token budget for entire prompt

	var builder strings.Builder
	builder.WriteString("=== MERGE REQUEST CONTEXT ===\n")

	// Build participants section
	participantsSection := &strings.Builder{}
	if len(artifact.Participants) > 0 {
		participantsSection.WriteString("\nPARTICIPANTS:\n")
		for _, participant := range artifact.Participants {
			participantsSection.WriteString(fmt.Sprintf("- @%s (%s)\n", participant.Username, participant.Name))
		}
	}

	// Build comment threads section
	commentsSection := &strings.Builder{}
	if len(artifact.CommentTree.Roots) > 0 {
		commentsSection.WriteString("\nCOMMENT THREADS:\n")
		threadCount := 0
		maxThreads := 50 // Increased from 30
		for _, root := range artifact.CommentTree.Roots {
			if threadCount >= maxThreads {
				commentsSection.WriteString(fmt.Sprintf("... (%d more threads)\n", len(artifact.CommentTree.Roots)-maxThreads))
				break
			}
			commentsSection.WriteString(p.formatCommentThreadBasic(root, 0))
			threadCount++
		}
	}

	// Calculate tokens used
	participantsText := participantsSection.String()
	commentsText := commentsSection.String()

	participantsTokens := estimateTokens(participantsText)
	commentsTokens := estimateTokens(commentsText)

	// Calculate remaining budget for diffs
	usedTokens := staticCost + participantsTokens + commentsTokens
	remainingBudget := totalPromptBudget - usedTokens

	// Calculate percentages
	staticPct := float64(staticCost) * 100.0 / float64(totalPromptBudget)
	participantsPct := float64(participantsTokens) * 100.0 / float64(totalPromptBudget)
	commentsPct := float64(commentsTokens) * 100.0 / float64(totalPromptBudget)
	diffBudgetPct := float64(remainingBudget) * 100.0 / float64(totalPromptBudget)

	log.Printf("[TOKEN_BUDGET] Total budget: %d tokens (100%%)", totalPromptBudget)
	log.Printf("[TOKEN_BUDGET] ├─ Static instructions: %d tokens (%.1f%%)", staticCost, staticPct)
	log.Printf("[TOKEN_BUDGET] ├─ Participants: %d tokens (%.1f%%)", participantsTokens, participantsPct)
	log.Printf("[TOKEN_BUDGET] ├─ Comment threads: %d tokens (%.1f%%)", commentsTokens, commentsPct)
	log.Printf("[TOKEN_BUDGET] └─ Available for diffs: %d tokens (%.1f%%)", remainingBudget, diffBudgetPct)

	// Ensure minimum budget for diffs
	if remainingBudget < 10000 {
		log.Printf("[TOKEN_BUDGET] ⚠️  WARNING: Very low diff budget (%d tokens), setting minimum to 10000", remainingBudget)
		remainingBudget = 10000
	}

	// Write participants and comments
	builder.WriteString(participantsText)
	builder.WriteString(commentsText)

	// Add diffs using remaining token budget
	if len(artifact.Diffs) > 0 {
		diffsSection := p.formatDiffsWithBudget(artifact.Diffs, remainingBudget)
		builder.WriteString(diffsSection)
	}

	builder.WriteString("\n=== END MERGE REQUEST CONTEXT ===\n")

	finalText := builder.String()
	finalTokens := estimateTokens(finalText)
	finalPct := float64(finalTokens) * 100.0 / float64(totalPromptBudget)
	log.Printf("[TOKEN_BUDGET] 📊 Final MR context: %d tokens (%.1f%% of total budget)", finalTokens, finalPct)

	return finalText
}

// formatDiffsWithBudget formats diffs within the given token budget
func (p *UnifiedProcessorV2Impl) formatDiffsWithBudget(diffs []*mrmodel.LocalCodeDiff, tokenBudget int) string {
	var builder strings.Builder
	builder.WriteString("\nCODE CHANGES:\n")

	currentTokens := estimateTokens(builder.String())
	filesIncluded := 0
	linesIncluded := 0

	for _, diff := range diffs {
		path := diff.NewPath
		if path == "" {
			path = diff.OldPath
		}

		// Calculate added/deleted lines
		addedLines := 0
		deletedLines := 0
		for _, hunk := range diff.Hunks {
			for _, line := range hunk.Lines {
				if line.LineType == "added" {
					addedLines++
				} else if line.LineType == "deleted" {
					deletedLines++
				}
			}
		}

		// Build file section
		fileSection := &strings.Builder{}
		fileSection.WriteString(fmt.Sprintf("\n--- %s (+%d -%d) ---\n", path, addedLines, deletedLines))

		// Add hunks
		truncated := false
		for _, hunk := range diff.Hunks {
			hunkHeader := fmt.Sprintf("@@ -%d,%d +%d,%d @@ %s\n",
				hunk.OldStartLine, hunk.OldLineCount,
				hunk.NewStartLine, hunk.NewLineCount,
				hunk.HeaderText)
			fileSection.WriteString(hunkHeader)

			for _, line := range hunk.Lines {
				fileSection.WriteString(line.Content)
				fileSection.WriteString("\n")
				linesIncluded++

				// Check if we're approaching budget limit
				sectionTokens := estimateTokens(fileSection.String())
				if currentTokens+sectionTokens >= tokenBudget {
					truncated = true
					break
				}
			}

			if truncated {
				break
			}
		}

		// Check if adding this file would exceed budget
		sectionText := fileSection.String()
		sectionTokens := estimateTokens(sectionText)

		if currentTokens+sectionTokens >= tokenBudget {
			// Budget exhausted
			filesRemaining := len(diffs) - filesIncluded
			log.Printf("[TOKEN_BUDGET] 🔴 Diff budget exhausted: %d/%d files included, %d files truncated, %d diff lines included",
				filesIncluded, len(diffs), filesRemaining, linesIncluded)
			builder.WriteString(fmt.Sprintf("\n... (diff truncated due to token budget: %d/%d files shown, %d files omitted, %d diff lines included)\n",
				filesIncluded, len(diffs), filesRemaining, linesIncluded))
			break
		}

		// Add this file's diff
		builder.WriteString(sectionText)
		currentTokens += sectionTokens
		filesIncluded++

		if truncated {
			filesRemaining := len(diffs) - filesIncluded
			log.Printf("[TOKEN_BUDGET] 🟡 Diff partially truncated: %d/%d files included, %d files omitted, %d diff lines included",
				filesIncluded, len(diffs), filesRemaining, linesIncluded)
			builder.WriteString(fmt.Sprintf("... (file truncated, %d more files with changes)\n", filesRemaining))
			break
		}
	}

	actualTokens := estimateTokens(builder.String())
	actualPct := float64(actualTokens) * 100.0 / float64(tokenBudget)

	if filesIncluded == len(diffs) {
		log.Printf("[TOKEN_BUDGET] ✅ All diffs included: %d/%d files, %d lines, %d tokens used (%.1f%% of diff budget)",
			filesIncluded, len(diffs), linesIncluded, actualTokens, actualPct)
	} else {
		log.Printf("[TOKEN_BUDGET] ⚠️  Diffs truncated: %d/%d files, %d lines, %d tokens used (%.1f%% of diff budget)",
			filesIncluded, len(diffs), linesIncluded, actualTokens, actualPct)
	}

	return builder.String()
} // formatCommentThreadBasic formats a comment thread recursively (basic format)
func (p *UnifiedProcessorV2Impl) formatCommentThreadBasic(comment *reviewmodel.CommentNode, depth int) string {
	if comment == nil {
		return ""
	}

	var builder strings.Builder
	indent := strings.Repeat("  ", depth)

	// Format comment header
	location := ""
	if comment.FilePath != "" {
		location = fmt.Sprintf(" on %s", comment.FilePath)
		if comment.LineNew > 0 {
			location += fmt.Sprintf(":%d", comment.LineNew)
		} else if comment.LineOld > 0 {
			location += fmt.Sprintf(":%d", comment.LineOld)
		}
	}

	builder.WriteString(fmt.Sprintf("%s- @%s%s: %s\n",
		indent,
		comment.Author.Username,
		location,
		p.truncateString(comment.Body, 200)))

	// Recursively format children
	for _, child := range comment.Children {
		builder.WriteString(p.formatCommentThreadBasic(child, depth+1))
	}

	return builder.String()
}
