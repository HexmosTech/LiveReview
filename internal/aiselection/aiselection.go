// Package aiselection resolves an org's AI connector(s) into a review.AIConfig, shared by the API layer and background workers without an import cycle.
package aiselection

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"

	"github.com/livereview/internal/aiconnectors"
	"github.com/livereview/internal/aidefault"
	"github.com/livereview/internal/license"
	"github.com/livereview/internal/review"
	"github.com/livereview/internal/reviewperf"
	storageaiconnectors "github.com/livereview/storage/aiconnectors"
	storageappsumo "github.com/livereview/storage/appsumo"
)

// Selection holds the resolved leader (and optional helper) AI configuration for a review.
type Selection struct {
	Leader        review.AIConfig
	Helper        *review.AIConfig
	HelperEnabled bool
	HelperMode    string

	// EffectiveMaxConcurrentBatches and EffectiveReviewTimeoutSeconds are the
	// org's optional soft preference resolved against the instance-wide
	// ceiling (see internal/reviewperf) - always safe to use directly when
	// building a review.Config, never requiring the caller to re-clamp.
	EffectiveMaxConcurrentBatches int
	EffectiveReviewTimeoutSeconds int
}

// GetReviewAISelection resolves the org's Leader (and, if enabled, Helper) AI connector, same rules as manual/webhook reviews.
func GetReviewAISelection(ctx context.Context, db *sql.DB, orgID int64, planCode license.PlanType) (*Selection, error) {
	storage := aiconnectors.NewStorage(db)
	leaderConnectors, err := storage.GetConnectorsByRole(ctx, orgID, storageaiconnectors.AIConnectorRoleLeader)
	if err != nil {
		return nil, fmt.Errorf("failed to get Leader AI connectors: %w", err)
	}

	leaderConfig, err := selectLeaderAIConfig(ctx, db, orgID, leaderConnectors, planCode)
	if err != nil {
		return nil, err
	}

	settingsStore := storageaiconnectors.NewReviewAISettingsStore(db)
	settings, err := settingsStore.GetByOrgID(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to get review AI settings: %w", err)
	}

	perfSettings, err := reviewperf.Load(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("failed to load review performance settings: %w", err)
	}

	selection := &Selection{
		Leader:                        leaderConfig,
		HelperEnabled:                 settings.HelperEnabled,
		HelperMode:                    settings.HelperMode,
		EffectiveMaxConcurrentBatches: perfSettings.ResolveMaxConcurrentBatches(settings.PreferredMaxConcurrentBatches),
		EffectiveReviewTimeoutSeconds: perfSettings.ResolveReviewTimeoutSeconds(settings.PreferredReviewTimeoutSeconds),
	}

	if !settings.HelperEnabled {
		return selection, nil
	}

	helperConnectors, err := storage.GetConnectorsByRole(ctx, orgID, storageaiconnectors.AIConnectorRoleHelper)
	if err != nil {
		return nil, fmt.Errorf("failed to get Helper AI connectors: %w", err)
	}
	if len(helperConnectors) == 0 {
		// Adaptive Review is on but no helper connector is configured - degrade to leader-only.
		selection.HelperEnabled = false
		return selection, nil
	}
	if planCode.IsAppSumo() {
		// The helper always needs the org's own key: only the leader's LOC count against the free allowance,
		// so a helper on our model would be free use of it.
		helperConnectors = withoutManaged(helperConnectors)
		if len(helperConnectors) == 0 {
			selection.HelperEnabled = false
			return selection, nil
		}
	}
	helperConfig, err := selectHelperAIConfig(ctx, db, helperConnectors)
	if err != nil {
		return nil, err
	}
	selection.Helper = &helperConfig

	return selection, nil
}

