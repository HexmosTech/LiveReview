package teamsbot

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/livereview/internal/aiconnectors"
	"github.com/livereview/internal/aiselection"
	"github.com/livereview/internal/mcpagent"
	"github.com/livereview/internal/vlrender"
)

const (
	agentTimeout   = 5 * time.Minute
	maxHistorySize = 100
)

type conversation struct {
	history  []mcpagent.HistoryEntry
	threadID string
}

type orgHandler struct {
	orgID            int64
	orgName          string
	botAppID         string
	botPassword      string
	tenantID         string
	agent            *mcpagent.Agent
	conversations    map[string]*conversation
	mu               sync.Mutex
	agentMu          sync.Mutex
	mcpServerURL     string
	mcpHeaders       map[string]string
	connector        *aiconnectors.Connector
	analytics        mcpagent.AnalyticsEngine
	maxSteps         int
	messageConnector func(context.Context) (*aiconnectors.Connector, error)
}

type Bot struct {
	orgs    map[int64]*orgHandler
	mu      sync.RWMutex
	ctx     context.Context
	cancel  context.CancelFunc
	appID   string
	baseURL string
	client  *http.Client
	tokens  *tokenCache
}

type BotConfig struct {
	OrgID        int64
	OrgName      string
	BotAppID     string
	BotPassword  string
	TenantID     string
	MCPServerURL string
	MCPHeaders   map[string]string
	Connector    *aiconnectors.Connector
	Analytics    mcpagent.AnalyticsEngine
	MaxSteps     int
	// MessageConnector is asked for each message, see aiselection.MessageConnector. nil, nil keeps Connector.
	MessageConnector func(context.Context) (*aiconnectors.Connector, error)
}

func NewBot(ctx context.Context, configs []BotConfig, baseURL string) *Bot {
	ctx, cancel := context.WithCancel(ctx)
	b := &Bot{
		orgs:    make(map[int64]*orgHandler),
		ctx:     ctx,
		cancel:  cancel,
		baseURL: baseURL,
		client:  &http.Client{Timeout: 30 * time.Second},
		tokens:  newTokenCache(),
	}
	for _, cfg := range configs {
		oh := &orgHandler{
			orgID:            cfg.OrgID,
			orgName:          cfg.OrgName,
			botAppID:         cfg.BotAppID,
			botPassword:      cfg.BotPassword,
			tenantID:         cfg.TenantID,
			conversations:    make(map[string]*conversation),
			mcpServerURL:     cfg.MCPServerURL,
			mcpHeaders:       cfg.MCPHeaders,
			connector:        cfg.Connector,
			messageConnector: cfg.MessageConnector,
			analytics:        cfg.Analytics,
			maxSteps:         cfg.MaxSteps,
		}
		b.orgs[cfg.OrgID] = oh
		if len(b.orgs) == 1 {
			b.appID = cfg.BotAppID
		}
	}
	return b
}

func (b *Bot) Start(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func (b *Bot) Stop() {
	b.cancel()
}

func (b *Bot) AddOrg(cfg BotConfig) {
	b.mu.Lock()
	defer b.mu.Unlock()
	oh := &orgHandler{
		orgID:            cfg.OrgID,
		orgName:          cfg.OrgName,
		botAppID:         cfg.BotAppID,
		botPassword:      cfg.BotPassword,
		conversations:    make(map[string]*conversation),
		mcpServerURL:     cfg.MCPServerURL,
		mcpHeaders:       cfg.MCPHeaders,
		connector:        cfg.Connector,
		messageConnector: cfg.MessageConnector,
		analytics:        cfg.Analytics,
		maxSteps:         cfg.MaxSteps,
	}
	b.orgs[cfg.OrgID] = oh
	if b.appID == "" {
		b.appID = cfg.BotAppID
	}
}

// RemoveOrg unregisters an org from a running (or not-yet-started) bot.
// Safe to call for an org that isn't currently registered (no-op).
func (b *Bot) RemoveOrg(orgID int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.orgs, orgID)
}

func (b *Bot) GetAppID() string {
	return b.appID
}

func (b *Bot) GetOrgIDs() []int64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	ids := make([]int64, 0, len(b.orgs))
	for id := range b.orgs {
		ids = append(ids, id)
	}
	return ids
}

func (b *Bot) UpdateBotToken(orgID int64, appID, password string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if oh, ok := b.orgs[orgID]; ok {
		oh.botAppID = appID
		oh.botPassword = password
	}
}

// HandleActivity processes an incoming Bot Framework activity and sends replies
// to the serviceUrl via the Connector API (async protocol).
func (b *Bot) HandleActivity(ctx context.Context, activity *Activity, authHeader string) error {
	if authHeader != "" && activity.Recipient != nil && activity.Recipient.ID != "" {
		// Teams channel-account IDs are prefixed with a participant-type tag
		// (e.g. "28:<botAppId>" for bots), but the inbound JWT's "aud" claim
		// is the bare App ID with no prefix - strip it before comparing, or
		// every real Teams message fails validation (only Playground/
		// emulator testing without auth enabled ever exercised this path).
		recipientAppID := activity.Recipient.ID
		if idx := strings.Index(recipientAppID, ":"); idx != -1 {
			recipientAppID = recipientAppID[idx+1:]
		}
		auth := NewAuthenticator(recipientAppID)
		if err := auth.ValidateJWT(ctx, authHeader); err != nil {
			return fmt.Errorf("JWT validation failed: %w", err)
		}
	}

	switch activity.Type {
	case ActivityTypeMessage:
		return b.handleMessage(ctx, activity)
	case ActivityTypeConversationUpdate:
		b.handleConversationUpdate(ctx, activity)
		return nil
	default:
		return nil
	}
}

func (b *Bot) handleMessage(ctx context.Context, activity *Activity) error {
	convID := activity.Conversation.ID
	if convID == "" || activity.Text == "" {
		return nil
	}

	text := activity.Text

	isDM := activity.Conversation.ConversationType == ConversationTypePersonal
	if !isDM {
		mentioned := false
		botID := ""
		if activity.Recipient != nil {
			botID = activity.Recipient.ID
		}
		for _, entity := range activity.Entities {
			if entity.Type == EntityTypeMention && entity.Mentioned != nil && entity.Mentioned.ID == botID {
				mentioned = true
				text = strings.ReplaceAll(text, entity.Text, "")
				text = strings.TrimSpace(text)
				break
			}
		}
		if !mentioned {
			return nil
		}
	}

	oh := b.findOrgByRecipient(activity.Recipient)
	if oh == nil {
		reply := b.buildReply("Teams bot is not fully configured yet. Please contact your admin.", activity, nil)
		return b.postReply(ctx, activity, reply, nil)
	}

	if oh.connector != nil {
		log.Printf("[TeamsBot] Using connector: %s / model: %s", oh.connector.GetProvider(), oh.connector.ModelConfig().Model)
	}

	oh.mu.Lock()
	conv, ok := oh.conversations[convID]
	if !ok {
		conv = &conversation{threadID: convID}
		oh.conversations[convID] = conv
	}
	if len(oh.conversations) > maxHistorySize {
		oh.pruneConversationsLocked()
	}
	oh.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, agentTimeout)
	defer cancel()

	var override *aiconnectors.Connector
	if oh.messageConnector != nil {
		c, err := oh.messageConnector(ctx)
		if err != nil {
			log.Printf("[TeamsBot] Org %d: no AI connector for this message: %s", oh.orgID, err)
			text := "Sorry, I encountered an error processing your request."
			if errors.Is(err, aiselection.ErrChatNeedsOwnKey) {
				text = aiselection.ChatNeedsOwnKeyReply
			}
			return b.postReply(ctx, activity, b.buildReply(text, activity, nil), oh)
		}
		override = c
	}

	if err := oh.ensureAgent(ctx); err != nil {
		log.Printf("[TeamsBot] Org %d: failed to initialize agent: %s", oh.orgID, err)
		reply := b.buildReply("Sorry, I'm having trouble connecting. Please try again later.", activity, nil)
		return b.postReply(ctx, activity, reply, oh)
	}

	tStart := time.Now()
	agent := oh.agent
	if override != nil {
		agent = agent.ForConnector(override)
	}
	response, history, err := agent.RunTurn(ctx, conv.history, text, convID, "teams")
	elapsed := time.Since(tStart)
	if err != nil {
		log.Printf("[TeamsBot] Org %d: agent error after %s: %s", oh.orgID, elapsed, err)
		reply := b.buildReply("Sorry, I encountered an error processing your request.", activity, nil)
		return b.postReply(ctx, activity, reply, oh)
	}
	log.Printf("[TeamsBot] Org %d: agent responded in %s (response len=%d)", oh.orgID, elapsed, len(response))

	conv.history = history

	if vlrender.HasVegaLiteSpec(response) {
		vlCtx, vlCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer vlCancel()
		replies, leftoverText := buildChartRepliesFromVegaLite(vlCtx, b.baseURL, response)
		if len(replies) > 0 {
			log.Printf("[TeamsBot] Rendered %d Vega-Lite charts for Teams", len(replies))
			for _, cr := range replies {
				if err := b.postReply(ctx, activity, b.buildReply("", activity, []Attachment{cr.Attachment}), oh); err != nil {
					log.Printf("[TeamsBot] Failed to send chart image: %s", err)
					continue
				}
				if cr.Text != "" {
					b.postReply(ctx, activity, b.buildReply(cr.Text, activity, nil), oh)
				}
			}
			if leftoverText != "" {
				b.postReply(ctx, activity, b.buildReply(leftoverText, activity, nil), oh)
			}
			return nil
		}
		// A single value/bar isn't worth a chart — reply with the description text.
		if desc, query, timeRange, granularity, _, ok := vlrender.TrivialDescription(response); ok && desc != "" {
			if query != "" || timeRange != "" || granularity != "" {
				detail := "\n\nQuery: " + query
				if timeRange != "" {
					detail += "\nTime range: " + timeRange
				}
				if granularity != "" {
					detail += "\nGranularity: " + granularity
				}
				desc += detail
			}
			return b.postReply(ctx, activity, b.buildReply(desc, activity, nil), oh)
		}
		log.Printf("[TeamsBot] Vega-Lite render failed after retries, sending friendly error")
		return b.postReply(ctx, activity, b.buildReply("Having an issue generating the data, please try again.", activity, nil), oh)
	}

	reply := b.buildReply(response, activity, nil)
	return b.postReply(ctx, activity, reply, oh)
}