func selectLeaderAIConfig(ctx context.Context, db *sql.DB, orgID int64, connectors []*aiconnectors.ConnectorRecord, planCode license.PlanType) (review.AIConfig, error) {
	if planCode == "" {
		planCode = license.PlanFree30K
	}

	if planCode.IsAppSumo() {
		return selectAppSumoLeaderAIConfig(ctx, db, orgID, connectors)
	}

	if planCode == license.PlanFree30K {
		var byokConnector, managedConnector *aiconnectors.ConnectorRecord
		for _, c := range connectors {
			if c.ProviderName != aidefault.ProviderName {
				if byokConnector == nil {
					byokConnector = c
				}
			} else if managedConnector == nil {
				managedConnector = c
			}
		}
		// The org's own key always wins.
		if byokConnector != nil {
			return buildBYOKAIConfig(ctx, db, byokConnector, "byok_required")
		}
		// Orgs created through /gh-login?src=launch-trial may use the LiveReview model on Free (still within the
		// Free plan's monthly LOC limit).
		if managedConnector != nil {
			granted, err := storageaiconnectors.NewManagedAIStore(db).HasFreeManagedAI(ctx, orgID)
			if err != nil {
				return review.AIConfig{}, fmt.Errorf("failed to check the organization's LiveReview AI access: %w", err)
			}
			if granted {
				return buildDefaultAIConfig(ctx, db, managedConnector)
			}
		}
		return review.AIConfig{}, fmt.Errorf("the Free plan requires you to configure your own LLM API key (BYOK) for your organization.")
	}

	switch kind, connector := paidLeaderChoice(planCode, connectors); kind {
	case leaderManagedConnector:
		return buildDefaultAIConfig(ctx, db, connector)
	case leaderOwnKey:
		mode := "byok_optional"
		if planCode == license.PlanTeam32USD {
			mode = "byok_override"
		}
		return buildBYOKAIConfig(ctx, db, connector, mode)
	case leaderManagedDefaultTier:
		// A paid Cloud org with no AI connector at all still reviews on the LiveReview AI Model.
		return buildDefaultAIConfig(ctx, db, &aiconnectors.ConnectorRecord{
			ProviderName:  aidefault.ProviderName,
			ConnectorName: "LiveReview AI Model",
			SelectedModel: sql.NullString{String: "default", Valid: true},
		})
	default:
		return buildHostedAutoAIConfig(ctx, db)
	}
}

type leaderKind int

const (
	leaderOwnKey             leaderKind = iota // the org's own provider key
	leaderManagedConnector                     // the org's "LiveReview AI Model" connector (active managed config)
	leaderManagedDefaultTier                   // no connector: the managed config's main tier
	leaderHostedEnv                            // no connector on a licensed self-hosted install: LIVEREVIEW_HOSTED_* env
)

// paidLeaderChoice decides, for every plan but Free, where a review's main model comes from. The org's first leader
// connector wins; the LiveReview AI Model connector resolves to the active managed configuration on every paid
// plan (team_32usd and the loc_* plans alike). With no connector, Cloud plans use the managed model and a licensed
// self-hosted install keeps its LIVEREVIEW_HOSTED_* env configuration.
func paidLeaderChoice(planCode license.PlanType, connectors []*aiconnectors.ConnectorRecord) (leaderKind, *aiconnectors.ConnectorRecord) {
	if len(connectors) > 0 {
		if connectors[0].ProviderName == aidefault.ProviderName {
			return leaderManagedConnector, connectors[0]
		}
		return leaderOwnKey, connectors[0]
	}
	if planCode == license.PlanEnterpriseSelfhosted {
		return leaderHostedEnv, nil
	}
	return leaderManagedDefaultTier, nil
}

func selectHelperAIConfig(ctx context.Context, db *sql.DB, connectors []*aiconnectors.ConnectorRecord) (review.AIConfig, error) {
	if len(connectors) == 0 {
		// Defensive: callers should already route around this via GetReviewAISelection's check.
		return review.AIConfig{}, fmt.Errorf("helper model is enabled but no Helper AI connector is configured")
	}
	connector := connectors[0]
	if connector.ProviderName == aidefault.ProviderName {
		return buildDefaultAIConfig(ctx, db, connector)
	}
	return buildBYOKAIConfig(ctx, db, connector, "helper_connector")
}

func buildDefaultAIConfig(ctx context.Context, db *sql.DB, record *aiconnectors.ConnectorRecord) (review.AIConfig, error) {
	tier := record.GetSelectedModel()
	if tier == "" {
		tier = "default"
	}
	options, err := aidefault.ResolveConnectorOptions(ctx, db, tier)
	if err != nil {
		return review.AIConfig{}, fmt.Errorf("failed to resolve managed AI options for tier %s: %w", tier, err)
	}

	configMap := map[string]interface{}{
		"provider_name":       record.ProviderName,
		"ai_provider_type":    string(options.Provider),
		"connector_name":      record.ConnectorName,
		"display_order":       record.DisplayOrder,
		"ai_execution_mode":   "managed_default",
		"ai_execution_source": "internal",
	}
	if options.GCPProjectID != "" {
		configMap["gcp_project_id"] = options.GCPProjectID
	}
	if options.GCPLocation != "" {
		configMap["gcp_location"] = options.GCPLocation
	}

	return review.AIConfig{
		Type:        "langchain",
		APIKey:      options.APIKey,
		Model:       options.ModelConfig.Model,
		Temperature: 0.4,
		Config:      configMap,
	}, nil
}