func (b *Bot) handleConversationUpdate(ctx context.Context, activity *Activity) {
	if activity.MembersAdded == nil {
		return
	}

	botID := ""
	if activity.Recipient != nil {
		botID = activity.Recipient.ID
	}

	added := false
	for _, member := range activity.MembersAdded {
		if member.ID == botID {
			added = true
			break
		}
	}

	if !added {
		return
	}

	welcome := `Hi! I'm Livi, your LiveReview assistant. I can help you review code, check billing, and more.`

	if activity.Conversation.ConversationType == ConversationTypePersonal {
		welcomeCtx, welcomeCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer welcomeCancel()
		oh := b.findOrgByRecipient(activity.Recipient)
		reply := b.buildReply(welcome, activity, nil)
		if err := b.postReply(welcomeCtx, activity, reply, oh); err != nil {
			log.Printf("[TeamsBot] Failed to send welcome: %s", err)
		}
	}
}

// formatForTeams strips raw Vega-Lite JSON blocks that weren't caught by the
// rendering pipeline, keeping any surrounding text and descriptions.
func formatForTeams(text string) string {
	var parts []string
	remaining := text
	for {
		start := strings.Index(remaining, "```json")
		if start < 0 {
			if trimmed := strings.TrimSpace(remaining); trimmed != "" {
				parts = append(parts, trimmed)
			}
			break
		}
		if start > 0 {
			if trimmed := strings.TrimSpace(remaining[:start]); trimmed != "" {
				parts = append(parts, trimmed)
			}
		}
		blockStart := start + len("```json")
		end := strings.Index(remaining[blockStart:], "```")
		if end < 0 {
			break
		}
		remaining = remaining[blockStart+end+3:]
	}
	return strings.Join(parts, "\n\n")
}

func (b *Bot) buildReply(text string, orig *Activity, attachments []Attachment) *Activity {
	id := make([]byte, 16)
	rand.Read(id)
	return &Activity{
		Type:         ActivityTypeMessage,
		ID:           hex.EncodeToString(id),
		Timestamp:    time.Now().UTC().Format(time.RFC3339),
		Text:         formatForTeams(text),
		TextFormat:   "markdown",
		Attachments:  attachments,
		Conversation: orig.Conversation,
		Recipient:    orig.From,
		From:         orig.Recipient,
		ReplyToID:    orig.ID,
	}
}