func buildBYOKAIConfig(ctx context.Context, db *sql.DB, connector *aiconnectors.ConnectorRecord, executionMode string) (review.AIConfig, error) {
	if connector == nil {
		return review.AIConfig{}, fmt.Errorf("connector is required for BYOK mode")
	}

	aiType := "langchain" // We always use langchain as the AI type

	var model string
	if connector.SelectedModel.Valid && connector.SelectedModel.String != "" {
		model = connector.SelectedModel.String
	} else {
		storage := aiconnectors.NewStorage(db)
		model = storage.GetDefaultModel(ctx, connector.Provider)
		if model == "" {
			return review.AIConfig{}, fmt.Errorf("no active default model configured in database for provider %s", connector.ProviderName)
		}
	}

	configMap := map[string]interface{}{
		"provider_name":       connector.ProviderName,
		"connector_name":      connector.ConnectorName,
		"display_order":       connector.DisplayOrder,
		"ai_execution_mode":   executionMode,
		"ai_execution_source": "connector",
	}

	if connector.GCPProjectID.Valid && connector.GCPProjectID.String != "" {
		configMap["gcp_project_id"] = connector.GCPProjectID.String
	}
	if connector.GCPLocation.Valid && connector.GCPLocation.String != "" {
		configMap["gcp_location"] = connector.GCPLocation.String
	}
	if connector.AWSAccessKeyID.Valid && connector.AWSAccessKeyID.String != "" {
		configMap["aws_access_key_id"] = connector.AWSAccessKeyID.String
	}
	if connector.AWSRegion.Valid && connector.AWSRegion.String != "" {
		configMap["aws_region"] = connector.AWSRegion.String
	}

	baseURL := ""
	if connector.BaseURL.Valid && connector.BaseURL.String != "" {
		baseURL = connector.BaseURL.String
	}
	baseURL = aiconnectors.ResolveBaseURLForProviderName(connector.ProviderName, baseURL)

	if baseURL != "" {
		configMap["base_url"] = baseURL
	}

	return review.AIConfig{
		Type:        aiType,
		APIKey:      connector.ApiKey,
		Model:       model,
		Temperature: 0.4,
		Config:      configMap,
	}, nil
}

func buildHostedAutoAIConfig(ctx context.Context, db *sql.DB) (review.AIConfig, error) {
	providerName := strings.TrimSpace(os.Getenv("LIVEREVIEW_HOSTED_AI_PROVIDER"))
	if providerName == "" {
		providerName = "gemini"
	}

	model := strings.TrimSpace(os.Getenv("LIVEREVIEW_HOSTED_AI_MODEL"))
	if model == "" {
		storage := aiconnectors.NewStorage(db)
		model = storage.GetDefaultModel(ctx, aiconnectors.Provider(providerName))
		if model == "" {
			return review.AIConfig{}, fmt.Errorf("no active default model configured in database for hosted provider %s", providerName)
		}
	}

	apiKey := ""
	switch providerName {
	case "gemini":
		apiKey = strings.TrimSpace(os.Getenv("LIVEREVIEW_HOSTED_GEMINI_API_KEY"))
		if apiKey == "" {
			apiKey = strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
		}
	case "openai":
		apiKey = strings.TrimSpace(os.Getenv("LIVEREVIEW_HOSTED_OPENAI_API_KEY"))
		if apiKey == "" {
			apiKey = strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
		}
	case "deepseek":
		apiKey = strings.TrimSpace(os.Getenv("LIVEREVIEW_HOSTED_DEEPSEEK_API_KEY"))
		if apiKey == "" {
			apiKey = strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
		}
	case "openrouter":
		apiKey = strings.TrimSpace(os.Getenv("LIVEREVIEW_HOSTED_OPENROUTER_API_KEY"))
		if apiKey == "" {
			apiKey = strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY"))
		}
	case "claude":
		apiKey = strings.TrimSpace(os.Getenv("LIVEREVIEW_HOSTED_CLAUDE_API_KEY"))
		if apiKey == "" {
			apiKey = strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
		}
	case "ollama":
		// Ollama does not require API key.
	default:
		return review.AIConfig{}, fmt.Errorf("unsupported hosted auto provider: %s", providerName)
	}

	if providerName != "ollama" && apiKey == "" {
		return review.AIConfig{}, fmt.Errorf("hosted auto provider '%s' is configured without API key; set LIVEREVIEW_HOSTED_*_API_KEY", providerName)
	}

	configMap := map[string]interface{}{
		"provider_name":       providerName,
		"connector_name":      "Hosted Auto",
		"display_order":       -1,
		"ai_execution_mode":   "hosted_auto",
		"ai_execution_source": "platform",
	}

	baseURL := aiconnectors.ResolveBaseURLForProviderName(providerName, strings.TrimSpace(os.Getenv("LIVEREVIEW_HOSTED_AI_BASE_URL")))
	if baseURL != "" {
		configMap["base_url"] = baseURL
	}

	return review.AIConfig{
		Type:        "langchain",
		APIKey:      apiKey,
		Model:       model,
		Temperature: 0.4,
		Config:      configMap,
	}, nil
}

// ErrAppSumoAllowanceUsed is returned when an AppSumo org has used its free LOC on our model and has not
// added its own AI key.
var ErrAppSumoAllowanceUsed = fmt.Errorf("your free %dK LOC on our model is used up. Add your own AI key in AI Settings to keep reviewing", license.AppSumoManagedLOCAllowance/1000)

// selectAppSumoLeaderAIConfig: AppSumo plans are BYOK, with a one-time free allowance on our model.
// The org's own key always wins; otherwise our model serves reviews while allowance remains (tagged
// appsumo_trial so they count against it). It never falls through to the paid plans' hosted default.
func selectAppSumoLeaderAIConfig(ctx context.Context, db *sql.DB, orgID int64, connectors []*aiconnectors.ConnectorRecord) (review.AIConfig, error) {
	var managed *aiconnectors.ConnectorRecord
	for _, c := range connectors {
		if c.ProviderName != aidefault.ProviderName {
			return buildBYOKAIConfig(ctx, db, c, "byok_required")
		}
		if managed == nil {
			managed = c
		}
	}
	if managed == nil {
		return review.AIConfig{}, fmt.Errorf("no AI connector is configured. Add your own AI key in AI Settings to start reviewing")
	}
	remaining, err := appSumoAllowanceRemaining(ctx, db, orgID)
	if err != nil {
		return review.AIConfig{}, err
	}
	// Checked before the review, with no reservation: reviews already running when the allowance runs out
	// may finish over it. Accepted (see docs/appsumo-licensing-plan.md).
	if remaining <= 0 {
		return review.AIConfig{}, ErrAppSumoAllowanceUsed
	}
	cfg, err := buildDefaultAIConfig(ctx, db, managed)
	if err != nil {
		return review.AIConfig{}, err
	}
	cfg.Config["ai_execution_source"] = storageappsumo.ExecutionSourceAppSumoTrial
	return cfg, nil
}

func appSumoAllowanceRemaining(ctx context.Context, db *sql.DB, orgID int64) (int64, error) {
	allowance, used, err := storageappsumo.ManagedAllowance(ctx, db, orgID)
	if err != nil {
		return 0, fmt.Errorf("failed to check the free allowance on our model: %w", err)
	}
	if !allowance.Valid {
		return 0, nil
	}
	return allowance.Int64 - used, nil
}

func withoutManaged(connectors []*aiconnectors.ConnectorRecord) []*aiconnectors.ConnectorRecord {
	out := make([]*aiconnectors.ConnectorRecord, 0, len(connectors))
	for _, c := range connectors {
		if c.ProviderName != aidefault.ProviderName {
			out = append(out, c)
		}
	}
	return out
}

// withoutManagedUnlessAllowance drops managed (our model) connectors once an AppSumo org's free
// allowance is used up.
func withoutManagedUnlessAllowance(ctx context.Context, db *sql.DB, orgID int64, connectors []*aiconnectors.ConnectorRecord) ([]*aiconnectors.ConnectorRecord, error) {
	remaining, err := appSumoAllowanceRemaining(ctx, db, orgID)
	if err != nil {
		return nil, err
	}
	if remaining > 0 {
		return connectors, nil
	}
	out := make([]*aiconnectors.ConnectorRecord, 0, len(connectors))
	for _, c := range connectors {
		if c.ProviderName != aidefault.ProviderName {
			out = append(out, c)
		}
	}
	return out, nil
}

// WithoutManagedUnlessAllowance is the exported form for Livi chat, which resolves connectors itself.
func WithoutManagedUnlessAllowance(ctx context.Context, db *sql.DB, orgID int64, planCode license.PlanType, connectors []*aiconnectors.ConnectorRecord) ([]*aiconnectors.ConnectorRecord, error) {
	if !planCode.IsAppSumo() {
		return connectors, nil
	}
	return withoutManagedUnlessAllowance(ctx, db, orgID, connectors)
}