// isTrustedBotFrameworkServiceURL reports whether serviceURL points at one
// of Microsoft's known Bot Framework Connector Service endpoints. Although
// requests reaching here already carry a JWT validated against Microsoft's
// JWKS (see auth.go), that token only proves the caller is some genuine Bot
// Framework channel for this bot's App ID — it does not bind the
// activity's serviceUrl field, which a malicious or misconfigured channel
// could otherwise set to an arbitrary internal or attacker-controlled host.
// This check prevents that host from being used as the target of our
// outbound reply request. See Microsoft's Bot Framework security guidance
// on validating serviceUrl before use.
func isTrustedBotFrameworkServiceURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	// Opt-in only: lets local tools (M365 Agents Playground, Bot Framework
	// Emulator) post replies back without a real botframework.com serviceUrl.
	if strings.EqualFold(os.Getenv("TEAMS_BOT_ALLOW_LOCAL_SERVICEURL"), "true") &&
		(host == "localhost" || host == "127.0.0.1") {
		return true
	}
	if u.Scheme != "https" {
		return false
	}
	return host == "smba.trafficmanager.net" ||
		host == "api.botframework.com" ||
		strings.HasSuffix(host, ".botframework.com")
}

// postReply sends an Activity to the Bot Framework Connector API via
// POST {serviceUrl}/v3/conversations/{conversationId}/activities
//
// oh identifies which org's bot credentials to authenticate this outbound
// call with (each org has its own Azure Bot App ID/secret) - pass nil only
// when no org could be resolved at all (e.g. the "not configured" fallback
// in handleMessage), in which case the reply is sent unauthenticated,
// best-effort. Real Bot Framework channels (Teams, production) require this
// Authorization header on every Connector API call; local test tools
// (an emulator, or the 365 Agents Playground with auth disabled) don't
// enforce it, so a failed/skipped token acquisition here degrades to
// unauthenticated rather than aborting the reply.
func (b *Bot) postReply(ctx context.Context, orig *Activity, reply *Activity, oh *orgHandler) error {
	if orig.ServiceURL == "" {
		return fmt.Errorf("no serviceUrl on incoming activity")
	}
	if !isTrustedBotFrameworkServiceURL(orig.ServiceURL) {
		return fmt.Errorf("refusing to post reply: untrusted serviceUrl %q", orig.ServiceURL)
	}

	u := fmt.Sprintf("%s/v3/conversations/%s/activities",
		strings.TrimRight(orig.ServiceURL, "/"),
		orig.Conversation.ID)

	body, err := json.Marshal(reply)
	if err != nil {
		return fmt.Errorf("marshal reply: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if oh != nil {
		if authz := b.tokens.authorizationHeader(ctx, oh.botAppID, oh.botPassword, oh.tenantID); authz != "" {
			req.Header.Set("Authorization", authz)
		}
	}

	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("post reply: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		return fmt.Errorf("connector returned status %d", resp.StatusCode)
	}

	log.Printf("[TeamsBot] Reply posted to %s (status=%d)", u, resp.StatusCode)
	return nil
}

func (b *Bot) findOrgByRecipient(recipient *ChannelAccount) *orgHandler {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if len(b.orgs) == 0 {
		log.Printf("[TeamsBot] findOrgByRecipient: no orgs in bot")
		return nil
	}
	if recipient != nil && recipient.ID != "" {
		for _, oh := range b.orgs {
			if oh.botAppID == recipient.ID {
				log.Printf("[TeamsBot] findOrgByRecipient: matched org %d by recipient appID %s", oh.orgID, recipient.ID)
				return oh
			}
		}
	}

	for _, oh := range b.orgs {
		log.Printf("[TeamsBot] findOrgByRecipient: fallback to org %d", oh.orgID)
		return oh
	}
	return nil
}

func (oh *orgHandler) ensureAgent(ctx context.Context) error {
	oh.agentMu.Lock()
	defer oh.agentMu.Unlock()
	if oh.agent != nil {
		return nil
	}

	mcpSession, err := mcpagent.ConnectMCP(ctx, oh.mcpServerURL, oh.mcpHeaders)
	if err != nil {
		return fmt.Errorf("failed to connect to MCP server: %w", err)
	}

	provider := mcpagent.NewProvider(oh.connector)
	if oh.orgName != "" {
		mcpSession.OrgName = oh.orgName
	}
	mcpSession.OrgID = oh.orgID
	agent := mcpagent.NewAgent(provider, mcpSession, oh.maxSteps).WithAnalytics(oh.analytics)

	oh.agent = agent
	return nil
}

func (oh *orgHandler) pruneConversationsLocked() {
	count := len(oh.conversations)
	if count <= maxHistorySize {
		return
	}
	remove := count - maxHistorySize
	for id := range oh.conversations {
		if remove <= 0 {
			break
		}
		delete(oh.conversations, id)
		remove--
	}
}
