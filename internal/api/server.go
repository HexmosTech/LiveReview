package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/livereview/internal/securitystandards"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	mcpserver "github.com/BrunoKrugel/echo-mcp"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/livereview/internal/aiconnectors"
	"github.com/livereview/internal/aiselection"
	"github.com/livereview/internal/api/auth"
	apimiddleware "github.com/livereview/internal/api/middleware"
	"github.com/livereview/internal/api/organizations"
	"github.com/livereview/internal/api/users"
	"github.com/livereview/internal/auditlog"
	"github.com/livereview/internal/blastradius/crossrepolink"
	"github.com/livereview/internal/database"
	"github.com/livereview/internal/discordbot"
	"github.com/livereview/internal/docindex"
	"github.com/livereview/internal/githubapp"
	"github.com/livereview/internal/jobqueue"
	"github.com/livereview/internal/learnings"
	"github.com/livereview/internal/license"
	"github.com/livereview/internal/license/payment"
	"github.com/livereview/internal/logging"
	"github.com/livereview/internal/mcpagent"
	"github.com/livereview/internal/orgname"
	azuredevopsprovider "github.com/livereview/internal/provider_input/azuredevops"
	bitbucketprovider "github.com/livereview/internal/provider_input/bitbucket"
	giteaprovider "github.com/livereview/internal/provider_input/gitea"
	githubprovider "github.com/livereview/internal/provider_input/github"
	gitlabprovider "github.com/livereview/internal/provider_input/gitlab"
	azuredevopsoutput "github.com/livereview/internal/provider_output/azuredevops"
	bitbucketoutput "github.com/livereview/internal/provider_output/bitbucket"
	giteaoutput "github.com/livereview/internal/provider_output/gitea"
	githuboutput "github.com/livereview/internal/provider_output/github"
	gitlaboutput "github.com/livereview/internal/provider_output/gitlab"
	"github.com/livereview/internal/providers/azuredevops"
	"github.com/livereview/internal/pushnotify"
	reviewprocessor "github.com/livereview/internal/review_processor"
	"github.com/livereview/internal/scheduledreview"
	"github.com/livereview/internal/scim"
	"github.com/livereview/internal/secretbox"
	"github.com/livereview/internal/slackbot"
	"github.com/livereview/internal/sso"
	"github.com/livereview/internal/teamsbot"
	storageanalytics "github.com/livereview/storage/analytics"
	storageappsumo "github.com/livereview/storage/appsumo"
	"github.com/livereview/storage/core"
	"github.com/livereview/storage/dashboard"
	// Import FetchGitLabProfile
)

// VersionInfo holds version information for the API
type VersionInfo struct {
	Version   string
	GitCommit string
	BuildTime string
	Dirty     bool
}

// DeploymentConfig holds deployment mode configuration
type DeploymentConfig struct {
	BackendPort     int
	FrontendPort    int
	ReverseProxy    bool
	IsCloud         bool   // cloud vs self-hosted deployment
	Mode            string // derived: "demo" or "production"
	WebhooksEnabled bool   // derived: based on mode
	AtlasEnabled    bool   // enable/disable Atlas Cloud provider
}

// getEnvInt retrieves an integer environment variable with a default value
func getEnvInt(key string, defaultValue int) int {
	if valueStr := os.Getenv(key); valueStr != "" {
		if value, err := strconv.Atoi(valueStr); err == nil {
			return value
		}
	}
	return defaultValue
}

// getEnvBool retrieves a boolean environment variable with a default value
func getEnvBool(key string, defaultValue bool) bool {
	valueStr := os.Getenv(key)
	fmt.Printf("Environment Variable '%s': %s\n", key, valueStr)
	if valueStr == "" {
		return defaultValue
	}
	valueStr = strings.ToLower(valueStr)
	valueStr = strings.TrimSpace(valueStr)
	return valueStr == "true" || valueStr == "1"
}

// isCloudMode checks if LiveReview is running in cloud mode
func isCloudMode() bool {
	return getEnvBool("LIVEREVIEW_IS_CLOUD", false)
}

// getDeploymentConfig reads deployment configuration from environment variables
func getDeploymentConfig() *DeploymentConfig {
	config := &DeploymentConfig{
		BackendPort:  getEnvInt("LIVEREVIEW_BACKEND_PORT", 8888),
		FrontendPort: getEnvInt("LIVEREVIEW_FRONTEND_PORT", 8081),
		ReverseProxy: getEnvBool("LIVEREVIEW_REVERSE_PROXY", false),
		IsCloud:      getEnvBool("LIVEREVIEW_IS_CLOUD", false),
		AtlasEnabled: getEnvBool("LIVEREVIEW_ATLAS_ENABLED", true),
	}

	// Auto-configure derived values
	if config.ReverseProxy {
		config.Mode = "production"
		config.WebhooksEnabled = true
	} else {
		config.Mode = "demo"
		config.WebhooksEnabled = false
	}

	return config
}

func isMCPRequest(c echo.Context) bool {
	if c == nil || c.Request() == nil {
		return false
	}
	return c.Request().Header.Get("X-MCP-Request") == "true"
}

// Server represents the API server
type Server struct {
	echo                            *echo.Echo
	port                            int
	db                              *sql.DB
	jobQueue                        *jobqueue.JobQueue
	dashboardManager                *DashboardManager
	eventCompactionManager          *EventCompactionManager
	preloadedChangesArchivalManager *PreloadedChangesArchivalManager
	auditRecorder                   *auditlog.Recorder
	auditRegistry                   *auditlog.Registry
	auditMaintenance                *AuditMaintenanceManager
	autoWebhookInstaller            *AutoWebhookInstaller
	versionInfo                     *VersionInfo
	deploymentConfig                *DeploymentConfig
	authHandlers                    *auth.AuthHandlers
	ssoStore                        *sso.Store // nil only if the secret box failed to init (see SetSSO wiring)
	scimTokens                      *scim.TokenStore
	githubApp                       *githubapp.Config // nil unless GITHUB_APP_* is configured
	shareBox                        *sso.SecretBox    // encrypts share-link tokens so they can be shown again
	githubAppSecret                 []byte            // HMAC key for the GitHub App OAuth state
	tokenService                    *auth.TokenService
	userHandlers                    *users.UserHandlers
	userService                     *users.UserService
	profileHandlers                 *users.ProfileHandlers
	orgHandlers                     *organizations.OrganizationHandlers
	orgService                      *organizations.OrganizationService
	testHandlers                    *TestHandlers
	devMode                         bool
	_licenseSvc                     interface{} // holds *license.Service lazily (typed in license.go)
	licenseScheduler                *license.Scheduler
	billingActionsCancel            context.CancelFunc
	modelSyncCancel                 context.CancelFunc
	slackBotCancel                  context.CancelFunc
	scheduledReviewCancel           context.CancelFunc
	scheduledReviewWakeCh           chan struct{}

	// V2 Webhook Providers
	gitlabProviderV2      *gitlabprovider.GitLabV2Provider
	githubProviderV2      *githubprovider.GitHubV2Provider
	bitbucketProviderV2   *bitbucketprovider.BitbucketV2Provider
	giteaProviderV2       *giteaprovider.GiteaV2Provider
	azuredevopsProviderV2 *azuredevopsprovider.AzureDevOpsV2Provider

	gitlabAuthService *gitlabprovider.AuthService

	// V2 Webhook Registry
	webhookRegistryV2 *WebhookProviderRegistry

	// V2 Webhook Orchestrator
	webhookOrchestratorV2 *WebhookOrchestratorV2

	learningsService *learnings.Service

	// slackBot is ONE *slackbot.Bot instance, but that type is itself
	// multi-tenant: it owns a socket runner per distinct Slack app token,
	// each of which can hold many orgs (see slackbot.Bot/New's grouping-by
	// app-token logic in internal/slackbot/bot.go). "One field, one org" is
	// NOT how to read this - every enabled org config, across every Slack
	// app, lives inside this single value.
	slackBot   *slackbot.Bot
	slackBotMu sync.Mutex // guards slackBot against concurrent PutSlackConfig/DeleteSlackConfig calls

	teamsHandler   *teamsbot.Handler
	teamsHandlerMu sync.Mutex // guards teamsHandler against concurrent UpdateTeamsConfig/DeleteTeamsConfig calls

	discordBot       *discordbot.Bot
	discordBotCancel context.CancelFunc

	openapiSpec string
}

// appContext initializes the core backend database, configurations, queues, and provider subsystems
func appContext(port int, versionInfo *VersionInfo) (*Server, error) {
	if versionInfo != nil {
		// Certificates name the exact build that produced them.
		securitystandards.SetBuildInfo(versionInfo.Version, versionInfo.GitCommit)
	}
	// Load environment variables from .env file
	env := map[string]string{} // nosemgrep: trailofbits.go.iterate-over-empty-map.iterate-over-empty-map -- reassigned from loadEnvFile below before it's iterated

	// Try loading .env, but don't fail if missing
	if loadedEnv, err := loadEnvFile(".env"); err == nil {
		env = loadedEnv
	} else {
		fmt.Printf(
			"error loading .env file: %v\n\nUsing environment variables instead.\nIf needed, create a .env file with DATABASE_URL like:\nDATABASE_URL=postgres://username:password@localhost:5432/dbname?sslmode=disable\n",
			err,
		)
	}

	// Log which .env variables were loaded, not their values - env holds
	// this deployment's secrets (DATABASE_URL, JWT_SECRET, payment provider
	// keys, webhook secrets, etc), so printing the full map would put all
	// of them in cleartext in the startup log on every boot.
	envKeys := make([]string, 0, len(env))
	for k := range env {
		envKeys = append(envKeys, k)
	}
	sort.Strings(envKeys)
	fmt.Printf("Environment Variables loaded from .env: %v\n", envKeys)

	// Get deployment configuration from environment variables
	deploymentConfig := getDeploymentConfig()
	// print all the attributes of deploymentConfig
	fmt.Printf("Deployment Config: %+v\n", deploymentConfig)
	// print the present/active directory
	cwd, _ := os.Getwd()
	fmt.Printf("Current Working Directory: %s\n", cwd)

	// Override port from deployment config if provided
	if deploymentConfig.BackendPort != 8888 {
		port = deploymentConfig.BackendPort
	}

	dbURL := env["DATABASE_URL"]
	if dbURL == "" {
		dbURL = os.Getenv("DATABASE_URL")
	}
	if dbURL == "" {
		return nil, fmt.Errorf(
			"DATABASE_URL not found in .env file or environment variables\n\n" +
				"Please add DATABASE_URL to your .env file or export it as an environment variable:\n" +
				"DATABASE_URL=postgres://username:password@localhost:5432/dbname?sslmode=disable",
		)
	}

	jwtSecret := env["JWT_SECRET"]
	if jwtSecret == "" {
		jwtSecret = os.Getenv("JWT_SECRET")
	}
	if jwtSecret == "" {
		return nil, fmt.Errorf(
			"JWT_SECRET not found in .env file or environment variables\n\n" +
				"Please add JWT_SECRET to your .env file or export it as an environment variable:\n" +
				"JWT_SECRET=your-secure-random-secret-key",
		)
	}

	// Git provider tokens and webhook secrets are encrypted at rest with a dedicated key,
	// separate from JWT_SECRET. Fail fast here rather than on the first request that needs it.
	if err := secretbox.Init(context.Background(), &secretbox.EnvKeyProvider{
		Getenv: func(k string) string {
			if v := env[k]; v != "" {
				return v
			}
			return os.Getenv(k)
		},
	}); err != nil {
		return nil, err
	}

	planCatalogPath := strings.TrimSpace(os.Getenv("LIVEREVIEW_PLAN_CATALOG_PATH"))
	if planCatalogPath == "" {
		planCatalogPath = license.DefaultPlanCatalogPath
	}
	if err := license.SyncPlanDefinitionsFromCatalog(planCatalogPath); err != nil {
		return nil, fmt.Errorf("failed to sync plan catalog from %s: %w", planCatalogPath, err)
	}

	// Check if development mode is enabled (for test endpoints and debug features)
	devMode := false
	if devModeStr, exists := env["DEV_MODE"]; exists {
		devMode = devModeStr == "true" || devModeStr == "1"
	}

	// Validate database connection
	err := validateDatabaseConnection(dbURL)
	if err != nil {
		return nil, err
	}

	// Open database connection
	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		return nil, fmt.Errorf("failed to open database connection: %v", err)
	}
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)

	if err := secretbox.Prepare(context.Background(), db); err != nil {
		return nil, err
	}

	if err := ensureRequiredBillingSchema(context.Background(), db); err != nil {
		return nil, err
	}
	// AppSumo lifetime plans exist only in Cloud. A tier missing from the catalog file would silently
	// become Free, and a missing quota policy would break usage settlement, so fail fast instead.
	if deploymentConfig.IsCloud {
		if err := license.ValidateAppSumoPlansLoaded(); err != nil {
			return nil, fmt.Errorf("appsumo plan catalog check failed (%s): %w", planCatalogPath, err)
		}
		if err := storageappsumo.CheckSchemaReady(context.Background(), db, appSumoPlanCodeStrings()); err != nil {
			return nil, err
		}
	}

	// Initialize job queue
	jq, err := jobqueue.NewJobQueue(dbURL, db)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize job queue: %v", err)
	}

	// Initialize dashboard manager — one goroutine refreshing onboarding data and dashboard_cache every 5 minutes.
	schedulerLockStore := core.NewSchedulerLockStore(db)
	dashboardCacheStore := dashboard.NewCacheStore(db)
	dashboardManager := NewDashboardManager(db, schedulerLockStore, dashboardCacheStore)
	dashboardManager.SetCloudMode(deploymentConfig.IsCloud)

	// Initialize event compaction manager — one goroutine compacting review_events logs daily.
	eventCompactionManager := NewEventCompactionManager(db)

	// Initialize preloaded_changes archival manager — background cron archiving preloaded_changes > 30 days to Blob Storage via River.
	preloadedChangesArchivalManager := NewPreloadedChangesArchivalManager(db, jq)

	// Initialize auto webhook installer
	autoWebhookInstaller := NewAutoWebhookInstaller(db, nil, jq) // server will be set later

	// Initialize authentication system
	tokenService := auth.NewTokenService(db, jwtSecret)
	authHandlers := auth.NewAuthHandlers(tokenService, db)

	// Enterprise SSO (OIDC/SAML) - see docs/sso.md. The secret box reuses
	// JWT_SECRET rather than requiring a dedicated encryption key.
	var ssoStore *sso.Store
	var ssoIdentities *sso.IdentityStore
	if ssoBox, err := sso.NewSecretBox(jwtSecret); err != nil {
		log.Printf("[sso] disabled: %v", err)
	} else {
		ssoStore = sso.NewStore(db, ssoBox)
		authHandlers.SetSSO(ssoStore, jwtSecret)
		ssoIdentities = sso.NewIdentityStore(db, ssoBox)
		authHandlers.SetSSOIdentities(ssoIdentities)
	}

	// Separate key from SSO's, derived from the same secret.
	shareBox, err := sso.NewSecretBox(jwtSecret + ":share-links")
	if err != nil {
		log.Printf("[share] links cannot be shown again after creation: %v", err)
	}

	// Audit trail framework: recorder + route-spec registry. The HTTP
	// middleware records mutations automatically; see AGENTS.md.
	auditRecorder := auditlog.NewRecorder(db)
	auditRegistry := auditlog.NewRegistry()
	authHandlers.SetAuditRecorder(auditRecorder)

	// Initialize user management system
	apiKeyManager := NewAPIKeyManager(db)

	// Wire up eager onboarding-API-key creation for new cloud signups (see
	// AuthHandlers.SetOnboardingKeyGenerator / EnsureCloudUser) - injected here rather than
	// imported directly in package auth, since this package already imports internal/api/auth.
	authHandlers.SetOnboardingKeyGenerator(func(tx *sql.Tx, userID, orgID int64) (string, error) {
		_, key, err := apiKeyManager.CreateAPIKeyTx(tx, userID, orgID, "Onboarding API Key", []string{}, nil)
		return key, err
	})
	userService := users.NewUserService(db, func(tx *sql.Tx, userID, orgID int64) (string, error) {
		_, key, err := apiKeyManager.CreateAPIKeyTx(tx, userID, orgID, "Onboarding API Key", []string{}, nil)
		return key, err
	}, auditRecorder)
	userHandlers := users.NewUserHandlers(userService, db)

	// Initialize profile management system
	profileService := users.NewProfileService(db)
	profileHandlers := users.NewProfileHandlers(profileService, db, auditRecorder)

	// Initialize organization management system
	logger := log.New(os.Stdout, "[ORG] ", log.LstdFlags)
	orgService := organizations.NewOrganizationService(db, logger, auditRecorder)
	orgHandlers := organizations.NewOrganizationHandlers(orgService, logger)

	// Initialize test handlers for manual testing
	testHandlers := NewTestHandlers()

	// Start token cleanup scheduler
	tokenService.StartCleanupScheduler()

	triggerAutoInstall := func(integrationID int) {
		if autoWebhookInstaller != nil {
			autoWebhookInstaller.TriggerAutoInstallation(integrationID)
		}
	}

	learningsSvc := learnings.NewService(learnings.NewPostgresStore(db))

	server := &Server{
		port:                            port,
		db:                              db,
		jobQueue:                        jq,
		dashboardManager:                dashboardManager,
		eventCompactionManager:          eventCompactionManager,
		preloadedChangesArchivalManager: preloadedChangesArchivalManager,
		auditRecorder:                   auditRecorder,
		shareBox:                        shareBox,
		auditRegistry:                   auditRegistry,
		autoWebhookInstaller:            autoWebhookInstaller,
		versionInfo:                     versionInfo,
		deploymentConfig:                deploymentConfig,
		authHandlers:                    authHandlers,
		ssoStore:                        ssoStore,
		scimTokens:                      scim.NewTokenStore(db),
		githubApp:                       githubapp.Load(),
		githubAppSecret:                 []byte(jwtSecret),
		tokenService:                    tokenService,
		userHandlers:                    userHandlers,
		userService:                     userService,
		profileHandlers:                 profileHandlers,
		orgHandlers:                     orgHandlers,
		orgService:                      orgService,
		testHandlers:                    testHandlers,
		devMode:                         devMode,
		gitlabAuthService:               gitlabprovider.NewAuthService(db, triggerAutoInstall),
		learningsService:                learningsSvc,
	}

	// Audit maintenance: partitions, archive/retention, anchors.
	server.auditMaintenance = NewAuditMaintenanceManager(db, auditRecorder)

	// Initialize V2 webhook providers
	server.gitlabProviderV2 = gitlabprovider.NewGitLabV2Provider(db, gitlaboutput.NewAPIClient())
	server.githubProviderV2 = githubprovider.NewGitHubV2Provider(db, githuboutput.NewAPIClient())
	server.bitbucketProviderV2 = bitbucketprovider.NewBitbucketV2Provider(db, bitbucketoutput.NewAPIClient())
	server.giteaProviderV2 = giteaprovider.NewGiteaV2Provider(db, giteaoutput.NewAPIClient())
	server.azuredevopsProviderV2 = azuredevopsprovider.NewAzureDevOpsV2Provider(db, azuredevopsoutput.NewAPIClient())

	// Initialize V2 webhook registry
	server.webhookRegistryV2 = NewWebhookProviderRegistry(server)

	// Initialize V2 webhook orchestrator
	server.webhookOrchestratorV2 = NewWebhookOrchestratorV2(server)

	// Register webhook orchestrator callback with reviewprocessor
	reviewprocessor.RegisterWebhookReviewHandler(func(ctx context.Context, db *sql.DB, orgID int64, connectorID int64, eventJSON string, scenarioType string) error {
		return server.webhookOrchestratorV2.ProcessAsync(ctx, orgID, connectorID, eventJSON, scenarioType)
	})

	// Set the server reference in auto webhook installer (circular dependency)
	autoWebhookInstaller.server = server

	if err := BackfillRecentActivityOrgIDs(db); err != nil {
		log.Printf("Failed to backfill recent activity org IDs: %v", err)
	}

	// Validate configuration before starting server
	if err := server.validateConfiguration(); err != nil {
		return nil, fmt.Errorf("configuration validation failed: %w", err)
	}

	// Wires browser push notifications (review progress) into every
	// completion/batch-event write path in one place — see
	// reviewprocessor.SetNotifier's doc comment for why this is a
	// package-level hook rather than threaded through every ReviewManager
	// construction site. Belongs in appContext, not NewServer: the actual
	// batch-completion/status-update writes that trigger notifications run
	// inside the background `worker` process (cmd/worker.go calls
	// WorkerContext, which is appContext without the Echo routing NewServer
	// adds), not the `api` process — wiring this only in NewServer meant it
	// was never set in the worker process at all, so every notification
	// silently no-op'd there with no error or log line.
	reviewprocessor.SetNotifier(pushnotify.New(server.db))

	return server, nil
}

// NewServer creates a new API server with HTTP routing and middlewares initialized
func NewServer(port int, versionInfo *VersionInfo) (*Server, error) {
	server, err := appContext(port, versionInfo)
	if err != nil {
		return nil, err
	}

	e := echo.New()
	e.HideBanner = true

	// Echo v4.16.3 changed the unconfigured default (previously: trust
	// X-Forwarded-For/X-Real-IP unconditionally, GHSA-246p-cpwv-v3jq /
	// GHSA-99jh-6h7p-pp36) to use the raw connection peer only. LiveReview
	// always sits behind a reverse proxy on the same host or Docker network
	// (nginx/Caddy/Apache, see config/*-ssl.conf.example), so the direct
	// peer is loopback/private and trusted by default; the client's real IP
	// is the nearest untrusted hop in X-Forwarded-For. Without this, every
	// request would appear to come from the proxy, breaking IP-based audit
	// logging, SSO/onboarding IP capture, and the subscription rate limiter.
	e.IPExtractor = echo.ExtractIPFromXFFHeader()

	// Middleware
	e.Use(middleware.Recover())
	e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOriginFunc: func(origin string) (bool, error) {
			// Allow localhost for development
			if strings.HasPrefix(origin, "http://localhost:") {
				return true, nil
			}
			// Allow hexmos.com / hexmos.site and all subdomains
			if origin == "https://hexmos.com" || origin == "http://hexmos.com" ||
				origin == "https://hexmos.site" || origin == "http://hexmos.site" {
				return true, nil
			}
			if strings.HasSuffix(origin, ".hexmos.com") || strings.HasSuffix(origin, ".hexmos.site") {
				return true, nil
			}
			return false, nil
		},
		AllowMethods: []string{
			echo.GET, echo.POST, echo.PUT, echo.PATCH, echo.DELETE, echo.OPTIONS,
		},
		AllowHeaders: []string{
			echo.HeaderOrigin,
			echo.HeaderContentType,
			echo.HeaderAccept,
			echo.HeaderAuthorization,
			"X-Requested-With",
			"X-Org-Context",
			shareTokenHeader,
		},
		AllowCredentials: true,
	}))

	// Add database to context
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			c.Set("db", server.db)
			return next(c)
		}
	})

	server.echo = e
	e.Use(server.auditMiddleware)
	server.setupRoutes()
	server.validateAuditCoverage()
	mcp := mcpserver.New(e)
	mcp.RegisterSchema("POST", "/api/v1/connectors/trigger-review", nil, TriggerReviewRequest{})
	mcp.RegisterSchema("POST", "/api/v1/integration_tokens/pat", nil, CreatePATRequest{})
	mcp.RegisterSchema("POST", "/api/v1/billing/upgrade/preview", nil, PlanChangeRequest{})
	mcp.RegisterSchema("POST", "/api/v1/aiconnectors", nil, AIConnectorCreateRequest{})
	mcp.RegisterSchema("GET", "/api/v1/aiconnectors/providers", nil, nil)
	mcp.RegisterSchema("POST", "/api/v1/aiconnectors/validate-key", nil, AIConnectorKeyValidationRequest{})
	mcp.RegisterSchema("PUT", "/api/v1/aiconnectors/reorder", nil, []aiconnectors.DisplayOrderUpdate{})
	mcp.RegisterSchema("GET", "/api/v1/reviews", nil, ReviewsQuery{})
	mcp.RegisterSchema("GET", "/api/v1/reviews/:id", nil, nil)
	mcp.RegisterSchema("GET", "/api/v1/reviews/:id/events", nil, nil)
	mcp.RegisterSchema("GET", "/api/v1/reviews/:id/summary", nil, nil)
	mcp.RegisterSchema("GET", "/api/v1/reviews/:id/accounting", nil, nil)
	mcp.RegisterSchema("GET", "/api/v1/reviews/:id/commits", nil, nil)
	mcp.RegisterSchema("GET", "/api/v1/learnings", nil, LearningsQuery{})
	mcp.RegisterSchema("POST", "/api/v1/learnings", nil, UpsertLearningRequest{})
	mcp.RegisterSchema("GET", "/api/v1/learnings/:id", nil, nil)
	mcp.RegisterSchema("PUT", "/api/v1/learnings/:id", nil, UpdateLearningRequest{})
	mcp.RegisterSchema("DELETE", "/api/v1/learnings/:id", nil, nil)
	mcp.RegisterSchema("GET", "/api/v1/prompts/catalog", nil, nil)
	mcp.RegisterSchema("GET", "/api/v1/prompts/:key/variables", nil, RenderPromptQuery{})
	mcp.RegisterSchema("GET", "/api/v1/prompts/:key/render", nil, RenderPromptQuery{})
	mcp.RegisterSchema("POST", "/api/v1/mcp-agent/chat", nil, MCPAgentChatRequest{})
	mcp.RegisterSchema("GET", "/api/v1/org/members", nil, nil)
	mcp.RegisterSchema("GET", "/api/v1/repositories", nil, RepositoriesQuery{})
	mcp.RegisterSchema("GET", "/api/v1/pull-requests", nil, PullRequestsQuery{})

	mcp.RegisterEndpoints([]string{
		"/api/v1/auth/me",
		"/api/v1/connectors/trigger-review",
		"/api/v1/integration_tokens/pat",
		"/api/v1/quota/status",
		"/api/v1/billing/status",
		"/api/v1/billing/usage/summary",
		"/api/v1/billing/usage/members",
		"/api/v1/billing/usage/operations",
		"/api/v1/billing/upgrade/preview",
		"/api/v1/reviews",
		"/api/v1/reviews/:id",
		"/api/v1/reviews/:id/events",
		"/api/v1/reviews/:id/summary",
		"/api/v1/reviews/:id/accounting",
		"/api/v1/reviews/:id/commits",
		"/api/v1/learnings",
		"/api/v1/learnings/:id",
		"/api/v1/prompts/catalog",
		"/api/v1/prompts/:key/variables",
		"/api/v1/prompts/:key/render",
		"/api/v1/connectors",
		"/api/v1/aiconnectors",
		"/api/v1/aiconnectors/providers",
		"/api/v1/aiconnectors/validate-key",
		"/api/v1/aiconnectors/reorder",
		"/api/v1/mcp-api-integration-guide",
		"/api/v1/mcp-agent/chat",
		"/api/v1/org/members",
		"/api/v1/repositories",
		"/api/v1/pull-requests",
	})

	mcp.Mount("/api/mcp")

	// Enables the Livi/Slack/Discord/Teams chat debug log when LIVI_DEBUG_LOG
	// is set. This process (livereview-api) is the only pm2 app that runs
	// chat/bot code, so wiping the log file here at boot is safe - workers
	// never write to it.
	logging.InitChatDebugLog() // reads LIVI_DEBUG_LOG at boot

	// Resolve the onnxruntime shared library once, up front, and publish the
	// path as DBCTX_ONNXRUNTIME_LIB. Both ONNX consumers in this process (the
	// docindex embedder and dbctx's semantic scorer) need it, and dbctx pins
	// its own copy of the same upstream download URL - so without this it can
	// only fail its own fetch when the primary source is unavailable. Letting
	// one component resolve it means only one place ever downloads, and dbctx
	// reuses the result.
	//
	// Runs in the background: a first-run fetch (primary source, then mirror)
	// must not delay server start. dbctx's index build waits for it because
	// its semantic phase cannot work without the library.
	runtimeLibReady := make(chan struct{}, 1)
	go func() {
		defer func() { runtimeLibReady <- struct{}{} }()
		lib, err := docindex.ResolveRuntimeLibrary()
		if err != nil {
			fmt.Printf("Warning: onnxruntime library unavailable: %v (semantic search and product-guidance doc retrieval will be degraded)\n", err)
			return
		}
		if err := os.Setenv(docindex.OnnxRuntimeLibEnv, lib.Path); err != nil {
			fmt.Printf("Warning: could not set %s: %v (dbctx will try its own download)\n", docindex.OnnxRuntimeLibEnv, err)
			return
		}
		log.Printf("[onnxruntime] resolved %s (version=%q source=%s cached=%t); exported %s for dbctx",
			lib.Path, lib.Version, lib.Source, lib.Cached, docindex.OnnxRuntimeLibEnv)
	}()

	// Starts building the dbctx schema index in the background (non-blocking -
	// see schema_index.go). It replaces the hand-written table listing in the
	// analytics system prompt; a failed/slow build degrades to the static
	// fallback rather than blocking startup or a chat turn indefinitely.
	dsn, dsnErr := database.LoadDatabaseURL()
	if dsnErr != nil {
		fmt.Printf("Warning: dbctx schema index not started: %v (analytics prompts will use the static fallback schema)\n", dsnErr)
	} else {
		go func() {
			// Wait for the shared-library hand-off above, but not forever: a
			// hanging (not failing) source must not keep the schema index from
			// ever starting. Both libraries guard their process-wide
			// onnxruntime environment with ort.IsInitialized(), so whichever
			// initializes first wins and the other reuses it - no ordering
			// constraint beyond the library path.
			select {
			case <-runtimeLibReady:
			case <-time.After(20 * time.Second):
				fmt.Printf("Warning: onnxruntime library hand-off still pending after 20s; starting dbctx schema index anyway\n")
			}
			mcpagent.InitSchemaIndex(dsn)
		}()
	}

	// Starts building the product-guidance doc index (chromem-go + ONNX embedder)
	// in the background. Agents fall back to this via docindex.GetGlobalIndex()
	// when no per-request index was set, so no other wiring is needed.
	docindex.InitGlobalIndex(context.Background(), docindex.DocsFS)

	// Initialize org-scoped Slack bots (self-hosted only). Each org supplies its
	// own bot + app tokens via the UI, so no server-level env vars are required.
	if !server.deploymentConfig.IsCloud {
		bot, err := startOrgSlackBots(server.db)
		if err != nil {
			fmt.Printf("Warning: Failed to initialize Slack bots: %v (Slack bot disabled)\n", err)
		} else if bot != nil {
			server.slackBot = bot
			fmt.Printf("Slack bot initialized (will start with server)\n")
		}
	}

	// Initialize org-scoped Teams bot (self-hosted only) from DB config
	if !server.deploymentConfig.IsCloud {
		handler, err := teamsbot.NewHandler(server.db)
		if err != nil {
			fmt.Printf("Warning: Failed to initialize Teams bot: %v (Teams bot disabled)\n", err)
		} else if handler != nil {
			server.teamsHandler = handler
			fmt.Printf("Teams bot initialized for %d org(s) (will start with server)\n", len(handler.Bot.GetOrgIDs()))
		} else {
			fmt.Printf("No Teams bot configs found (Teams bot disabled)\n")
		}
	} else {
		fmt.Printf("Cloud mode: Teams bot initialization skipped\n")
	}

	// Initialize org-scoped Discord bot.  In self-hosted mode the bot is
	// configured from the database.  In cloud mode the bot starts only when
	// DISCORD_BOT_TOKEN + DISCORD_BOT_API_KEY env vars are set (public bot).
	bot, err := startOrgDiscordBots(server.db)
	if err != nil {
		fmt.Printf("Warning: Failed to initialize Discord bot: %v (Discord bot disabled)\n", err)
	} else if bot != nil {
		server.discordBot = bot
		fmt.Printf("Discord bot initialized (will start with server)\n")
	} else {
		fmt.Printf("No Discord bot configs found (Discord bot disabled)\n")
	}

	return server, nil
}

// WorkerContext creates a new Server instance optimized for running background workers (no Echo router initialized)
func WorkerContext(versionInfo *VersionInfo) (*Server, error) {
	return appContext(0, versionInfo)
}

// resolveMCPBaseURL derives the MCP endpoint the bots talk to. In cloud mode
// it uses the cloud endpoint; in self-hosted mode it uses the production URL
// set in the instance settings (Settings → Instance → Production URL), falling
// back to the cloud endpoint if none is configured.
func resolveMCPBaseURL(db *sql.DB) string {
	if isCloudMode() {
		return "https://livereview.hexmos.com/api/mcp"
	}
	var prodURL sql.NullString
	if err := db.QueryRow("SELECT livereview_prod_url FROM instance_details LIMIT 1").Scan(&prodURL); err == nil && prodURL.Valid && prodURL.String != "" {
		return strings.TrimSuffix(prodURL.String, "/") + "/api/mcp"
	}
	return "https://livereview.hexmos.com/api/mcp"
}

// defaultSlackMaxAgentSteps caps how many tool-call steps the MCP agent can
// take per Slack turn. Matches the Discord bot's default (see
// startOrgDiscordBots's maxSteps), which is additionally overridable via
// DISCORD_MAX_AGENT_STEPS; Slack has no such override today.
const defaultSlackMaxAgentSteps = 20

// buildOrgSlackConfig resolves the AI connector, MCP URL/headers, and org
// name needed to construct a slackbot.OrgConfig for one org's stored Slack
// config. Returns (nil, err) with a log-ready reason when the org should be
// skipped (missing app token, no usable AI connector, etc.) - shared by
// startOrgSlackBots (boot-time, all orgs) and (*Server).syncSlackBotForOrg
// (live, one org, called right after PutSlackConfig saves).
func buildOrgSlackConfig(db *sql.DB, cfg slackbot.SlackConfig) (*slackbot.OrgConfig, error) {
	if cfg.AppToken == "" {
		return nil, fmt.Errorf("org %d has no app token configured", cfg.OrgID)
	}

	connectorStorage := aiconnectors.NewStorage(db)
	connectors, err := connectorStorage.GetAllConnectors(context.Background(), cfg.OrgID)
	if err != nil {
		return nil, fmt.Errorf("failed to query connectors for org %d: %w", cfg.OrgID, err)
	}
	if len(connectors) == 0 {
		return nil, fmt.Errorf("no AI connectors configured in org %d", cfg.OrgID)
	}

	var connector *aiconnectors.Connector
	for _, record := range connectors {
		options, err := connectorStorage.ResolveConnectorOptions(context.Background(), record)
		if err != nil {
			log.Printf("org %d: connector %q (%s) has no usable model: %v — trying next", record.OrgID, record.ConnectorName, record.ProviderName, err)
			continue
		}
		c, err := aiconnectors.NewConnector(context.Background(), options)
		if err != nil {
			log.Printf("Slack bot org %d: connector %q (%s) failed to init: %v — trying next", cfg.OrgID, record.ConnectorName, record.ProviderName, err)
			continue
		}
		connector = c
		log.Printf("Slack bot org %d: using connector %q (%s, model=%s)", cfg.OrgID, record.ConnectorName, record.ProviderName, options.ModelConfig.Model)
		break
	}
	if connector == nil {
		return nil, fmt.Errorf("all connectors for org %d failed to initialize", cfg.OrgID)
	}

	orgName, orgNameErr := orgname.OrgNameByID(context.Background(), db, cfg.OrgID)
	if orgNameErr != nil {
		log.Printf("Slack bot: failed to resolve org name for org %d: %v", cfg.OrgID, orgNameErr)
	}

	return &slackbot.OrgConfig{
		OrgID:            cfg.OrgID,
		OrgName:          orgName,
		SlackBotToken:    cfg.BotToken,
		SlackAppToken:    cfg.AppToken,
		MCPServerURL:     resolveMCPBaseURL(db),
		MCPHeaders:       map[string]string{"X-API-Key": cfg.APIKey},
		Connector:        connector,
		MessageConnector: aiselection.MessageConnector(db, cfg.OrgID),
		Analytics:        storageanalytics.NewAdHocStore(db),
		MaxAgentSteps:    defaultSlackMaxAgentSteps,
	}, nil
}

// startOrgSlackBots reads all enabled Slack bot configs from the DB,
// resolves each org's AI connector, and creates the multi-org Slack bot.
// Each org supplies its own Slack bot + app-level tokens, so no server-level
// Slack env vars are required.
//
// The single *slackbot.Bot returned here is NOT scoped to one org - every
// org resolved from the DB is accumulated into orgCfgs and passed into one
// slackbot.New(&slackbot.Config{Orgs: orgCfgs}, ...) call, which internally
// fans them out across one socket runner per distinct Slack app token (see
// slackbot.New in internal/slackbot/bot.go). A single Bot value already
// serves however many orgs are configured; returning one *slackbot.Bot is
// not a "one org" limitation.
func startOrgSlackBots(db *sql.DB) (*slackbot.Bot, error) {
	configStorage := slackbot.NewStorage(db)
	configs, err := configStorage.GetAllEnabledConfigs(context.Background())
	if err != nil {
		return nil, fmt.Errorf("failed to query slack configs: %w", err)
	}
	if len(configs) == 0 {
		return nil, nil
	}

	var orgCfgs []slackbot.OrgConfig
	for _, cfg := range configs {
		orgCfg, err := buildOrgSlackConfig(db, cfg)
		if err != nil {
			log.Printf("Slack bot: %v — skipping", err)
			continue
		}
		orgCfgs = append(orgCfgs, *orgCfg)
	}

	if len(orgCfgs) == 0 {
		return nil, nil
	}

	bot, err := slackbot.New(&slackbot.Config{
		Orgs: orgCfgs,
	}, func(orgID int64, teamID string) error {
		return configStorage.UpdateTeamID(context.Background(), orgID, teamID)
	})
	if err != nil {
		return nil, err
	}

	return bot, nil
}

// syncSlackBotForOrg (re)connects the Slack bot for a single org immediately
// after its config is saved via PUT /orgs/:org_id/slack-config, so the
// integration works live without restarting the server. No-op in cloud mode,
// matching appContext's boot-time gate. If no Slack bot has been started on
// this process yet (e.g. no org had Slack configured at boot), this builds
// and starts the very first one; otherwise it hot-adds the org to the
// already-running bot via slackbot.Bot.AddOrg. Always removes any existing
// registration for this org first, so re-saving (edit) or switching to a
// different Slack app (different app token) never leaves a stale/duplicate
// connection behind.
func (s *Server) syncSlackBotForOrg(orgID int64) {
	if s.deploymentConfig.IsCloud {
		return
	}

	cfg, err := slackbot.NewStorage(s.db).GetSlackConfig(context.Background(), orgID)
	if err != nil {
		log.Printf("[SlackBot] Org %d: config not found after save, cannot sync live: %v", orgID, err)
		return
	}

	orgCfg, err := buildOrgSlackConfig(s.db, *cfg)
	if err != nil {
		log.Printf("[SlackBot] Org %d: cannot start bot live: %v", orgID, err)
		return
	}

	s.slackBotMu.Lock()
	defer s.slackBotMu.Unlock()

	if s.slackBot != nil {
		s.slackBot.RemoveOrg(orgID)
		if err := s.slackBot.AddOrg(*orgCfg); err != nil {
			log.Printf("[SlackBot] Org %d: failed to add live: %v", orgID, err)
		}
		return
	}

	// First-ever Slack config on this running server (s.slackBot == nil, per
	// the check above) - build and start a fresh Bot for just this org. This
	// does NOT drop any other org's connection: reaching this branch means
	// no bot was running at all, so there was no other org being served to
	// begin with. Every subsequent org's config lands in the s.slackBot
	// branch above instead, which hot-adds it to this same Bot via AddOrg -
	// so s.slackBot ends up holding every configured org, same as the
	// boot-time path in startOrgSlackBots.
	bot, err := slackbot.New(&slackbot.Config{Orgs: []slackbot.OrgConfig{*orgCfg}}, func(oid int64, teamID string) error {
		return slackbot.NewStorage(s.db).UpdateTeamID(context.Background(), oid, teamID)
	})
	if err != nil {
		log.Printf("[SlackBot] Org %d: failed to start bot live: %v", orgID, err)
		return
	}

	s.slackBot = bot

	// Defensive: cancel any previous Slack bot's context before overwriting
	// slackBotCancel, so a stale goroutine can never be leaked even if
	// slackBot is ever reset to nil and re-created (not possible today, but
	// this keeps it safe if that changes).
	if s.slackBotCancel != nil {
		s.slackBotCancel()
	}
	slackCtx, cancel := context.WithCancel(context.Background())
	s.slackBotCancel = cancel
	go func() {
		if err := bot.Start(slackCtx); err != nil {
			log.Printf("[SlackBot] bot exited: %v", err)
		}
	}()
	log.Printf("[SlackBot] Org %d: started Slack bot live, no restart needed", orgID)
}

// removeSlackBotForOrg unregisters an org from the running Slack bot right
// after DELETE /orgs/:org_id/slack-config, so disconnecting also takes
// effect immediately. No-op if no Slack bot is running.
func (s *Server) removeSlackBotForOrg(orgID int64) {
	s.slackBotMu.Lock()
	defer s.slackBotMu.Unlock()
	if s.slackBot != nil {
		s.slackBot.RemoveOrg(orgID)
	}
}

// syncTeamsBotForOrg (re)connects the Teams bot for a single org immediately
// after its config is saved via PUT /orgs/:org_id/teams-config, so - like
// Slack's syncSlackBotForOrg above - the integration works live without
// restarting the server. No-op in cloud mode, matching appContext's
// boot-time gate (server.go's Teams init above). Unlike Slack, the Teams bot
// holds no persistent per-org connection to open (it's pure webhook/HTTP,
// no Socket Mode equivalent), so AddOrg alone - no separate "start" call -
// is enough to make a newly-added org on an already-running bot immediately
// functional.
func (s *Server) syncTeamsBotForOrg(orgID int64) {
	if s.deploymentConfig.IsCloud {
		return
	}

	cfg, err := teamsbot.NewStorage(s.db).GetTeamsConfig(context.Background(), orgID)
	if err != nil {
		log.Printf("[TeamsBot] Org %d: config not found after save, cannot sync live: %v", orgID, err)
		return
	}

	botCfg, err := teamsbot.BuildOrgConfig(s.db, *cfg)
	if err != nil {
		log.Printf("[TeamsBot] Org %d: cannot start bot live: %v", orgID, err)
		return
	}

	s.teamsHandlerMu.Lock()
	defer s.teamsHandlerMu.Unlock()

	if s.teamsHandler != nil && s.teamsHandler.Bot != nil {
		s.teamsHandler.Bot.AddOrg(*botCfg)
		log.Printf("[TeamsBot] Org %d: added live, no restart needed", orgID)
		return
	}

	// First-ever Teams config on this running server - build and start a
	// fresh Handler, same shape as the boot-time path in appContext.
	bot := teamsbot.NewBot(context.Background(), []teamsbot.BotConfig{*botCfg}, teamsbot.BaseURL(s.db))
	handler := &teamsbot.Handler{Bot: bot}
	handler.Start()
	s.teamsHandler = handler
	log.Printf("[TeamsBot] Org %d: started Teams bot live, no restart needed", orgID)
}

// removeTeamsBotForOrg unregisters an org from the running Teams bot right
// after DELETE /orgs/:org_id/teams-config, so disconnecting also takes
// effect immediately. No-op if no Teams bot is running.
func (s *Server) removeTeamsBotForOrg(orgID int64) {
	s.teamsHandlerMu.Lock()
	defer s.teamsHandlerMu.Unlock()
	if s.teamsHandler != nil && s.teamsHandler.Bot != nil {
		s.teamsHandler.Bot.RemoveOrg(orgID)
	}
}

// startOrgDiscordBots reads all enabled Discord bot configs from the DB,
// resolves each org's AI connector, and creates the multi-org Discord bot.
func startOrgDiscordBots(db *sql.DB) (*discordbot.Bot, error) {
	configStorage := discordbot.NewStorage(db)
	configs, err := configStorage.GetAllEnabledConfigs(context.Background())
	if err != nil {
		return nil, fmt.Errorf("failed to query Discord configs: %w", err)
	}

	connectorStorage := aiconnectors.NewStorage(db)
	// Discord-specific overrides fall back to the shared MCP base URL resolver.
	mcpServerURL := os.Getenv("DISCORD_MCP_SERVER_URL")
	if mcpServerURL == "" {
		mcpServerURL = resolveMCPBaseURL(db)
	}
	stepStr := os.Getenv("DISCORD_MAX_AGENT_STEPS")
	maxSteps := 20
	if n, err := strconv.Atoi(stepStr); err == nil && n > 0 {
		maxSteps = n
	}
	analyticsEngine := storageanalytics.NewAdHocStore(db)

	var orgCfgs []discordbot.OrgConfig

	for _, cfg := range configs {
		connectors, err := connectorStorage.GetAllConnectors(context.Background(), cfg.OrgID)
		if err != nil {
			log.Printf("Discord bot: failed to query connectors for org %d: %v — skipping", cfg.OrgID, err)
			continue
		}
		if len(connectors) == 0 {
			log.Printf("Discord bot: no AI connectors configured in org %d — skipping", cfg.OrgID)
			continue
		}

		var connector *aiconnectors.Connector
		for _, record := range connectors {
			options, err := connectorStorage.ResolveConnectorOptions(context.Background(), record)
			if err != nil {
				log.Printf("org %d: connector %q (%s) has no usable model: %v — trying next", record.OrgID, record.ConnectorName, record.ProviderName, err)
				continue
			}
			c, err := aiconnectors.NewConnector(context.Background(), options)
			if err != nil {
				log.Printf("Discord bot org %d: connector %q (%s) failed to init: %v — trying next", cfg.OrgID, record.ConnectorName, record.ProviderName, err)
				continue
			}
			connector = c
			log.Printf("Discord bot org %d: using connector %q (%s, model=%s)", cfg.OrgID, record.ConnectorName, record.ProviderName, options.ModelConfig.Model)
			break
		}
		if connector == nil {
			log.Printf("Discord bot: all connectors for org %d failed to initialize — skipping", cfg.OrgID)
			continue
		}

		mcpHeaders := map[string]string{"X-API-Key": cfg.APIKey}

		orgName, orgNameErr := orgname.OrgNameByID(context.Background(), db, cfg.OrgID)
		if orgNameErr != nil {
			log.Printf("Discord bot: failed to resolve org name for org %d: %v", cfg.OrgID, orgNameErr)
		}

		orgCfgs = append(orgCfgs, discordbot.OrgConfig{
			OrgID:            cfg.OrgID,
			OrgName:          orgName,
			BotToken:         cfg.BotToken,
			MCPServerURL:     mcpServerURL,
			MCPHeaders:       mcpHeaders,
			Connector:        connector,
			MessageConnector: aiselection.MessageConnector(db, cfg.OrgID),
			Analytics:        analyticsEngine,
			MaxAgentSteps:    maxSteps,
		})
	}

	// Env-var-based public bot for cloud deployment.  When DISCORD_BOT_TOKEN
	// and DISCORD_BOT_API_KEY are set, a bot is started for the specified org
	// using the demo account's API key.  This sits alongside any database-
	// configured org bots.
	if envToken := os.Getenv("DISCORD_BOT_TOKEN"); envToken != "" {
		envAPIKey := os.Getenv("DISCORD_BOT_API_KEY")
		if envAPIKey == "" {
			log.Printf("Discord bot: DISCORD_BOT_TOKEN set but DISCORD_BOT_API_KEY missing — skipping env bot")
		} else {
			envOrgID := int64(0)
			invalidEnvOrgID := false
			if s := os.Getenv("DISCORD_BOT_ORG_ID"); s != "" {
				if parsed, err := strconv.ParseInt(s, 10, 64); err == nil {
					envOrgID = parsed
				} else {
					log.Printf("Discord bot: invalid DISCORD_BOT_ORG_ID %q — skipping env-var bot", s)
					invalidEnvOrgID = true
				}
			}

			if !invalidEnvOrgID {
				alreadyConfigured := false
				for _, existing := range orgCfgs {
					if existing.OrgID == envOrgID {
						alreadyConfigured = true
						break
					}
				}
				if alreadyConfigured {
					log.Printf("Discord bot: org %d already configured via database — skipping env-var bot", envOrgID)
				} else {
					connectors, err := connectorStorage.GetAllConnectors(context.Background(), envOrgID)
					if err != nil {
						log.Printf("Discord bot: failed to query connectors for env org %d: %v — skipping", envOrgID, err)
					} else if len(connectors) == 0 {
						log.Printf("Discord bot: no AI connectors configured in env org %d — skipping", envOrgID)
					} else {
						var connector *aiconnectors.Connector
						for _, record := range connectors {
							options, err := connectorStorage.ResolveConnectorOptions(context.Background(), record)
							if err != nil {
								log.Printf("org %d: connector %q (%s) has no usable model: %v — trying next", record.OrgID, record.ConnectorName, record.ProviderName, err)
								continue
							}
							c, err := aiconnectors.NewConnector(context.Background(), options)
							if err != nil {
								log.Printf("Discord bot env org %d: connector %q failed to init: %v — trying next", envOrgID, record.ConnectorName, err)
								continue
							}
							connector = c
							log.Printf("Discord bot env org %d: using connector %q (%s, model=%s)", envOrgID, record.ConnectorName, record.ProviderName, options.ModelConfig.Model)
							break
						}
						if connector == nil {
							log.Printf("Discord bot: all connectors for env org %d failed to initialize — skipping", envOrgID)
						} else {
							envOrgName, _ := orgname.OrgNameByID(context.Background(), db, envOrgID)
							if envOrgName == "" {
								log.Printf("Discord bot env org %d: resolved org name is empty", envOrgID)
							}
							orgCfgs = append(orgCfgs, discordbot.OrgConfig{
								OrgID:            envOrgID,
								OrgName:          envOrgName,
								BotToken:         envToken,
								MCPServerURL:     mcpServerURL,
								MCPHeaders:       map[string]string{"X-API-Key": envAPIKey},
								Connector:        connector,
								MessageConnector: aiselection.MessageConnector(db, envOrgID),
								Analytics:        analyticsEngine,
								MaxAgentSteps:    maxSteps,
							})
							log.Printf("Discord bot: env-var bot configured for org %d (%s)", envOrgID, envOrgName)
						}
					}
				}
			}
		}
	}

	if len(orgCfgs) == 0 {
		return nil, fmt.Errorf("no orgs could be configured for Discord bot")
	}

	return discordbot.New(orgCfgs, func(orgID int64, guildID string) error {
		return configStorage.UpdateGuildID(context.Background(), orgID, guildID)
	})
}

// SetOpenAPISpec sets the OpenAPI specification content for the integration guide endpoint
func (s *Server) SetOpenAPISpec(spec string) {
	s.openapiSpec = spec
}

func ensureRequiredBillingSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("billing schema preflight failed: missing db handle")
	}

	requiredTables := []string{
		"plan_catalog",
		"org_billing_state",
		"loc_usage_ledger",
	}

	missing := make([]string, 0)
	for _, table := range requiredTables {
		var regClass sql.NullString
		// table comes from the hardcoded requiredTables list above and is passed as a bind
		// parameter, not interpolated into the query string.
		if err := db.QueryRowContext(ctx, "SELECT to_regclass($1)", "public."+table).Scan(&regClass); err != nil { // nosemgrep: go.lang.security.audit.sqli.gosql-sqli.gosql-sqli
			return fmt.Errorf("billing schema preflight failed: check table %s: %w", table, err)
		}
		if !regClass.Valid || strings.TrimSpace(regClass.String) == "" {
			missing = append(missing, table)
		}
	}

	if len(missing) > 0 {
		return fmt.Errorf(
			"billing schema preflight failed: missing required table(s): %s. Run dbmate up against this DATABASE_URL before starting API",
			strings.Join(missing, ", "),
		)
	}

	requiredPlanCodes := []string{license.PlanFree30K.String(), license.PlanTeam32USD.String()}
	missingPlanCodes := make([]string, 0)
	for _, planCode := range requiredPlanCodes {
		var exists bool
		if err := db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM plan_catalog WHERE plan_code = $1)", planCode).Scan(&exists); err != nil {
			return fmt.Errorf("billing schema preflight failed: check required plan code %s: %w", planCode, err)
		}
		if !exists {
			missingPlanCodes = append(missingPlanCodes, planCode)
		}
	}
	if len(missingPlanCodes) > 0 {
		return fmt.Errorf(
			"billing schema preflight failed: missing required plan_catalog row(s): %s. Run dbmate up against this DATABASE_URL before starting API",
			strings.Join(missingPlanCodes, ", "),
		)
	}

	return nil
}

// validateConfiguration validates startup configuration and logs deployment mode
func (s *Server) validateConfiguration() error {
	log.Printf("[Config Validation] LIVEREVIEW_IS_CLOUD: %v", s.deploymentConfig.IsCloud)
	log.Printf("[Config Validation] LIVEREVIEW_REVERSE_PROXY: %v", s.deploymentConfig.ReverseProxy)
	log.Printf("[Config Validation] Deployment Mode: %s", s.deploymentConfig.Mode)

	if s.deploymentConfig.IsCloud {
		log.Printf("[Cloud Mode] Subscription enforcement: ENABLED")
		log.Printf("[Cloud Mode] License file validation: DISABLED")

		// Verify required cloud secrets
		if os.Getenv("CLOUD_JWT_SECRET") == "" {
			return fmt.Errorf("CLOUD_JWT_SECRET required in cloud mode")
		}
		log.Printf("[Cloud Mode] CLOUD_JWT_SECRET: configured ✓")
	} else {
		log.Printf("[Self-Hosted Mode] Subscription enforcement: DISABLED")
		log.Printf("[Self-Hosted Mode] License file validation: ENABLED")

		// Note: License validator accessibility check can be added here if needed
		// For now, we'll let it fail gracefully at runtime if unavailable
	}

	return nil
}

// DB exposes the underlying database handle (primarily for tests)
func (s *Server) DB() *sql.DB {
	return s.db
}

// BitbucketProviderV2 returns the initialized Bitbucket V2 provider
func (s *Server) BitbucketProviderV2() *bitbucketprovider.BitbucketV2Provider {
	return s.bitbucketProviderV2
}

// setupRoutes configures all API endpoints
func (s *Server) setupRoutes() {
	// Health check endpoint
	s.echo.GET("/health", func(c echo.Context) error {
		return c.JSON(http.StatusOK, map[string]string{
			"status": "healthy",
		})
	})

	// Version endpoint
	s.echo.GET("/api/version", s.getVersion)

	// API v1 group
	v1 := s.echo.Group("/api/v1")

	// Public routes (no authentication required)
	public := v1.Group("")

	// Authentication endpoints (public)
	public.POST("/auth/login", s.authHandlers.Login, cloudRateLimit(0.5, 10))
	public.POST("/auth/refresh", s.authHandlers.RefreshToken)
	public.GET("/auth/setup-status", s.authHandlers.CheckSetupStatus)
	public.POST("/auth/setup", s.authHandlers.SetupAdmin)
	public.POST("/auth/onboard", s.Onboard, cloudRateLimit(0.5, 10))

	// Enterprise SSO (OIDC/SAML) login + discovery - see docs/sso.md.
	// Public by necessity (this IS the login mechanism); org-scoping is
	// enforced inside the handlers via the signed state token / SP config,
	// never from a client-supplied header.
	public.GET("/auth/sso/providers", s.authHandlers.SSOProviders)
	public.GET("/auth/sso/oidc/:org_id/login", s.authHandlers.SSOOIDCLogin)
	public.GET("/auth/sso/oidc/callback", s.authHandlers.SSOOIDCCallback)
	public.POST("/auth/sso/oidc/:org_id/backchannel-logout", s.authHandlers.SSOOIDCBackChannelLogout)
	public.GET("/auth/sso/saml/:org_id/metadata", s.authHandlers.SSOSAMLMetadata)
	public.GET("/auth/sso/saml/:org_id/login", s.authHandlers.SSOSAMLLogin)
	public.POST("/auth/sso/saml/:org_id/acs", s.authHandlers.SSOSAMLACS)

	// SCIM 2.0 (Okta/Azure AD/Google Workspace user lifecycle sync) - see
	// docs/sso.md. Public route group by necessity (SCIM clients authenticate
	// via their own org-scoped bearer token, not a LiveReview session);
	// org-scoping comes from that token alone, enforced inside
	// requireSCIMBearerAuth, never from a client-supplied id.
	scimGroup := public.Group("/scim/v2")
	scimGroup.Use(s.requireSCIMBearerAuth)
	scimGroup.GET("/Users", s.SCIMListUsers)
	scimGroup.POST("/Users", s.SCIMCreateUser)
	scimGroup.GET("/Users/:id", s.SCIMGetUser)
	scimGroup.PATCH("/Users/:id", s.SCIMPatchUser)

	// Diff review endpoints. Accepts either an X-API-Key (the git-lrc CLI's
	// auth) or a Bearer session token (the web UI's review-details diff
	// viewer, which reads this same data via GET /:review_id) — mirrors the
	// reviewsGroup chain below so both callers resolve org_id/user_role the
	// same way. RequireAuthOrAPIKey's API-key branch already sets
	// X-Org-Context + user_id itself, so this is backward-compatible with
	// existing CLI callers.
	authMiddleware := auth.NewAuthMiddleware(s.tokenService, s.db)
	diffReviewGroup := v1.Group("/diff-review")
	diffReviewGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	diffReviewGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	diffReviewGroup.Use(authMiddleware.ValidateOrgAccess())
	diffReviewGroup.Use(authMiddleware.BuildPermissionContext())
	diffReviewGroup.Use(apimiddleware.BuildOrgBillingPlanContext(s.db, s.licenseService()))
	diffReviewGroup.Use(apimiddleware.BuildPlanContext())
	diffReviewGroup.POST("", s.DiffReview)
	diffReviewGroup.GET("/:review_id", s.GetDiffReviewStatus)
	// Generic artifact sync channel (see AGENTS.md "Porting from git-lrc") —
	// fire-and-forget uploads of locally-computed, per-review data such as
	// git-lrc's blast-radius report.
	diffReviewGroup.POST("/:review_id/artifacts/:artifact_type", s.PutDiffReviewArtifact)
	diffReviewGroup.GET("/:review_id/artifacts/:artifact_type", s.GetDiffReviewArtifact)
	// Cross-repo route matching for a locally-scored CLI review. Read-only,
	// but POST because it carries the touched symbols' outbound call table;
	// the handler records the query explicitly so the audit row is semantic.
	s.audited(diffReviewGroup, echo.POST, "/:review_id/cross-repo/matches", auditlog.Spec{
		Action:          auditlog.ActionRepositoryCrossRepoQuery,
		Category:        auditlog.CategoryRepository,
		ResourceType:    "review",
		ResourceIDParam: "review_id",
		Severity:        auditlog.SeverityInfo,
	}, s.CrossRepoMatches)
	// Offline-first sync target for git-lrc's post-commit queue (see
	// AGENTS.md "Porting from git-lrc"): records which commit a staged
	// review ended up in, once that commit actually happens.
	diffReviewGroup.POST("/:review_id/commit", s.AttachDiffReviewCommit)

	// Review events endpoints (alternative API key-based access for CLI)
	diffReviewEventsHandler := NewReviewEventsHandler(s.db)
	diffReviewGroup.GET("/:id/events", diffReviewEventsHandler.GetReviewEvents)
	diffReviewGroup.GET("/:id/events/:type", diffReviewEventsHandler.GetReviewEventsByType)
	diffReviewGroup.GET("/:id/summary", diffReviewEventsHandler.GetReviewSummary)

	// Onboarding endpoints
	// CLI usage tracking (protected by API key)
	diffReviewGroup.POST("/cli-used", s.TrackCLIUsage)

	// Review coverage lookup (CI/CD gate support): given a list of commit
	// SHAs/ranges, report every backend-stored review that covers them.
	// Same auth pattern as diffReviewGroup (API key or session Bearer token).
	reviewCoverageGroup := v1.Group("/review-coverage")
	reviewCoverageGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	reviewCoverageGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	reviewCoverageGroup.Use(authMiddleware.ValidateOrgAccess())
	reviewCoverageGroup.Use(authMiddleware.BuildPermissionContext())
	reviewCoverageGroup.POST("", s.ReviewCoverage)

	// Feedback endpoints — protected by API key (proxied through git-lrc local server)
	feedbackHandler := NewFeedbackHandler(s.db)
	// Same auth pattern as diffReviewGroup above: accepts either the git-lrc
	// CLI's X-API-Key or the web UI's Bearer session token, so the
	// review-details page can submit PR-level/comment vote feedback too.
	feedbackGroup := v1.Group("/feedback")
	feedbackGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	feedbackGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	feedbackGroup.Use(authMiddleware.ValidateOrgAccess())
	feedbackGroup.Use(authMiddleware.BuildPermissionContext())
	feedbackGroup.POST("", feedbackHandler.SubmitFeedback)
	feedbackGroup.GET("/impact-stats", feedbackHandler.ImpactStats)
	feedbackGroup.PATCH("/:id/retract", feedbackHandler.RetractFeedback)

	// Clear onboarding API key (protected by auth)

	// System info endpoints (public)
	public.GET("/system/info", s.getSystemInfo)
	public.GET("/ui-config", s.getUIConfig)
	public.GET("/mcp-api-integration-guide", s.APIIntegrationHelper)

	// Cloud user ensure endpoint (now public; handler performs CLOUD_JWT_SECRET validation)
	public.POST("/auth/ensure-cloud-user", s.authHandlers.EnsureCloudUser, cloudRateLimit(1, 20))

	// GitHub App sign-in/install ("Continue with GitHub"); only registered when the App is configured.
	if s.githubApp != nil {
		s.registerGitHubAppRoutes(public, v1, authMiddleware)
	}

	// Teams bot messages endpoint (public — Bot Framework sends activities here)
	s.echo.POST("/api/messages", func(c echo.Context) error {
		if s.teamsHandler == nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "Teams bot not initialized"})
		}
		return s.teamsHandler.HandleMessage(c)
	})
	fmt.Println("Teams bot messages endpoint registered")

	// Serve chart images for Teams bot. Must live under /api/ - that's the
	// only path prefix self-hosted reverse-proxy configs (nginx/Caddy/Apache,
	// see lrops.sh and config/*-ssl.conf.example) forward to this Go backend;
	// anything outside /api/ falls through to the frontend's catch-all and
	// gets served the SPA's index.html instead, which is exactly what broke
	// Teams chart images in production (confirmed live: GET /charts/:id
	// returned the frontend's HTML shell, content-type text/html, not the
	// PNG) before this route was moved here.
	s.echo.GET("/api/charts/:id", func(c echo.Context) error {
		if s.teamsHandler == nil {
			return c.NoContent(http.StatusInternalServerError)
		}
		return s.teamsHandler.ServeChartPNG(c)
	})

	// Protected routes (require authentication - supports both Bearer tokens and API keys)
	protected := v1.Group("")
	protected.Use(RequireAuthOrAPIKey(s.tokenService, s.db))

	// Apply subscription enforcement middleware (cloud mode only)
	selfHostedLicenseMiddleware := apimiddleware.EnforceSelfHostedLicense(s.db, s.licenseService())
	protected.Use(authMiddleware.EnforceSubscriptionLimits())

	// User management endpoints
	protected.GET("/auth/me", s.authHandlers.Me)
	protected.POST("/auth/logout", s.authHandlers.Logout)
	protected.POST("/auth/change-password", s.authHandlers.ChangePassword)
	protected.POST("/enterprise-enquiry", s.authHandlers.EnterpriseEnquiry)

	// Clear onboarding API key
	protected.POST("/onboarding/clear-api-key", s.ClearOnboardingAPIKey)

	// Self-service profile endpoints
	protected.GET("/users/profile", s.profileHandlers.GetProfile)
	protected.PUT("/users/profile", s.profileHandlers.UpdateProfile)
	protected.PUT("/users/default-org", s.orgHandlers.SetDefaultOrganization)
	protected.PUT("/users/time-zone", s.profileHandlers.UpdateTimeZone)

	// Browser push notifications for review progress (first finding /
	// completion) and the preferences that gate them. Session-only — a
	// separate group using RequireAuth() rather than `protected`
	// (RequireAuthOrAPIKey): a push subscription is tied to one specific
	// browser's real endpoint, not something an API key/automation should
	// be creating or reading on a user's behalf.
	pushHandlers := NewPushHandlers(s.db)
	pushGroup := v1.Group("/push")
	pushGroup.Use(authMiddleware.RequireAuth())
	pushGroup.GET("/vapid-public-key", pushHandlers.GetVAPIDPublicKey)
	s.audited(pushGroup, echo.POST, "/subscriptions", auditlog.Spec{
		Action:   auditlog.ActionPushSubscriptionCreate,
		Category: auditlog.CategoryUser,
	}, pushHandlers.CreateSubscription)
	s.audited(pushGroup, echo.DELETE, "/subscriptions", auditlog.Spec{
		Action:   auditlog.ActionPushSubscriptionDelete,
		Category: auditlog.CategoryUser,
	}, pushHandlers.DeleteSubscription)

	notificationPrefsGroup := v1.Group("/users/me/notification-preferences")
	notificationPrefsGroup.Use(authMiddleware.RequireAuth())
	notificationPrefsGroup.GET("", pushHandlers.GetNotificationPreferences)
	s.audited(notificationPrefsGroup, echo.PUT, "", auditlog.Spec{
		Action:   auditlog.ActionNotificationPreferencesUpdate,
		Category: auditlog.CategoryUser,
	}, pushHandlers.UpdateNotificationPreferences)
	protected.PUT("/users/password", s.profileHandlers.ChangePassword)

	// Development mode test endpoints (only enabled when DEV_MODE=true)
	if s.devMode {
		// TEST ENDPOINTS FOR MANUAL MIDDLEWARE TESTING
		// Public test endpoint (no auth required)
		public.GET("/test/public", s.testHandlers.PublicTest)

		// Protected test endpoints (require auth)
		protected.GET("/test/protected", s.testHandlers.ProtectedTest)
		protected.GET("/test/token-info", s.testHandlers.TokenInfoTest)
	}

	// Organization-scoped user management routes
	// Note: authMiddleware already created above

	// Org routes group - requires org context and permissions
	orgGroup := v1.Group("/orgs/:org_id")
	orgGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	orgGroup.Use(authMiddleware.BuildOrgContext())
	orgGroup.Use(authMiddleware.ValidateOrgAccess())
	orgGroup.Use(authMiddleware.BuildPermissionContext())

	// User management in organization
	orgGroup.GET("/users", s.orgHandlers.GetOrganizationMembers)
	orgGroup.GET("/users/check", s.userHandlers.CheckUser)
	orgGroup.POST("/users/bulk-check", s.userHandlers.BulkCheckUsers)
	s.audited(orgGroup, echo.POST, "/users/bulk-invite", auditlog.Spec{Action: auditlog.ActionUserBulkInvite, Category: auditlog.CategoryUser, ResourceType: "user"}, s.userHandlers.BulkInviteUsers)
	s.audited(orgGroup, echo.POST, "/users", auditlog.Spec{Action: auditlog.ActionUserCreate, Category: auditlog.CategoryUser, ResourceType: "user", Sensitive: true}, s.userHandlers.CreateUser)
	orgGroup.GET("/users/:user_id", s.userHandlers.GetUser)
	s.audited(orgGroup, echo.PUT, "/users/:user_id", auditlog.Spec{Action: auditlog.ActionUserUpdate, Category: auditlog.CategoryUser, ResourceType: "user", ResourceIDParam: "user_id", Sensitive: true}, s.userHandlers.UpdateUser)
	s.audited(orgGroup, echo.DELETE, "/users/:user_id", auditlog.Spec{Action: auditlog.ActionUserDeactivate, Category: auditlog.CategoryUser, ResourceType: "user", ResourceIDParam: "user_id", Sensitive: true}, s.userHandlers.DeactivateUser)
	s.audited(orgGroup, echo.POST, "/users/:user_id/reactivate", auditlog.Spec{Action: auditlog.ActionUserReactivate, Category: auditlog.CategoryUser, ResourceType: "user", ResourceIDParam: "user_id", Sensitive: true}, s.userHandlers.ReactivateUser)
	s.audited(orgGroup, echo.PUT, "/users/:user_id/role", auditlog.Spec{Action: auditlog.ActionUserRoleChange, Category: auditlog.CategoryUser, ResourceType: "user", ResourceIDParam: "user_id", Sensitive: true}, s.userHandlers.ChangeUserRole)
	s.audited(orgGroup, echo.POST, "/users/:user_id/force-password-reset", auditlog.Spec{Action: auditlog.ActionPasswordForceReset, Category: auditlog.CategoryUser, ResourceType: "user", ResourceIDParam: "user_id", Sensitive: true}, s.userHandlers.ForcePasswordReset)
	orgGroup.GET("/users/:user_id/audit-log", s.userHandlers.GetUserAuditLog)
	orgGroup.POST("/review-outcomes", s.orgReviewOutcome)
	orgGroup.GET("/review-outcomes", s.listReviewOutcomes)
	orgGroup.GET("/users/:user_id/identities", s.listUserIdentities)
	orgGroup.POST("/users/:user_id/identities", s.addUserIdentity)
	orgGroup.DELETE("/users/:user_id/identities/:id", s.removeUserIdentity)
	orgGroup.GET("/identities", s.listOrgIdentities)

	// Enterprise SSO (OIDC/SAML) configuration - see docs/sso.md.
	// Session-only, owner/super-admin-only, self-hosted-enterprise-only
	// (all enforced inside requireSSOAccess, since the gate also depends on
	// the org's license plan, not just role/API-key checks s.audited can
	// express declaratively).
	orgGroup.GET("/sso-config", s.ListSSOConfigs)
	s.audited(orgGroup, echo.PUT, "/sso-config/:provider_type", auditlog.Spec{Action: auditlog.ActionSettingsSSOUpdate, Category: auditlog.CategorySettings, ResourceType: "org_sso_config", ResourceIDParam: "provider_type", Sensitive: true}, s.UpsertSSOConfig)
	s.audited(orgGroup, echo.DELETE, "/sso-config/:provider_type", auditlog.Spec{Action: auditlog.ActionSettingsSSODelete, Category: auditlog.CategorySettings, ResourceType: "org_sso_config", ResourceIDParam: "provider_type", Sensitive: true}, s.DeleteSSOConfig)
	orgGroup.POST("/sso-config/:provider_type/test", s.TestSSOConfig)
	orgGroup.GET("/scim-token", s.GetSCIMToken)
	s.audited(orgGroup, echo.POST, "/scim-token", auditlog.Spec{Action: auditlog.ActionSCIMTokenCreate, Category: auditlog.CategoryAuth, ResourceType: "scim_token", Sensitive: true}, s.CreateSCIMToken)
	s.audited(orgGroup, echo.DELETE, "/scim-token", auditlog.Spec{Action: auditlog.ActionSCIMTokenRevoke, Category: auditlog.CategoryAuth, ResourceType: "scim_token", Sensitive: true}, s.RevokeSCIMToken)

	// Super admin routes - Production
	adminGroup := v1.Group("/admin")
	adminGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	adminGroup.Use(authMiddleware.RequireSuperAdmin())

	// Super admin user management endpoints
	adminGroup.GET("/users", s.userHandlers.ListAllUsers)
	s.audited(adminGroup, echo.POST, "/orgs/:org_id/users", auditlog.Spec{Action: auditlog.ActionAdminUserCreate, Category: auditlog.CategoryAdmin, ResourceType: "user", Sensitive: true}, s.userHandlers.CreateUserInAnyOrg)
	s.audited(adminGroup, echo.PUT, "/users/:user_id/org", auditlog.Spec{Action: auditlog.ActionAdminUserTransfer, Category: auditlog.CategoryAdmin, ResourceType: "user", ResourceIDParam: "user_id", Sensitive: true}, s.userHandlers.TransferUserToOrg)
	adminGroup.GET("/analytics/users", s.userHandlers.GetUserAnalytics)

	// Managed AI ("LiveReview AI Model") provider/model/key per tier - super admin only, writes session-only
	adminGroup.GET("/managed-ai", s.ListManagedAIConfigs)
	adminGroup.POST("/managed-ai", s.CreateManagedAIConfig)
	adminGroup.POST("/managed-ai/test", s.TestManagedAIConfig)
	adminGroup.PUT("/managed-ai/:id", s.UpdateManagedAIConfig)
	adminGroup.POST("/managed-ai/:id/activate", s.ActivateManagedAIConfig)

	// Cross-org audit reads and the retention policy. Session-only: the
	// auditReadScope helper rejects API keys for admin view.
	adminGroup.GET("/audit-events", s.AdminListAuditEvents)
	adminGroup.GET("/audit-events/export", s.AdminExportAuditEvents)
	adminGroup.GET("/audit-events/integrity", s.AdminAuditIntegrity)
	adminGroup.GET("/audit-settings", s.GetAuditSettings)
	adminGroup.PUT("/audit-settings", s.UpdateAuditSettings)
	s.audited(adminGroup, echo.POST, "/audit-maintenance/run", auditlog.Spec{
		Action: auditlog.ActionSystemAuditMaintenance, Category: auditlog.CategorySystem,
		ResourceType: "audit", Sensitive: true,
	}, s.RunAuditMaintenance)

	// Super admin tools catalog endpoint (read-only; tool definitions are managed via lr-tools)
	adminGroup.GET("/tools", s.ListAvailableTools)

	// Instance-wide config (SMTP, blob storage, production URL): self-hosted org
	// owners may also manage it, but in cloud mode this config is shared across
	// every tenant, so it stays super-admin-only there.
	requireSuperAdminOrOwnerUnlessCloud := func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if s.deploymentConfig.IsCloud {
				return authMiddleware.RequireSuperAdmin()(next)(c)
			}
			return authMiddleware.RequireSuperAdminOrOwner()(next)(c)
		}
	}

	adminOrOwnerGroup := v1.Group("/admin")
	adminOrOwnerGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	adminOrOwnerGroup.Use(requireSuperAdminOrOwnerUnlessCloud)

	adminOrOwnerGroup.GET("/settings/smtp", s.GetSMTPSettings)
	adminOrOwnerGroup.PUT("/settings/smtp", s.UpdateSMTPSettings)
	adminOrOwnerGroup.POST("/settings/smtp/test", s.TestSMTPSettings)

	adminOrOwnerGroup.GET("/settings/storage", s.GetStorageSettings)
	adminOrOwnerGroup.PUT("/settings/storage", s.UpdateStorageSettings)
	adminOrOwnerGroup.POST("/settings/storage/test", s.TestStorageSettings)
	adminOrOwnerGroup.GET("/settings/blast-radius-cache", s.GetBlastRadiusCacheSettings)
	adminOrOwnerGroup.PUT("/settings/blast-radius-cache", s.UpdateBlastRadiusCacheSettings)
	adminOrOwnerGroup.POST("/settings/blast-radius-cache/clear", s.ClearBlastRadiusCache)

	adminOrOwnerGroup.GET("/settings/ai-review-performance", s.GetAIReviewPerformanceSettings)
	adminOrOwnerGroup.PUT("/settings/ai-review-performance", s.UpdateAIReviewPerformanceSettings)

	// Log compaction settings endpoints (same instance-owner access as production-url and storage)
	adminOrOwnerGroup.GET("/settings/security-standards", s.GetInstanceSecurityStandardsDefault)
	s.audited(adminOrOwnerGroup, echo.PUT, "/settings/security-standards", auditlog.Spec{
		Action:       auditlog.ActionSettingsSecurityStandards,
		Category:     auditlog.CategorySettings,
		ResourceType: "setting",
		Severity:     auditlog.SeverityWarning,
		Sensitive:    true,
	}, s.PutInstanceSecurityStandardsDefault)
	adminOrOwnerGroup.GET("/settings/compaction", s.GetCompactionSettings)
	adminOrOwnerGroup.PUT("/settings/compaction", s.UpdateCompactionSettings)
	adminOrOwnerGroup.POST("/settings/compaction/run", s.RunCompactionNow)

	// Preloaded_changes archival settings endpoints (same instance-owner access as production-url and storage)
	adminOrOwnerGroup.GET("/settings/preloaded-changes-archival", s.GetPreloadedChangesArchivalSettings)
	adminOrOwnerGroup.PUT("/settings/preloaded-changes-archival", s.UpdatePreloadedChangesArchivalSettings)
	adminOrOwnerGroup.POST("/settings/preloaded-changes-archival/run", s.RunPreloadedChangesArchivalNow)

	// Backwards compatibility aliases for older UI / API clients
	adminOrOwnerGroup.GET("/settings/diff-archival", s.GetPreloadedChangesArchivalSettings)
	adminOrOwnerGroup.PUT("/settings/diff-archival", s.UpdatePreloadedChangesArchivalSettings)
	adminOrOwnerGroup.POST("/settings/diff-archival/run", s.RunPreloadedChangesArchivalNow)

	// Organization management endpoints
	// User organization access (get their orgs) - needs permission context to detect super admin
	protectedOrgsGroup := protected.Group("")
	protectedOrgsGroup.Use(authMiddleware.BuildGlobalPermissionContext())
	protectedOrgsGroup.GET("/organizations", s.orgHandlers.GetUserOrganizations)
	protected.GET("/organizations/:org_id", s.orgHandlers.GetOrganization)

	// Organization management within org context
	orgGroup.GET("/members", s.orgHandlers.GetOrganizationMembers)
	s.audited(orgGroup, echo.PUT, "/members/:user_id/role", auditlog.Spec{Action: auditlog.ActionOrgRoleChange, Category: auditlog.CategoryOrg, ResourceType: "member", ResourceIDParam: "user_id", Sensitive: true}, s.orgHandlers.ChangeUserRole)
	orgGroup.GET("/analytics", s.orgHandlers.GetOrganizationAnalytics)
	orgGroup.PUT("", s.orgHandlers.UpdateOrganization) // Update org details (owners only)

	// Slack bot configuration within org context (self-hosted only)
	if !s.deploymentConfig.IsCloud {
		slackConfigHandler := NewSlackConfigHandler(s.db, s.syncSlackBotForOrg, s.removeSlackBotForOrg)
		orgGroup.GET("/slack-config", slackConfigHandler.GetSlackConfig)
		orgGroup.PUT("/slack-config", slackConfigHandler.PutSlackConfig)
		orgGroup.DELETE("/slack-config", slackConfigHandler.DeleteSlackConfig)
	}

	// Sentry production-signals integration within org context.
	{
		sentryConfigHandler := NewSentryConfigHandler(s.db, s.jobQueue)
		orgGroup.GET("/sentry-config", sentryConfigHandler.GetSentryConfig)
		orgGroup.PUT("/sentry-config", sentryConfigHandler.PutSentryConfig)
		orgGroup.POST("/sentry-config/test", sentryConfigHandler.TestSentryConnection)
		orgGroup.DELETE("/sentry-config", sentryConfigHandler.DeleteSentryConfig)
		orgGroup.PUT("/sentry-config/project-links/:repository_id", sentryConfigHandler.PutProjectLink)
		orgGroup.DELETE("/sentry-config/project-links/:repository_id", sentryConfigHandler.DeleteProjectLink)
		orgGroup.POST("/sentry-config/project-links/:repository_id/backfill", sentryConfigHandler.TriggerBackfill)
		orgGroup.GET("/sentry-config/project-links/:repository_id/signals", sentryConfigHandler.ListSignals)
		orgGroup.GET("/sentry-signals/report", sentryConfigHandler.GetSentrySignalsReport)
	}

	// New Relic production-signals integration within org context.
	{
		newrelicConfigHandler := NewNewRelicConfigHandler(s.db, s.jobQueue)
		orgGroup.GET("/newrelic-config", newrelicConfigHandler.GetNewRelicConfig)
		orgGroup.PUT("/newrelic-config", newrelicConfigHandler.PutNewRelicConfig)
		orgGroup.POST("/newrelic-config/test", newrelicConfigHandler.TestNewRelicConnection)
		orgGroup.POST("/newrelic-config/sync", newrelicConfigHandler.SyncNow)
		orgGroup.DELETE("/newrelic-config", newrelicConfigHandler.DeleteNewRelicConfig)
		orgGroup.GET("/newrelic-config/entity-links", newrelicConfigHandler.ListAllEntityLinks)
		orgGroup.GET("/newrelic-config/entity-links/:repository_id", newrelicConfigHandler.ListEntityLinks)
		orgGroup.PUT("/newrelic-config/entity-links/:repository_id", newrelicConfigHandler.PutEntityLink)
		orgGroup.DELETE("/newrelic-config/entity-links/:repository_id/:entity_guid", newrelicConfigHandler.DeleteEntityLink)
		orgGroup.POST("/newrelic-config/entity-links/:repository_id/:entity_guid/backfill", newrelicConfigHandler.TriggerBackfill)
		orgGroup.GET("/newrelic-config/entity-links/:repository_id/signals", newrelicConfigHandler.ListSignals)
		orgGroup.GET("/newrelic-signals/report", newrelicConfigHandler.GetNewRelicSignalsReport)
	}

	// Datadog production-signals integration within org context.
	{
		datadogConfigHandler := NewDatadogConfigHandler(s.db, s.jobQueue)
		orgGroup.GET("/datadog-config", datadogConfigHandler.GetDatadogConfig)
		orgGroup.PUT("/datadog-config", datadogConfigHandler.PutDatadogConfig)
		orgGroup.POST("/datadog-config/test", datadogConfigHandler.TestDatadogConnection)
		orgGroup.POST("/datadog-config/sync", datadogConfigHandler.SyncNow)
		orgGroup.DELETE("/datadog-config", datadogConfigHandler.DeleteDatadogConfig)
		orgGroup.GET("/datadog-config/service-links", datadogConfigHandler.ListAllServiceLinks)
		orgGroup.GET("/datadog-config/service-links/:repository_id", datadogConfigHandler.ListServiceLinks)
		orgGroup.PUT("/datadog-config/service-links/:repository_id", datadogConfigHandler.PutServiceLink)
		orgGroup.DELETE("/datadog-config/service-links/:repository_id/:service_name/:environment", datadogConfigHandler.DeleteServiceLink)
		orgGroup.POST("/datadog-config/service-links/:repository_id/:service_name/:environment/backfill", datadogConfigHandler.TriggerBackfill)
		orgGroup.GET("/datadog-config/service-links/:repository_id/signals", datadogConfigHandler.ListSignals)
		orgGroup.GET("/datadog-signals/report", datadogConfigHandler.GetDatadogSignalsReport)
	}

	// Teams bot configuration within org context (self-hosted only)
	if !s.deploymentConfig.IsCloud {
		teamsConfigHandler := NewTeamsConfigHandler(s.db, s.syncTeamsBotForOrg, s.removeTeamsBotForOrg)
		orgGroup.GET("/teams-config", teamsConfigHandler.GetTeamsConfig)
		orgGroup.PUT("/teams-config", teamsConfigHandler.UpdateTeamsConfig)
		orgGroup.DELETE("/teams-config", teamsConfigHandler.DeleteTeamsConfig)
		orgGroup.GET("/teams-config/app-package", teamsConfigHandler.DownloadAppPackage)
		orgGroup.POST("/teams-config/validate", teamsConfigHandler.ValidateTeamsConfig)
	}

	// Discord bot configuration within org context (self-hosted only)
	if !s.deploymentConfig.IsCloud {
		discordConfigHandler := NewDiscordConfigHandler(s.db)
		orgGroup.GET("/discord-config", discordConfigHandler.GetDiscordConfig)
		orgGroup.PUT("/discord-config", discordConfigHandler.UpdateDiscordConfig)
		orgGroup.DELETE("/discord-config", discordConfigHandler.DeleteDiscordConfig)
	}

	// API key management within org context
	s.audited(orgGroup, echo.POST, "/api-keys", auditlog.Spec{Action: auditlog.ActionAPIKeyCreate, Category: auditlog.CategoryAPIKey, ResourceType: "api_key", Sensitive: true}, s.CreateAPIKeyHandler)
	orgGroup.GET("/api-keys", s.ListAPIKeysHandler)
	s.audited(orgGroup, echo.POST, "/api-keys/:id/revoke", auditlog.Spec{Action: auditlog.ActionAPIKeyRevoke, Category: auditlog.CategoryAPIKey, ResourceType: "api_key", ResourceIDParam: "id", Sensitive: true}, s.RevokeAPIKeyHandler)
	s.audited(orgGroup, echo.DELETE, "/api-keys/:id", auditlog.Spec{Action: auditlog.ActionAPIKeyDelete, Category: auditlog.CategoryAPIKey, ResourceType: "api_key", ResourceIDParam: "id", Sensitive: true}, s.DeleteAPIKeyHandler)

	// Audit log reads. Static paths are registered before /:id so Echo's
	// router resolves them correctly. Each handler emits its own sensitive-
	// read audit event; the middleware intentionally does not duplicate it.
	orgGroup.GET("/audit-events", s.GetAuditEvents)
	orgGroup.GET("/audit-events/meta", s.GetAuditMeta)
	orgGroup.GET("/audit-events/facets", s.GetAuditFacets)
	orgGroup.GET("/audit-events/ai-usage", s.GetAuditAIUsage)
	orgGroup.GET("/audit-events/export", s.ExportAuditEvents)
	orgGroup.GET("/audit-events/archive", s.DownloadAuditArchive)
	orgGroup.GET("/audit-events/:id", s.GetAuditEvent)

	// Third-party tools endpoints within org context
	orgGroup.GET("/tools", s.ListOrgTools)
	orgGroup.PUT("/tools/:tool_id", s.UpdateOrgTool)

	// PR comment withholding policy (org owner / super admin)
	orgGroup.GET("/pr-comments-policy", s.GetOrgPRCommentsPolicy)
	s.audited(orgGroup, echo.PUT, "/pr-comments-policy", auditlog.Spec{
		Action:       auditlog.ActionSettingsPRComments,
		Category:     auditlog.CategorySettings,
		ResourceType: "setting",
		Severity:     auditlog.SeverityWarning,
		Sensitive:    true,
	}, s.UpdateOrgPRCommentsPolicy)

	// Organization creation - available to all authenticated users
	protectedOrgsGroup.POST("/organizations", s.orgHandlers.CreateOrganization)

	// Super admin organization management
	adminGroup.DELETE("/organizations/:org_id", s.orgHandlers.DeactivateOrganization)

	// Learnings endpoints (organization-scoped, MVP)
	learningsHandler := NewLearningsHandler(s.db)
	learningsGroup := v1.Group("/learnings")
	learningsGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	learningsGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	learningsGroup.Use(authMiddleware.ValidateOrgAccess())
	learningsGroup.Use(authMiddleware.BuildPermissionContext())
	learningsGroup.GET("", learningsHandler.List)
	learningsGroup.GET("/:id", learningsHandler.Get)
	learningsGroup.POST("", learningsHandler.Upsert)
	learningsGroup.PUT("/:id", learningsHandler.Update)
	learningsGroup.DELETE("/:id", learningsHandler.Delete)
	learningsGroup.POST("/apply-action-from-reply", learningsHandler.ApplyActionFromReply)

	// CI/CD gate rulesets (organization-scoped): a saved jq expression run
	// against a canonical per-review findings document. See
	// internal/api/ci_rulesets_handler.go for the evaluate/preview contract.
	ciRulesetsHandler := NewCIRulesetsHandler(s.db)
	ciRulesetsGroup := v1.Group("/ci-rulesets")
	ciRulesetsGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	ciRulesetsGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	ciRulesetsGroup.Use(authMiddleware.ValidateOrgAccess())
	ciRulesetsGroup.Use(authMiddleware.BuildPermissionContext())
	ciRulesetsGroup.GET("", ciRulesetsHandler.List)
	ciRulesetsGroup.POST("", ciRulesetsHandler.Create)
	ciRulesetsGroup.GET("/sample-document", ciRulesetsHandler.SampleDocument)
	ciRulesetsGroup.GET("/taxonomy", ciRulesetsHandler.Taxonomy)
	ciRulesetsGroup.POST("/preview", ciRulesetsHandler.Preview)
	ciRulesetsGroup.GET("/:id", ciRulesetsHandler.Get)
	ciRulesetsGroup.PUT("/:id", ciRulesetsHandler.Update)
	ciRulesetsGroup.DELETE("/:id", ciRulesetsHandler.Delete)
	ciRulesetsGroup.GET("/:id/evaluate", ciRulesetsHandler.Evaluate)

	// Auto-approve policy (organization-scoped) — the risk-based policy engine
	// (docs/risk-policy-engine.md). Reuses ci_rulesets as blocking gates.
	autoApprovePoliciesHandler := NewAutoApprovePoliciesHandler(s.db)
	autoApproveGroup := v1.Group("/auto-approve-policies")
	autoApproveGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	autoApproveGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	autoApproveGroup.Use(authMiddleware.ValidateOrgAccess())
	autoApproveGroup.Use(authMiddleware.BuildPermissionContext())
	autoApproveGroup.GET("", autoApprovePoliciesHandler.List)
	autoApproveGroup.POST("", autoApprovePoliciesHandler.Create)
	autoApproveGroup.GET("/resolved", autoApprovePoliciesHandler.Resolved)
	autoApproveGroup.POST("/simulate", autoApprovePoliciesHandler.Simulate)
	autoApproveGroup.GET("/:id", autoApprovePoliciesHandler.Get)
	autoApproveGroup.PUT("/:id", autoApprovePoliciesHandler.Update)
	autoApproveGroup.DELETE("/:id", autoApprovePoliciesHandler.Delete)

	// Security standards (OWASP, PCI DSS, ISO, ...): org/repo toggles that
	// override the instance default. Writes are session-only, owner-only, audited.
	securityStandardsGroup := v1.Group("/security-standards")
	securityStandardsGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	securityStandardsGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	securityStandardsGroup.Use(authMiddleware.ValidateOrgAccess())
	securityStandardsGroup.Use(authMiddleware.BuildPermissionContext())
	securityStandardsGroup.GET("", s.GetSecurityStandards)
	securityStandardsGroup.GET("/stats", s.GetSecurityStandardsStats)
	securityStandardsGroup.GET("/catalog/:standard_id", s.InspectSecurityStandard)
	securityStandardsGroup.GET("/reviews/:id", s.GetReviewSecurityReport)
	securityStandardsGroup.GET("/certificates/:cid", s.GetReviewCertificate)
	s.audited(securityStandardsGroup, echo.POST, "/reviews/:id/certificate", auditlog.Spec{
		Action:          auditlog.ActionReviewCertificateIssue,
		Category:        auditlog.CategoryReview,
		ResourceType:    "review",
		ResourceIDParam: "id",
		Severity:        auditlog.SeverityInfo,
		Sensitive:       true,
	}, s.IssueReviewCertificate)
	s.audited(securityStandardsGroup, echo.PUT, "/reviews/:id/findings/triage", auditlog.Spec{
		Action:          auditlog.ActionReviewFindingTriage,
		Category:        auditlog.CategoryReview,
		ResourceType:    "review",
		ResourceIDParam: "id",
		Severity:        auditlog.SeverityWarning,
		Sensitive:       true,
	}, s.TriageReviewFinding)
	// Public: anyone can verify a certificate (validity + signed hash only).
	v1.GET("/certificates/keys", s.CertificatePublicKeys)
	v1.GET("/certificates/:cid/verify", s.VerifyCertificatePublic)
	s.audited(securityStandardsGroup, echo.PUT, "/org", auditlog.Spec{
		Action:       auditlog.ActionSettingsSecurityStandards,
		Category:     auditlog.CategorySettings,
		ResourceType: "setting",
		Severity:     auditlog.SeverityWarning,
		Sensitive:    true,
	}, s.PutOrgSecurityStandards)
	s.audited(securityStandardsGroup, echo.PUT, "/repositories/:repo_id", auditlog.Spec{
		Action:          auditlog.ActionRepoSecurityStandards,
		Category:        auditlog.CategoryRepository,
		ResourceType:    "repository",
		ResourceIDParam: "repo_id",
		Severity:        auditlog.SeverityWarning,
		Sensitive:       true,
	}, s.PutRepoSecurityStandards)

	// Auto-approve insights: score distribution, decision counts, and outcome
	// calibration over a selectable window — the "is this behaving
	// reasonably" view (Reports → Auto Approve), as opposed to the
	// per-review explain view or the policy config above.
	autoApproveInsightsHandler := NewAutoApproveInsightsHandler(s.db)
	autoApproveInsightsGroup := v1.Group("/auto-approve-insights")
	autoApproveInsightsGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	autoApproveInsightsGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	autoApproveInsightsGroup.Use(authMiddleware.ValidateOrgAccess())
	autoApproveInsightsGroup.Use(authMiddleware.BuildPermissionContext())
	autoApproveInsightsGroup.GET("", autoApproveInsightsHandler.Insights)

	// Risk model (org-wide classifier): read info/calibration, set category
	// overrides, trigger an on-demand refit.
	riskModelGroup := v1.Group("/risk-model")
	riskModelGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	riskModelGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	riskModelGroup.Use(authMiddleware.ValidateOrgAccess())
	riskModelGroup.Use(authMiddleware.BuildPermissionContext())
	riskModelGroup.GET("", s.getRiskModel)
	riskModelGroup.PUT("/overrides", s.putRiskModelOverrides)
	riskModelGroup.POST("/retrain", s.retrainRiskModel)

	// Development mode: Org-scoped and Admin test endpoints
	if s.devMode {
		// TEST: Org-scoped test endpoint
		orgGroup.GET("/test", s.testHandlers.OrgScopedTest)

		// Super admin routes - TEST
		adminGroup := v1.Group("/admin")
		adminGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
		adminGroup.Use(authMiddleware.RequireSuperAdmin())

		// TEST: Super admin test endpoint
		adminGroup.GET("/test", s.testHandlers.SuperAdminTest)
	}

	// Reviews endpoints (organization-scoped)
	// These endpoints are moved to the reviewsGroup below for proper org scoping

	// Legacy password management endpoints (DEPRECATED - will be removed)
	// These are kept temporarily for backward compatibility during transition
	public.POST("/password", s.SetAdminPassword)               // DEPRECATED
	public.PUT("/password", s.ResetAdminPassword)              // DEPRECATED
	public.POST("/password/verify", s.VerifyAdminPassword)     // DEPRECATED
	public.GET("/password/status", s.CheckAdminPasswordStatus) // DEPRECATED

	// Production URL endpoints: read is available to any authenticated user
	// (used by connector/invite UI to display it); writing it is instance-wide
	// config, so it follows the same rule as SMTP/storage settings above.
	v1.GET("/production-url", s.GetProductionURL, RequireAuthOrAPIKey(s.tokenService, s.db))
	v1.PUT("/production-url", s.UpdateProductionURL, RequireAuthOrAPIKey(s.tokenService, s.db), requireSuperAdminOrOwnerUnlessCloud)

	// GitLab OAuth endpoints
	v1.POST("/gitlab/token", s.GitLabHandleCodeExchange)
	v1.POST("/gitlab/refresh", s.GitLabRefreshToken)

	// Connector endpoints (organization-scoped via headers)
	connectorGroup := v1.Group("/connectors")
	connectorGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	connectorGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	connectorGroup.Use(authMiddleware.ValidateOrgAccess())
	connectorGroup.Use(authMiddleware.BuildPermissionContext())
	connectorGroup.Use(authMiddleware.EnforceSubscriptionLimits())
	connectorGroup.Use(apimiddleware.BuildOrgBillingPlanContext(s.db, s.licenseService()))
	connectorGroup.Use(apimiddleware.BuildPlanContext())

	connectorGroup.GET("", s.GetConnectors)
	connectorGroup.GET("/:id", s.GetConnector)
	connectorGroup.PUT("/:id", s.UpdateConnector)
	connectorGroup.DELETE("/:id", s.DeleteConnector)
	connectorGroup.POST("/:id/test", s.TestConnectorConnection)
	connectorGroup.GET("/:connectorId/repository-access", s.GetRepositoryAccess)
	connectorGroup.POST("/:connectorId/enable-manual-trigger", s.EnableManualTriggerForAllProjects)
	connectorGroup.POST("/:connectorId/disable-manual-trigger", s.DisableManualTriggerForAllProjects)
	connectorGroup.POST("/:connectorId/repositories/sync", s.TriggerRepositorySync)
	connectorGroup.GET("/:connectorId/scheduled-reviews", s.GetScheduledReviewConfigs)
	connectorGroup.PUT("/:connectorId/scheduled-reviews", s.SetScheduledReview)
	connectorGroup.POST("/trigger-review", s.TriggerReviewV2, selfHostedLicenseMiddleware)

	// Unified repository + PR/MR listing endpoints (organization-scoped via
	// headers, same middleware chain as connectorGroup)
	repositoriesGroup := v1.Group("/repositories")
	repositoriesGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	repositoriesGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	repositoriesGroup.Use(authMiddleware.ValidateOrgAccess())
	repositoriesGroup.Use(authMiddleware.BuildPermissionContext())
	repositoriesGroup.Use(authMiddleware.EnforceSubscriptionLimits())
	repositoriesGroup.Use(apimiddleware.BuildOrgBillingPlanContext(s.db, s.licenseService()))
	repositoriesGroup.Use(apimiddleware.BuildPlanContext())

	repositoriesGroup.GET("", s.ListRepositories)
	repositoriesGroup.GET("/:repoId", s.GetRepository)
	repositoriesGroup.POST("/:repoId/sync", s.TriggerRepositoryPRSync)
	repositoriesGroup.GET("/:repoId/cache", s.GetRepositoryCache)
	repositoriesGroup.DELETE("/:repoId/cache", s.ClearRepositoryCache)
	repositoriesGroup.GET("/:repoId/tools", s.GetRepositoryTools)
	s.audited(repositoriesGroup, echo.POST, "/:repoId/tools/preview", auditlog.Spec{
		Action:          auditlog.ActionRepositoryToolsPreview,
		Category:        auditlog.CategoryRepository,
		ResourceType:    "repository",
		ResourceIDParam: "repoId",
		Severity:        auditlog.SeverityInfo,
		Capture:         auditlog.CaptureAttemptsOnly,
	}, s.PreviewRepositoryTools)
	s.audited(repositoriesGroup, echo.PUT, "/:repoId/tools", auditlog.Spec{
		Action:          auditlog.ActionRepositoryToolsUpdate,
		Category:        auditlog.CategoryRepository,
		ResourceType:    "repository",
		ResourceIDParam: "repoId",
		Severity:        auditlog.SeverityWarning,
	}, s.UpdateRepositoryTools)
	repositoriesGroup.GET("/:repoId/pull-requests", s.ListPullRequestsForRepo)
	repositoriesGroup.GET("/:repoId/pull-requests/:prId", s.GetPullRequest)
	repositoriesGroup.GET("/:repoId/scheduled-review-runs", s.GetScheduledReviewRuns)
	repositoriesGroup.GET("/:repoId/related", s.ListRelatedRepositories)
	s.audited(repositoriesGroup, echo.POST, "/:repoId/related", auditlog.Spec{
		Action: auditlog.ActionRepositoryRelationAdd, Category: auditlog.CategoryRepository,
		ResourceType: "repository", ResourceIDParam: "repoId",
	}, s.AddRelatedRepository)
	s.audited(repositoriesGroup, echo.DELETE, "/:repoId/related/:relationId", auditlog.Spec{
		Action: auditlog.ActionRepositoryRelationRemove, Category: auditlog.CategoryRepository,
		ResourceType: "repository", ResourceIDParam: "repoId",
	}, s.RemoveRelatedRepository)

	// Unified, cross-repository PR/MR listing (same middleware chain)
	pullRequestsGroup := v1.Group("/pull-requests")
	pullRequestsGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	pullRequestsGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	pullRequestsGroup.Use(authMiddleware.ValidateOrgAccess())
	pullRequestsGroup.Use(authMiddleware.BuildPermissionContext())
	pullRequestsGroup.Use(authMiddleware.EnforceSubscriptionLimits())
	pullRequestsGroup.Use(apimiddleware.BuildOrgBillingPlanContext(s.db, s.licenseService()))
	pullRequestsGroup.Use(apimiddleware.BuildPlanContext())
	pullRequestsGroup.GET("", s.ListPullRequests)

	// Resolves a PR's org for the PR comment's "Start a review" link; the org isn't known
	// yet, so this is auth-only and the handler checks org membership itself.
	v1.GET("/pull-requests/:id/org", s.getPullRequestOrg, authMiddleware.RequireAuth())

	// GitLab profile validation endpoint
	v1.POST("/gitlab/validate-profile", s.ValidateGitLabProfile, authMiddleware.RequireAuth())

	// GitHub profile validation endpoint
	v1.POST("/github/validate-profile", s.ValidateGitHubProfile, authMiddleware.RequireAuth())

	// Bitbucket profile validation endpoint
	v1.POST("/bitbucket/validate-profile", s.ValidateBitbucketProfile, authMiddleware.RequireAuth())

	// Gitea profile validation endpoint
	v1.POST("/gitea/validate-profile", s.ValidateGiteaProfile, authMiddleware.RequireAuth())
	v1.POST("/azuredevops/validate-profile", s.ValidateAzureDevOpsProfile, authMiddleware.RequireAuth())

	// Organization-scoped PAT creation (uses X-Org-Context header for organization context)
	patGroup := v1.Group("/integration_tokens")
	patGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	patGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	patGroup.Use(authMiddleware.ValidateOrgAccess())
	patGroup.Use(authMiddleware.BuildPermissionContext())
	patGroup.POST("/pat", s.HandleCreatePATIntegrationToken)

	// Prompts management endpoints (Phase 7)
	promptsGroup := v1.Group("/prompts")
	promptsGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	promptsGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	promptsGroup.Use(authMiddleware.ValidateOrgAccess())
	promptsGroup.Use(authMiddleware.BuildPermissionContext())
	// Catalog and variable listing available to org members
	promptsGroup.GET("/catalog", s.GetPromptsCatalog)
	promptsGroup.GET("/:key/render", s.RenderPromptPreview)
	promptsGroup.GET("/:key/variables", s.GetPromptVariables)
	// Mutations
	promptsGroup.POST("/:key/variables/:var/chunks", s.CreatePromptChunk)
	promptsGroup.POST("/:key/variables/:var/reorder", s.ReorderPromptChunks)

	// Webhook routes with connector_id for org context derivation
	// New connector-scoped webhook URLs: /api/v1/{provider}-hook/{connector_id}
	// The BuildOrgContextFromConnector middleware extracts connector_id from URL,
	// queries integration_tokens for org_id, and sets both in context
	webhookMiddleware := authMiddleware.BuildOrgContextFromConnector()

	// GitLab webhook handler (V2 Orchestrator)
	v1.POST("/gitlab-hook/:connector_id", s.WebhookOrchestratorV2Handler, webhookMiddleware)

	// GitLab comment webhook handler (V2 Orchestrator)
	v1.POST("/webhooks/gitlab/comments/:connector_id", s.WebhookOrchestratorV2Handler, webhookMiddleware)

	// GitHub webhook handler (V2 Orchestrator)
	v1.POST("/github-hook/:connector_id", s.WebhookOrchestratorV2Handler, webhookMiddleware)

	// Bitbucket webhook handler (V2 Orchestrator)
	v1.POST("/bitbucket-hook/:connector_id", s.WebhookOrchestratorV2Handler, webhookMiddleware)

	// Gitea webhook handler (V2 Orchestrator)
	v1.POST("/gitea-hook/:connector_id", s.WebhookOrchestratorV2Handler, webhookMiddleware)

	// Azure DevOps webhook handler (V2 Orchestrator)
	v1.POST("/azuredevops-hook/:connector_id", s.WebhookOrchestratorV2Handler, webhookMiddleware)

	// Generic webhook handler (V2 Orchestrator)
	v1.POST("/webhook/:connector_id", s.WebhookOrchestratorV2Handler, webhookMiddleware)

	// Legacy V2 endpoint removed - old webhooks without connector_id will return 404
	// Users must re-enable manual trigger from connector settings to update webhook URLs

	// AI Connector endpoints (organization scoped)
	aiConnectorGroup := v1.Group("/aiconnectors")
	aiConnectorGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	aiConnectorGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	aiConnectorGroup.Use(authMiddleware.ValidateOrgAccess())
	aiConnectorGroup.Use(authMiddleware.BuildPermissionContext())

	aiConnectorGroup.POST("/validate-key", s.ValidateAIConnectorKey)
	aiConnectorGroup.POST("", s.CreateAIConnector)
	aiConnectorGroup.GET("", s.GetAIConnectors)
	aiConnectorGroup.GET("/settings", s.GetReviewAISettings)
	aiConnectorGroup.PUT("/settings", s.UpsertReviewAISettings)
	aiConnectorGroup.PUT("/:id", s.UpdateAIConnector)
	aiConnectorGroup.PUT("/reorder", s.ReorderAIConnectors)
	aiConnectorGroup.DELETE("/:id", s.DeleteAIConnector)
	aiConnectorGroup.POST("/ollama/models", s.FetchOllamaModels)
	aiConnectorGroup.POST("/bedrock/models", s.FetchBedrockModels)
	aiConnectorGroup.GET("/providers/:provider/models", s.GetAIProviderModels)
	aiConnectorGroup.GET("/providers", s.GetAIProviderCatalog)

	// MCP Agent endpoints (organization scoped)
	mcpAgentGroup := v1.Group("/mcp-agent")
	mcpAgentGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	mcpAgentGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	mcpAgentGroup.Use(authMiddleware.ValidateOrgAccess())
	mcpAgentGroup.Use(authMiddleware.BuildPermissionContext())
	mcpAgentGroup.POST("/chat", s.HandleMCPAgentChat)

	// Web chat endpoint (auto-discovers connector)
	chatGroup := v1.Group("/chat")
	chatGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	chatGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	chatGroup.Use(authMiddleware.ValidateOrgAccess())
	chatGroup.Use(authMiddleware.BuildPermissionContext())
	chatGroup.POST("/send", s.HandleWebChat, cloudRateLimit(1, 20))
	// CSV exports are bulk org data, so unlike the chart PNGs below they are
	// served from the authenticated group and checked against the caller's org.
	chatGroup.GET("/files/:id", s.ServeChatCSV)
	// Persisted conversation history: list/search the sidebar, open a thread,
	// rename/delete it, and re-render one of its charts on demand.
	chatGroup.POST("", s.CreateConversation)
	chatGroup.GET("", s.ListConversations)
	chatGroup.GET("/summaries", s.ListConversationSummaries)
	chatGroup.GET("/:id", s.GetConversation)
	chatGroup.PATCH("/:id", s.RenameConversation)
	chatGroup.DELETE("/:id", s.DeleteConversation)
	chatGroup.GET("/charts/:chartId/render", s.RenderChart)
	chatGroup.GET("/:id/export", s.ExportConversation)
	chatGroup.POST("/export/compile", s.CompileExport)

	// Register dev-only routes (excluded in production builds via build tag)
	s.registerDevRoutes(v1)

	// Dashboard endpoints (organization scoped)
	dashboardGroup := v1.Group("/dashboard")
	dashboardGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	dashboardGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	dashboardGroup.Use(authMiddleware.ValidateOrgAccess())
	dashboardGroup.Use(authMiddleware.BuildPermissionContext())
	dashboardGroup.GET("", s.GetDashboardData)
	dashboardGroup.POST("/refresh", s.RefreshDashboardData)

	// Activity endpoints (organization scoped)
	activityGroup := v1.Group("/activities")
	activityGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	activityGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	activityGroup.Use(authMiddleware.ValidateOrgAccess())
	activityGroup.Use(authMiddleware.BuildPermissionContext())
	activityGroup.GET("", s.GetRecentActivities)

	// License endpoints (Phase 3)
	s.attachLicenseRoutes(v1)

	// License seat assignment endpoints (self-hosted only)
	s.attachLicenseSeatsRoutes(v1, authMiddleware)

	// Review events endpoints (Phase 3) - Review Progress UI
	reviewsGroup := v1.Group("/reviews")
	reviewsGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	reviewsGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	reviewsGroup.Use(authMiddleware.ValidateOrgAccess())
	reviewsGroup.Use(authMiddleware.BuildPermissionContext())
	reviewsGroup.Use(authMiddleware.EnforceSubscriptionLimits())
	reviewsGroup.Use(apimiddleware.BuildOrgBillingPlanContext(s.db, s.licenseService()))
	reviewsGroup.Use(apimiddleware.BuildPlanContext())

	// Main reviews endpoints (with org scoping)
	reviewsGroup.GET("", s.getReviews)
	reviewsGroup.POST("", s.createReview)
	reviewsGroup.GET("/:id", s.getReviewByID)

	// Initialize review events handler
	reviewEventsHandler := NewReviewEventsHandler(s.db)

	// Review events endpoints
	reviewsGroup.GET("/:id/events", reviewEventsHandler.GetReviewEvents)
	reviewsGroup.GET("/:id/events/:type", reviewEventsHandler.GetReviewEventsByType)
	reviewsGroup.GET("/:id/summary", reviewEventsHandler.GetReviewSummary)
	reviewsGroup.GET("/:id/accounting", reviewEventsHandler.GetReviewAccounting)
	reviewsGroup.GET("/:id/commits", s.GetReviewCommits)
	reviewsGroup.GET("/:id/policy-log", s.getReviewPolicyLog)
	reviewsGroup.POST("/:id/force-approve", s.forceApproveReview)
	reviewsGroup.POST("/:id/outcomes", s.markReviewOutcome)
	s.audited(reviewsGroup, echo.POST, "/:id/comments/post-remaining", auditlog.Spec{
		Action:          auditlog.ActionReviewCommentsPostRemaining,
		Category:        auditlog.CategoryReview,
		ResourceType:    "review",
		ResourceIDParam: "id",
		Severity:        auditlog.SeverityInfo,
	}, s.PostRemainingReviewComments)

	// Read-only share links: management here, guest reads under /shared.
	s.audited(reviewsGroup, echo.POST, "/:id/share-links", auditlog.Spec{
		Action: auditlog.ActionReviewShareCreate, ResourceIDParam: "id",
	}, s.CreateShareLink)
	reviewsGroup.GET("/:id/share-links", s.ListReviewShareLinks)
	s.audited(reviewsGroup, echo.DELETE, "/:id/share-links/:link_id", auditlog.Spec{
		Action: auditlog.ActionReviewShareRevoke, ResourceIDParam: "id",
	}, s.RevokeShareLink)
	orgGroup.GET("/share-links", s.ListOrgShareLinks)
	orgGroup.GET("/share-settings", s.GetShareSettings)
	s.audited(orgGroup, echo.PUT, "/share-settings", auditlog.Spec{
		Action: auditlog.ActionSettingsReviewSharing,
	}, s.PutShareSettings)
	s.registerShareRoutes(v1)

	// Subscription endpoints (organization scoped)
	subscriptionsHandler := NewSubscriptionsHandler(s.db)
	subscriptionsGroup := v1.Group("/subscriptions")
	subscriptionsGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	subscriptionsGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	subscriptionsGroup.Use(authMiddleware.ValidateOrgAccess())
	subscriptionsGroup.Use(authMiddleware.BuildPermissionContext())
	// Identify by authenticated user, not RealIP(): these routes always run
	// after BuildPermissionContext, and echo's default IdentifierExtractor
	// trusts the client-supplied X-Forwarded-For/X-Real-IP headers, letting
	// an attacker rotate them to get a fresh rate-limit bucket on every
	// request (GHSA-246p-cpwv-v3jq / GHSA-99jh-6h7p-pp36, no echo v4 fix).
	subscriptionMutationLimiter := middleware.RateLimiterWithConfig(middleware.RateLimiterConfig{
		Store: middleware.NewRateLimiterMemoryStore(30),
		IdentifierExtractor: func(c echo.Context) (string, error) {
			// This group's middleware chain (RequireAuthOrAPIKey ->
			// BuildPermissionContext) always runs before this limiter and
			// aborts on auth failure, so permCtx should never be nil here.
			// Fail closed rather than fall back to the spoofable RealIP()
			// if that invariant is ever broken by a future routing change.
			permCtx := auth.GetPermissionContext(c)
			if permCtx == nil {
				return "", fmt.Errorf("rate limiter: no permission context on authenticated route")
			}
			return strconv.FormatInt(permCtx.GetUserID(), 10), nil
		},
	})

	subscriptionsGroup.POST("", subscriptionsHandler.CreateSubscription)
	subscriptionsGroup.POST("/confirm-purchase", subscriptionsHandler.ConfirmPurchase)
	subscriptionsGroup.GET("/:id", subscriptionsHandler.GetSubscription)
	subscriptionsGroup.GET("/current", subscriptionsHandler.GetCurrentSubscription)
	subscriptionsGroup.PATCH("/:id/quantity", subscriptionsHandler.UpdateQuantity)
	subscriptionsGroup.POST("/:id/cancel", subscriptionsHandler.CancelSubscription, subscriptionMutationLimiter)
	subscriptionsGroup.POST("/:id/keep-plan", subscriptionsHandler.KeepPlan, subscriptionMutationLimiter)
	subscriptionsGroup.POST("/:id/assign", subscriptionsHandler.AssignLicense)
	subscriptionsGroup.DELETE("/:id/users/:user_id", subscriptionsHandler.RevokeLicense)

	// Self-hosted purchase endpoints (no auth required)
	selfHostedGroup := v1.Group("/subscriptions/selfhosted")
	selfHostedGroup.POST("/purchase", subscriptionsHandler.CreateSelfHostedPurchase)
	selfHostedGroup.POST("/confirm", subscriptionsHandler.ConfirmSelfHostedPurchase)

	// List subscriptions - user can see their own subscriptions across all orgs
	protected.GET("/subscriptions", subscriptionsHandler.ListUserSubscriptions)

	// Quota status endpoint (organization scoped)
	quotaHandler := NewQuotaStatusHandler(s.db)
	quotaGroup := v1.Group("/quota")
	quotaGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	quotaGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	quotaGroup.Use(authMiddleware.ValidateOrgAccess())
	quotaGroup.Use(authMiddleware.BuildPermissionContext())
	quotaGroup.Use(authMiddleware.EnforceSubscriptionLimits())
	quotaGroup.Use(apimiddleware.BuildOrgBillingPlanContext(s.db, s.licenseService()))
	quotaGroup.Use(apimiddleware.BuildPlanContext())
	quotaGroup.GET("/status", quotaHandler.GetQuotaStatus)

	// Billing actions endpoints (organization scoped)
	billingActionsHandler := NewBillingActionsHandler(s.db)
	billingGroup := v1.Group("/billing")
	billingGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	billingGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	billingGroup.Use(authMiddleware.ValidateOrgAccess())
	billingGroup.Use(authMiddleware.BuildPermissionContext())
	billingGroup.Use(apimiddleware.BuildOrgBillingPlanContext(s.db, s.licenseService()))
	billingGroup.Use(apimiddleware.BuildPlanContext())
	billingGroup.GET("/status", billingActionsHandler.GetBillingStatus)
	billingGroup.GET("/usage/summary", billingActionsHandler.GetUsageSummary)
	billingGroup.GET("/usage/me", billingActionsHandler.GetMyUsage)
	billingGroup.GET("/usage/members", billingActionsHandler.GetUsageMembers)
	billingGroup.GET("/usage/members/:member_id/operations", billingActionsHandler.GetMemberUsageOperations)
	billingGroup.GET("/usage/operations", billingActionsHandler.GetUsageOperations)
	billingGroup.GET("/upgrade/request-status", billingActionsHandler.GetUpgradeRequestStatus)
	billingGroup.POST("/upgrade/preview", billingActionsHandler.PreviewUpgrade)
	billingGroup.POST("/upgrade/prepare-payment", billingActionsHandler.PrepareUpgradePayment)
	billingGroup.POST("/upgrade/execute", billingActionsHandler.ExecuteUpgrade)
	billingGroup.POST("/upgrade", billingActionsHandler.UpgradePlan)
	billingGroup.POST("/downgrade/schedule", billingActionsHandler.ScheduleDowngrade)
	billingGroup.POST("/downgrade/cancel", billingActionsHandler.CancelScheduledDowngrade)

	// Org-implicit member roster, scoped via header like billingGroup above
	// (no org_id path param) - used by the "list/count org members" MCP tool.
	orgMembersGroup := v1.Group("/org")
	orgMembersGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	orgMembersGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	orgMembersGroup.Use(authMiddleware.ValidateOrgAccess())
	orgMembersGroup.Use(authMiddleware.BuildPermissionContext())
	orgMembersGroup.GET("/members", s.orgHandlers.GetOrgMembers)

	adminBillingGroup := v1.Group("/admin/billing")
	adminBillingGroup.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	adminBillingGroup.Use(authMiddleware.RequireSuperAdmin())
	adminBillingGroup.GET("/portfolio/summary", billingActionsHandler.GetAdminBillingPortfolioSummary)
	adminBillingGroup.GET("/portfolio/orgs", billingActionsHandler.ListAdminBillingPortfolioOrganizations)
	adminBillingGroup.GET("/portfolio/orgs/:org_id/members", billingActionsHandler.GetAdminOrganizationBillingMembers)
	adminBillingGroup.GET("/portfolio/orgs/:org_id/usage", billingActionsHandler.GetAdminOrganizationBillingUsage)

	// Taxonomy report endpoints (org-scoped: owner/admin)
	taxonomyHandler := NewTaxonomyReportHandler(s.db, s.auditRecorder)
	reportsGroup := v1.Group("/reports/taxonomy")
	reportsGroup.Use(authMiddleware.RequireAuth())
	reportsGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	reportsGroup.Use(authMiddleware.ValidateOrgAccess())
	reportsGroup.Use(authMiddleware.BuildPermissionContext())
	reportsGroup.GET("/summary", taxonomyHandler.GetOrgTaxonomySummary)
	reportsGroup.GET("/distribution/:dimension", taxonomyHandler.GetOrgTaxonomyDistribution)
	reportsGroup.GET("/trend", taxonomyHandler.GetOrgTaxonomyTrend)
	reportsGroup.GET("/breakdown", taxonomyHandler.GetOrgTaxonomyBreakdown)
	reportsGroup.GET("/findings", taxonomyHandler.ListOrgTaxonomyFindings)
	reportsGroup.GET("/relations", taxonomyHandler.GetOrgTaxonomyRelations)
	reportsGroup.GET("/export/preview", taxonomyHandler.GetOrgTaxonomyExportPreview)
	reportsGroup.GET("/export", taxonomyHandler.ExportOrgTaxonomyCSV)
	reportsGroup.GET("/export/xlsx", taxonomyHandler.ExportOrgTaxonomyXLSX)

	// Taxonomy report endpoints (super-admin global)
	adminReportsGroup := v1.Group("/admin/reports/taxonomy")
	adminReportsGroup.Use(authMiddleware.RequireAuth())
	adminReportsGroup.Use(authMiddleware.RequireSuperAdmin())
	adminReportsGroup.GET("/summary", taxonomyHandler.GetAdminTaxonomySummary)
	adminReportsGroup.GET("/distribution/:dimension", taxonomyHandler.GetAdminTaxonomyDistribution)
	adminReportsGroup.GET("/trend", taxonomyHandler.GetAdminTaxonomyTrend)
	adminReportsGroup.GET("/breakdown", taxonomyHandler.GetAdminTaxonomyBreakdown)
	adminReportsGroup.GET("/findings", taxonomyHandler.ListAdminTaxonomyFindings)
	adminReportsGroup.GET("/relations", taxonomyHandler.GetAdminTaxonomyRelations)
	adminReportsGroup.GET("/export/preview", taxonomyHandler.GetAdminTaxonomyExportPreview)
	adminReportsGroup.GET("/export", taxonomyHandler.ExportAdminTaxonomyCSV)
	adminReportsGroup.GET("/export/xlsx", taxonomyHandler.ExportAdminTaxonomyXLSX)

	// Onboarding report endpoints (org-scoped: any member)
	onboardingHandler := NewOnboardingReportHandler(s.db, s.auditRecorder)
	onboardingGroup := v1.Group("/reports/onboarding")
	onboardingGroup.Use(authMiddleware.RequireAuth())
	onboardingGroup.Use(authMiddleware.BuildOrgContextFromHeader())
	onboardingGroup.Use(authMiddleware.ValidateOrgAccess())
	onboardingGroup.Use(authMiddleware.BuildPermissionContext())
	onboardingGroup.GET("/sections", onboardingHandler.GetSections)
	onboardingGroup.GET("/charts", onboardingHandler.GetAllCharts)
	onboardingGroup.GET("/charts/:section", onboardingHandler.GetSectionCharts)
	onboardingGroup.POST("/export", onboardingHandler.StartExport)
	onboardingGroup.GET("/export/:jobId/status", onboardingHandler.ExportStatus)
	onboardingGroup.GET("/export/:jobId/file", onboardingHandler.ExportFile)

	// Razorpay webhook endpoint (public - signature verified in handler)
	webhookHandler := payment.NewRazorpayWebhookHandler(s.db, os.Getenv("RAZORPAY_WEBHOOK_SECRET"))
	v1.POST("/webhooks/razorpay", webhookHandler.HandleWebhook)

	// AppSumo licensing (Cloud only; not registered at all on self-hosted).
	s.registerAppSumoRoutes(v1, authMiddleware)
}

// Handler for creating PAT integration token, delegates to pat_token.go
func (s *Server) HandleCreatePATIntegrationToken(c echo.Context) error {
	// Create the PAT connector and get the ID
	connectorID, orgID, err := CreatePATIntegrationToken(s.db, c)
	if err != nil {
		// Handle specific error types
		if strings.Contains(err.Error(), "invalid request body") {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		}
		if strings.Contains(err.Error(), "invalid metadata format") {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid metadata format"})
		}
		// Default to internal server error
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}

	// Send success response immediately (non-blocking)
	response := c.JSON(http.StatusOK, map[string]interface{}{"id": connectorID})

	// Track connector creation activity in background
	go func() {
		localOrgID := orgID
		var provider, providerURL string
		query := `SELECT provider, provider_url FROM integration_tokens WHERE id = $1`
		err := s.db.QueryRow(query, connectorID).Scan(&provider, &providerURL)
		if err == nil {
			TrackConnectorCreated(s.db, localOrgID, provider, providerURL, int(connectorID), 0) // repository count will be updated later
		}
	}()

	// Trigger automatic webhook installation in background (non-blocking)
	if s.autoWebhookInstaller != nil {
		s.autoWebhookInstaller.TriggerAutoInstallation(int(connectorID))
	}

	return response
}

type ValidateGitLabProfileRequest struct {
	BaseURL string `json:"base_url"`
	PAT     string `json:"pat"`
}

type ValidateGitHubProfileRequest struct {
	PAT string `json:"pat"`
}

type ValidateBitbucketProfileRequest struct {
	Email    string `json:"email"`
	ApiToken string `json:"api_token"`
}

type ValidateGiteaProfileRequest struct {
	BaseURL string `json:"base_url"`
	PAT     string `json:"pat"`
}

type ValidateAzureDevOpsProfileRequest struct {
	OrgURL string `json:"org_url"`
	PAT    string `json:"pat"`
}

// ValidateGitLabProfile validates GitLab PAT and base URL by fetching user profile
func (s *Server) ValidateGitLabProfile(c echo.Context) error {
	fmt.Println("Reached ValidateGitlabProfile")
	var body ValidateGitLabProfileRequest
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
	}
	if body.BaseURL == "" || body.PAT == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "base_url and pat are required"})
	}
	if err := checkOutboundURL(body.BaseURL); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	profile, err := gitlabprovider.FetchGitLabProfile(body.BaseURL, body.PAT)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, profile)
}

// ValidateGitHubProfile validates GitHub PAT by fetching user profile
func (s *Server) ValidateGitHubProfile(c echo.Context) error {
	var body ValidateGitHubProfileRequest
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
	}
	if body.PAT == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "pat is required"})
	}
	profile, err := githubprovider.FetchGitHubProfile(body.PAT)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, profile)
}

// ValidateBitbucketProfile validates Bitbucket API Token by fetching user profile
func (s *Server) ValidateBitbucketProfile(c echo.Context) error {
	var body ValidateBitbucketProfileRequest
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
	}
	if body.Email == "" || body.ApiToken == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "email and api_token are required"})
	}

	// Validate credentials and fetch the profile in one call
	profile, err := FetchBitbucketProfile(body.Email, body.ApiToken)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, profile)
}

// ValidateGiteaProfile validates Gitea PAT + base URL by fetching user profile
func (s *Server) ValidateGiteaProfile(c echo.Context) error {
	var body ValidateGiteaProfileRequest
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
	}
	if body.BaseURL == "" || body.PAT == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "base_url and pat are required"})
	}
	if err := checkOutboundURL(body.BaseURL); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	profile, err := giteaprovider.FetchGiteaProfile(body.BaseURL, body.PAT)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, profile)
}

// ValidateAzureDevOpsProfile validates an Azure DevOps PAT + organization URL by fetching the user profile
func (s *Server) ValidateAzureDevOpsProfile(c echo.Context) error {
	var body ValidateAzureDevOpsProfileRequest
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
	}
	if body.OrgURL == "" || body.PAT == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "org_url and pat are required"})
	}
	if err := checkOutboundURL(body.OrgURL); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	profile, err := azuredevops.FetchAzureDevOpsProfile(body.OrgURL, body.PAT)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, profile)
}

// Start begins the API server
func (s *Server) Start() error {
	// Determine bind address based on deployment mode
	// Always listen on 0.0.0.0 to be accessible inside containers and hosts
	bindAddress := fmt.Sprintf("0.0.0.0:%d", s.port)

	// Print server starting message with deployment mode info
	fmt.Printf("API server starting in %s mode\n", s.deploymentConfig.Mode)
	fmt.Printf("API server is running at http://localhost:%d (bound to 0.0.0.0)\n", s.port)
	if s.deploymentConfig.Mode == "demo" {
		fmt.Println("Demo Mode: Webhooks disabled, localhost access only")
	} else {
		fmt.Println("Production Mode: Webhooks enabled, configured for reverse proxy")
	}
	fmt.Println("Press Ctrl+C to stop the server")

	// Sync the embedded security-standards catalog (standards, controls, cited
	// CWE mappings) into the database. Idempotent, and run in the background so
	// a slow or remote database never delays the HTTP listener / health check.
	// A failure is logged, not fatal.
	go func() {
		if err := securitystandards.EnsureCatalog(context.Background(), s.db); err != nil {
			log.Printf("Failed to sync security standards catalog: %v", err)
		} else {
			log.Printf("Security standards catalog synced")
		}
	}()

	// Start dashboard manager (onboarding data + precomputed widget data, e.g. review_layers)
	s.dashboardManager.Start()
	fmt.Println("Dashboard manager started")

	// Start event compaction manager (daily log compaction for review_events > 30 days)
	s.eventCompactionManager.Start()
	fmt.Println("Event compaction manager started")

	// Start audit maintenance (partitions, archive/retention, daily anchor)
	if s.auditMaintenance != nil {
		s.auditMaintenance.Start()
		fmt.Println("Audit maintenance manager started")
	}

	// Start preloaded_changes archival manager (daily background cron archiving preloaded_changes > 30 days)
	if s.preloadedChangesArchivalManager != nil {
		s.preloadedChangesArchivalManager.Start()
		fmt.Println("Preloaded changes archival manager started")
	}

	// Start server in a goroutine
	go func() {
		if err := s.echo.Start(bindAddress); err != nil && err != http.ErrServerClosed {
			s.echo.Logger.Errorf("Error starting server: %v", err)
		}
	}()

	// License scheduler start
	if s.licenseScheduler == nil {
		licSvc := s.licenseService() // returns *license.Service already
		if licSvc != nil {
			s.licenseScheduler = license.NewScheduler(licSvc)
			s.licenseScheduler.Start()
		}
	}

	if s.billingActionsCancel == nil {
		billingCtx, cancel := context.WithCancel(context.Background())
		s.billingActionsCancel = cancel
		go runBillingTransitionScheduler(billingCtx, s.db, 1*time.Minute)
		fmt.Println("Billing transition scheduler started")
	}

	if s.modelSyncCancel == nil {
		syncCtx, cancel := context.WithCancel(context.Background())
		s.modelSyncCancel = cancel
		aiconnectors.RunAIModelSyncScheduler(syncCtx, s.db, 24*time.Hour)
	}

	if s.scheduledReviewCancel == nil && s.jobQueue != nil {
		scheduledReviewCtx, cancel := context.WithCancel(context.Background())
		s.scheduledReviewCancel = cancel
		s.scheduledReviewWakeCh = make(chan struct{}, 1)
		go scheduledreview.RunScheduler(scheduledReviewCtx, s.db, s.jobQueue, s.scheduledReviewWakeCh)
		fmt.Println("Scheduled review scheduler started")
	}

	// Start the Slack bot if configured
	if s.slackBot != nil {
		slackCtx, cancel := context.WithCancel(context.Background())
		s.slackBotCancel = cancel
		fmt.Printf("Starting Slack bot...\n")
		bot := s.slackBot
		go func() {
			if err := bot.Start(slackCtx); err != nil {
				fmt.Printf("Slack bot failed: %v\n", err)
			}
		}()
	}

	// Start Teams bot if configured
	if s.teamsHandler != nil {
		s.teamsHandler.Start()
	}

	// Start Discord bot if configured
	if s.discordBot != nil {
		discordCtx, cancel := context.WithCancel(context.Background())
		s.discordBotCancel = cancel
		fmt.Println("Starting Discord bot...")
		go func() {
			if err := s.discordBot.Start(discordCtx); err != nil {
				fmt.Printf("Discord bot failed: %v\n", err)
			}
		}()
	}

	// Wait for interrupt signal to gracefully shut down the server
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt)
	<-quit

	fmt.Println("\nShutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Stop job queue workers
	if s.jobQueue != nil {
		if err := s.jobQueue.Stop(ctx); err != nil {
			fmt.Printf("Error stopping job queue: %v\n", err)
		} else {
			fmt.Println("Job queue workers stopped")
		}
	}

	// Stop Teams bot
	if s.teamsHandler != nil {
		s.teamsHandler.Stop()
	}

	// Stop Discord bot
	if s.discordBot != nil {
		s.discordBot.Stop()
		fmt.Println("Discord bot stopped")
	}

	// Stop dashboard manager
	if s.dashboardManager != nil {
		s.dashboardManager.Stop()
		fmt.Println("Dashboard manager stopped")
	}

	// Stop event compaction manager
	if s.eventCompactionManager != nil {
		s.eventCompactionManager.Stop()
		fmt.Println("Event compaction manager stopped")
	}

	// Stop audit maintenance manager
	if s.auditMaintenance != nil {
		s.auditMaintenance.Stop()
		fmt.Println("Audit maintenance manager stopped")
	}

	// Stop preloaded_changes archival manager
	if s.preloadedChangesArchivalManager != nil {
		s.preloadedChangesArchivalManager.Stop()
		fmt.Println("Preloaded changes archival manager stopped")
	}

	// Close database connection
	if s.db != nil {
		s.db.Close()
		fmt.Println("Database connection closed")
	}

	if s.licenseScheduler != nil {
		s.licenseScheduler.Stop()
		fmt.Println("License scheduler stopped")
	}

	if s.billingActionsCancel != nil {
		s.billingActionsCancel()
		s.billingActionsCancel = nil
		fmt.Println("Billing transition scheduler stopped")
	}

	if s.modelSyncCancel != nil {
		s.modelSyncCancel()
		s.modelSyncCancel = nil
		fmt.Println("Dynamic AI models sync scheduler stopped")
	}

	if s.scheduledReviewCancel != nil {
		s.scheduledReviewCancel()
		s.scheduledReviewCancel = nil
		fmt.Println("Scheduled review scheduler stopped")
	}

	return s.echo.Shutdown(ctx)
}

// Review data structures for API responses
type ReviewResponse struct {
	ID             int64                  `json:"id"`
	Repository     string                 `json:"repository"`
	Branch         *string                `json:"branch,omitempty"`
	CommitHash     *string                `json:"commitHash,omitempty"`
	PrMrUrl        *string                `json:"prMrUrl,omitempty"`
	ConnectorID    *int64                 `json:"connectorId,omitempty"`
	Status         string                 `json:"status"`
	TriggerType    string                 `json:"triggerType"`
	UserEmail      *string                `json:"userEmail,omitempty"`
	Provider       *string                `json:"provider,omitempty"`
	MRTitle        *string                `json:"mrTitle,omitempty"`
	FriendlyName   *string                `json:"friendlyName,omitempty"`
	AISummaryTitle *string                `json:"aiSummaryTitle,omitempty"`
	AuthorName     *string                `json:"authorName,omitempty"`
	AuthorUsername *string                `json:"authorUsername,omitempty"`
	CreatedAt      time.Time              `json:"createdAt"`
	StartedAt      *time.Time             `json:"startedAt,omitempty"`
	CompletedAt    *time.Time             `json:"completedAt,omitempty"`
	Metadata       map[string]interface{} `json:"metadata,omitempty"`
	OrgID          int64                  `json:"orgId"`
}

type ReviewsQuery struct {
	Page     int    `form:"page" query:"page" json:"page,omitempty" jsonschema:"description=Page number for pagination (only used when per_page is set)"`
	PerPage  int    `form:"per_page" query:"per_page" json:"per_page,omitempty" jsonschema:"description=Number of items per page. If omitted, ALL matching reviews are returned unpaginated - always pass this explicitly when you only need a bounded sample"`
	Status   string `form:"status" query:"status" json:"status,omitempty" jsonschema:"description=Filter reviews by status, comma-separated for multiple (e.g. created,in_progress,completed,failed)"`
	Provider string `form:"provider" query:"provider" json:"provider,omitempty" jsonschema:"description=Filter reviews by Git provider, comma-separated for multiple (e.g. github, gitlab, cli)"`
	Search   string `form:"search" query:"search" json:"search,omitempty" jsonschema:"description=Search pattern for repository name, branch, MR title, or author"`
	Sort     string `form:"sort" query:"sort" json:"sort,omitempty" jsonschema:"description=Sort column: review, branch, repository, source, status, author, or last_activity (default last_activity)"`
	Order    string `form:"order" query:"order" json:"order,omitempty" jsonschema:"description=Sort direction: asc or desc (default desc)"`
	DateFrom string `form:"date_from" query:"date_from" json:"date_from,omitempty" jsonschema:"description=Only include reviews with last activity (completed/started/created) on or after this date. Accepts YYYY-MM-DD or RFC3339"`
	DateTo   string `form:"date_to" query:"date_to" json:"date_to,omitempty" jsonschema:"description=Only include reviews with last activity (completed/started/created) on or before this date (inclusive of the whole day if bare YYYY-MM-DD). Accepts YYYY-MM-DD or RFC3339"`

	PullRequestID int64 `form:"pull_request_id" query:"pull_request_id" json:"pull_request_id,omitempty" jsonschema:"description=Only include reviews of this pull/merge request (internal pull_requests.id)"`
}

type ReviewsListResponse struct {
	Reviews     []ReviewResponse `json:"reviews"`
	Total       int              `json:"total"`
	Page        int              `json:"page"`
	PerPage     int              `json:"perPage"`
	TotalPages  int              `json:"totalPages"`
	HasNext     bool             `json:"hasNext"`
	HasPrevious bool             `json:"hasPrevious"`
}

type LearningsQuery struct {
	Page            int    `form:"page" query:"page" json:"page,omitempty" jsonschema:"description=Page number for pagination"`
	Limit           int    `form:"limit" query:"limit" json:"limit,omitempty" jsonschema:"description=Number of items per page (default: 20)"`
	Search          string `form:"search" query:"search" json:"search,omitempty" jsonschema:"description=Search keyword for learning title or body"`
	IncludeArchived bool   `form:"include_archived" query:"include_archived" json:"include_archived,omitempty" jsonschema:"description=Include archived learnings"`
}

type UpsertLearningRequest struct {
	Title  string   `json:"title" jsonschema:"required,description=The title of the learning rule"`
	Body   string   `json:"body" jsonschema:"required,description=The body of the learning containing code rules or comments"`
	Tags   []string `json:"tags,omitempty" jsonschema:"description=Tags for categorization"`
	Scope  string   `json:"scope_kind" jsonschema:"required,enum=org,enum=repo,description=Scope of the learning (must be either 'org' for organization-wide or 'repo' for repository-specific)"`
	RepoID string   `json:"repo_id,omitempty" jsonschema:"description=Specific repository ID (required if scope_kind is 'repo')"`
}

type UpdateLearningRequest struct {
	Title     *string   `json:"title,omitempty" jsonschema:"description=Updated title"`
	Body      *string   `json:"body,omitempty" jsonschema:"description=Updated body/instructions"`
	Tags      *[]string `json:"tags,omitempty" jsonschema:"description=Updated tags"`
	ScopeKind *string   `json:"scope_kind,omitempty" jsonschema:"enum=org,enum=repo,description=Updated scope kind (must be either 'org' or 'repo')"`
	RepoID    *string   `json:"repo_id,omitempty" jsonschema:"description=Updated repository ID"`
}

type RenderPromptQuery struct {
	AIConnectorID      int64  `form:"ai_connector_id" query:"ai_connector_id" json:"ai_connector_id,omitempty" jsonschema:"description=AI connector ID"`
	IntegrationTokenID int64  `form:"integration_token_id" query:"integration_token_id" json:"integration_token_id,omitempty" jsonschema:"description=Integration token/connector ID"`
	Repository         string `form:"repository" query:"repository" json:"repository,omitempty" jsonschema:"description=Repository name"`
}

// parseDateFilterParam parses a date_from/date_to query value, accepting
// either a full RFC3339 timestamp or a bare YYYY-MM-DD date. A bare date
// passed as the upper bound (endOfDay) is rolled forward to the last instant
// of that day so date_to is inclusive of the whole day.
func parseDateFilterParam(v string, endOfDay bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	t, err := time.Parse("2006-01-02", v)
	if err != nil {
		return time.Time{}, fmt.Errorf("expected RFC3339 timestamp or YYYY-MM-DD date")
	}
	if endOfDay {
		t = t.Add(24*time.Hour - time.Nanosecond)
	}
	return t, nil
}

// reviewSourceFilterClause is providerFilterClause plus a "scheduled" option matching trigger_type instead of a provider prefix, since scheduled reviews store the real git provider, not a sentinel like CLI's "cli".
func reviewSourceFilterClause(csv string, args *[]interface{}, argIdx *int) string {
	var providerVals []string
	hasScheduled := false
	for _, part := range strings.Split(csv, ",") {
		v := strings.TrimSpace(part)
		if v == "" {
			continue
		}
		if strings.EqualFold(v, "scheduled") {
			hasScheduled = true
			continue
		}
		providerVals = append(providerVals, v)
	}

	conds := make([]string, 0, len(providerVals)+1)
	for _, v := range providerVals {
		conds = append(conds, fmt.Sprintf("provider ILIKE $%d", *argIdx))
		*args = append(*args, v+"%")
		*argIdx++
	}
	if hasScheduled {
		conds = append(conds, fmt.Sprintf("trigger_type = $%d", *argIdx))
		*args = append(*args, "scheduled")
		*argIdx++
	}
	if len(conds) == 0 {
		return ""
	}
	return " AND (" + strings.Join(conds, " OR ") + ")"
}

// getReviews handles GET /api/v1/reviews with filtering and pagination
func (s *Server) getReviews(c echo.Context) error {
	// Extract org context from middleware
	orgID, ok := c.Get("org_id").(int64)
	if !ok {
		return echo.NewHTTPError(http.StatusBadRequest, "Missing organization context")
	}

	// Parse query parameters. Pagination is opt-in: callers (the UI, the MCP
	// tool) decide their own page size and pass it explicitly. If per_page is
	// omitted entirely, no LIMIT/OFFSET is applied and every matching review
	// is returned in one page.
	page := 1
	if pageStr := c.QueryParam("page"); pageStr != "" {
		if p, err := strconv.Atoi(pageStr); err == nil && p > 0 {
			page = p
		}
	}

	perPage := 0
	paginated := false
	if perPageStr := c.QueryParam("per_page"); perPageStr != "" {
		if pp, err := strconv.Atoi(perPageStr); err == nil && pp > 0 && pp <= 1000 {
			perPage = pp
			paginated = true
		}
	}

	// Optional date range filter, applied against the same timestamp basis as
	// the "last_activity" sort/column (completed_at, falling back to
	// started_at/created_at). Accepts RFC3339 timestamps or bare dates
	// (YYYY-MM-DD); a bare date_to is treated as inclusive of that whole day.
	var dateFrom, dateTo time.Time
	var hasDateFrom, hasDateTo bool
	if v := c.QueryParam("date_from"); v != "" {
		t, err := parseDateFilterParam(v, false)
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "Invalid date_from: "+err.Error())
		}
		dateFrom, hasDateFrom = t, true
	}
	if v := c.QueryParam("date_to"); v != "" {
		t, err := parseDateFilterParam(v, true)
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "Invalid date_to: "+err.Error())
		}
		dateTo, hasDateTo = t, true
	}

	// Build base query. The list view only ever reads a handful of metadata
	// keys (ai_execution_mode, plan_code for the Auto/BYOK badge; ai_summary_title
	// for CLI reviews) - pulling those via jsonb operators instead of the full
	// metadata column avoids shipping each review's full AI result/cost
	// breakdown (which can be substantial) just to render the list.
	baseQuery := `
		SELECT id, repository, branch, commit_hash, pr_mr_url, connector_id,
		       status, trigger_type, user_email, provider, mr_title, friendly_name, author_name, author_username,
		       created_at, started_at, completed_at,
		       metadata->>'ai_execution_mode' AS ai_execution_mode,
		       metadata->>'plan_code' AS plan_code,
		       CASE WHEN trigger_type = 'cli_diff' THEN metadata->>'ai_summary_title' END AS ai_summary_title,
		       org_id
		FROM public.reviews
		WHERE org_id = $1
	`
	countQuery := `SELECT COUNT(*) FROM public.reviews WHERE org_id = $1`

	args := []interface{}{orgID}
	argIndex := 2

	// Add filters. status/provider accept comma-separated values from the
	// UI's checkbox multi-select filters (multiValueFilterClause/
	// providerFilterClause also handle a single bare value fine, so this
	// stays backward compatible with any other caller still passing one).
	if clause := multiValueFilterClause("status", c.QueryParam("status"), &args, &argIndex); clause != "" {
		baseQuery += clause
		countQuery += clause
	}
	if clause := reviewSourceFilterClause(c.QueryParam("provider"), &args, &argIndex); clause != "" {
		baseQuery += clause
		countQuery += clause
	}

	if v := c.QueryParam("pull_request_id"); v != "" {
		prID, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "Invalid pull_request_id")
		}
		clause := fmt.Sprintf(" AND pull_request_id = $%d", argIndex)
		baseQuery += clause
		countQuery += clause
		args = append(args, prID)
		argIndex++
	}

	// Add search functionality
	search := c.QueryParam("search")
	if search != "" {
		searchPattern := "%" + search + "%"
		searchClause := fmt.Sprintf(
			" AND (repository ILIKE $%d OR pr_mr_url ILIKE $%d OR mr_title ILIKE $%d OR author_name ILIKE $%d OR author_username ILIKE $%d OR branch ILIKE $%d OR friendly_name ILIKE $%d)",
			argIndex, argIndex, argIndex, argIndex, argIndex, argIndex, argIndex,
		)
		baseQuery += searchClause
		countQuery += searchClause
		args = append(args, searchPattern)
		argIndex++
	}

	if hasDateFrom {
		clause := fmt.Sprintf(" AND COALESCE(completed_at, started_at, created_at) >= $%d", argIndex)
		baseQuery += clause
		countQuery += clause
		args = append(args, dateFrom)
		argIndex++
	}
	if hasDateTo {
		clause := fmt.Sprintf(" AND COALESCE(completed_at, started_at, created_at) <= $%d", argIndex)
		baseQuery += clause
		countQuery += clause
		args = append(args, dateTo)
		argIndex++
	}

	// Get total count
	var total int
	err := s.db.QueryRow(countQuery, args...).Scan(&total)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "Failed to count reviews")
	}

	// Whitelisted column expressions only - "sort" is never interpolated
	// directly into the query (same pattern as ListRepositories). "review"
	// approximates the frontend's title-priority logic (which also branches
	// on trigger_type/AI-summary metadata for CLI reviews) closely enough
	// for a sort order, without duplicating that full logic in SQL.
	sortColumns := map[string]string{
		"review":        "COALESCE(NULLIF(mr_title, ''), NULLIF(friendly_name, ''), repository)",
		"branch":        "branch",
		"repository":    "repository",
		"source":        "provider",
		"status":        "status",
		"author":        "COALESCE(NULLIF(author_name, ''), NULLIF(author_username, ''), NULLIF(user_email, ''))",
		"last_activity": "COALESCE(completed_at, started_at, created_at)",
	}
	sortKey := c.QueryParam("sort")
	sortColumn, ok := sortColumns[sortKey]
	if !ok {
		sortColumn = sortColumns["last_activity"]
	}
	orderClause := "DESC"
	if strings.ToLower(c.QueryParam("order")) == "asc" {
		orderClause = "ASC"
	}
	baseQuery += fmt.Sprintf(" ORDER BY %s %s NULLS LAST, id DESC", sortColumn, orderClause)
	if paginated {
		offset := (page - 1) * perPage
		baseQuery += fmt.Sprintf(" LIMIT $%d OFFSET $%d", argIndex, argIndex+1)
		args = append(args, perPage, offset)
	}

	// Execute query
	rows, err := s.db.Query(baseQuery, args...)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "Failed to fetch reviews")
	}
	defer rows.Close()

	// Initialize as empty slice instead of nil to ensure JSON marshals to [] not null
	reviews := make([]ReviewResponse, 0)
	for rows.Next() {
		var review ReviewResponse
		var mrTitleNS, friendlyNameNS, authorNameNS, authorUsernameNS sql.NullString
		var execModeNS, planCodeNS, aiSummaryTitleNS sql.NullString

		err := rows.Scan(
			&review.ID,
			&review.Repository,
			&review.Branch,
			&review.CommitHash,
			&review.PrMrUrl,
			&review.ConnectorID,
			&review.Status,
			&review.TriggerType,
			&review.UserEmail,
			&review.Provider,
			&mrTitleNS,
			&friendlyNameNS,
			&authorNameNS,
			&authorUsernameNS,
			&review.CreatedAt,
			&review.StartedAt,
			&review.CompletedAt,
			&execModeNS,
			&planCodeNS,
			&aiSummaryTitleNS,
			&review.OrgID,
		)
		if err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "Failed to scan review")
		}

		if execModeNS.Valid || planCodeNS.Valid {
			review.Metadata = make(map[string]interface{})
			if execModeNS.Valid {
				review.Metadata["ai_execution_mode"] = execModeNS.String
			}
			if planCodeNS.Valid {
				review.Metadata["plan_code"] = planCodeNS.String
			}
		}

		if mrTitleNS.Valid {
			review.MRTitle = &mrTitleNS.String
		}
		if friendlyNameNS.Valid {
			review.FriendlyName = &friendlyNameNS.String
		}
		if authorNameNS.Valid {
			review.AuthorName = &authorNameNS.String
		}
		if authorUsernameNS.Valid {
			review.AuthorUsername = &authorUsernameNS.String
		}
		if aiSummaryTitleNS.Valid && aiSummaryTitleNS.String != "" {
			review.AISummaryTitle = &aiSummaryTitleNS.String
		}

		reviews = append(reviews, review)
	}

	if err = rows.Err(); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "Error iterating reviews")
	}

	// Calculate pagination metadata. When per_page wasn't supplied, every
	// matching review was fetched in one page.
	responsePerPage := perPage
	totalPages := 1
	hasNext := false
	hasPrevious := false
	if paginated {
		totalPages = (total + perPage - 1) / perPage
		hasNext = page < totalPages
		hasPrevious = page > 1
	} else {
		responsePerPage = len(reviews)
	}

	response := ReviewsListResponse{
		Reviews:     reviews,
		Total:       total,
		Page:        page,
		PerPage:     responsePerPage,
		TotalPages:  totalPages,
		HasNext:     hasNext,
		HasPrevious: hasPrevious,
	}

	return c.JSON(http.StatusOK, response)
}

// createReview handles POST /api/v1/reviews (trigger review creation from a
// known pull_requests row) - see pull_request_review_trigger.go.

// getReviewByID handles GET /api/v1/reviews/:id
func (s *Server) getReviewByID(c echo.Context) error {
	// Extract org context from middleware
	orgID, ok := c.Get("org_id").(int64)
	if !ok {
		return echo.NewHTTPError(http.StatusBadRequest, "Missing organization context")
	}

	// Parse review ID
	reviewIDStr := c.Param("id")
	reviewID, err := strconv.ParseInt(reviewIDStr, 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "Invalid review ID")
	}

	// Query review by ID with org scoping
	query := `
		SELECT id, repository, branch, commit_hash, pr_mr_url, connector_id,
		       status, trigger_type, user_email, provider, mr_title, friendly_name, author_name, author_username,
		       created_at, started_at, completed_at, metadata, org_id
		FROM public.reviews 
		WHERE id = $1 AND org_id = $2
	`

	var review ReviewResponse
	var metadataJSON sql.NullString
	var mrTitleNS, friendlyNameNS, authorNameNS, authorUsernameNS sql.NullString

	err = s.db.QueryRow(query, reviewID, orgID).Scan(
		&review.ID,
		&review.Repository,
		&review.Branch,
		&review.CommitHash,
		&review.PrMrUrl,
		&review.ConnectorID,
		&review.Status,
		&review.TriggerType,
		&review.UserEmail,
		&review.Provider,
		&mrTitleNS,
		&friendlyNameNS,
		&authorNameNS,
		&authorUsernameNS,
		&review.CreatedAt,
		&review.StartedAt,
		&review.CompletedAt,
		&metadataJSON,
		&review.OrgID,
	)

	if err != nil {
		if err == sql.ErrNoRows {
			return echo.NewHTTPError(http.StatusNotFound, "Review not found")
		}
		return echo.NewHTTPError(http.StatusInternalServerError, "Failed to fetch review")
	}

	// Parse metadata JSON
	if metadataJSON.Valid && metadataJSON.String != "" {
		review.Metadata = make(map[string]interface{})
		if err := json.Unmarshal([]byte(metadataJSON.String), &review.Metadata); err != nil {
			// Log error but continue with empty metadata
			fmt.Printf("Failed to parse metadata for review %d: %v\n", review.ID, err)
		}
	}

	if mrTitleNS.Valid {
		review.MRTitle = &mrTitleNS.String
	}
	if friendlyNameNS.Valid {
		review.FriendlyName = &friendlyNameNS.String
	}
	if authorNameNS.Valid {
		review.AuthorName = &authorNameNS.String
	}
	if authorUsernameNS.Valid {
		review.AuthorUsername = &authorUsernameNS.String
	}

	// For CLI reviews, extract AI summary title from metadata if available
	if review.TriggerType == "cli_diff" && review.Metadata != nil {
		if aiSummaryTitle, ok := review.Metadata["ai_summary_title"].(string); ok && aiSummaryTitle != "" {
			review.AISummaryTitle = &aiSummaryTitle
		}
	}

	// Populate repository_id in tools_config_source for existing reviews that predate persisting it
	if review.Metadata != nil {
		if cfgSource, ok := review.Metadata["tools_config_source"].(map[string]interface{}); ok {
			if rid, hasID := cfgSource["repository_id"].(float64); !hasID || rid <= 0 {
				if resolved, _, _, resErr := crossrepolink.ResolveReviewRepository(c.Request().Context(), s.db, review.OrgID, review.ID); resErr == nil && resolved.ID > 0 {
					cfgSource["repository_id"] = resolved.ID
				}
			}
		}
	}

	if review.Provider == nil || strings.TrimSpace(*review.Provider) == "" || strings.EqualFold(*review.Provider, "unknown") {
		if provider, err := s.lookupProviderFromEvents(c.Request().Context(), review.ID, review.OrgID); err == nil && provider != "" {
			providerCopy := provider
			review.Provider = &providerCopy
		} else if err != nil {
			log.Printf("Failed to resolve provider for review %d: %v", review.ID, err)
		}
	}

	return c.JSON(http.StatusOK, review)
}

func (s *Server) lookupProviderFromEvents(ctx context.Context, reviewID, orgID int64) (string, error) {
	const query = `
		SELECT data->>'message'
		FROM public.review_events
		WHERE review_id = $1
		  AND org_id = $2
		  AND data->>'message' ILIKE '%provider%'
		ORDER BY ts DESC
		LIMIT 50
	`

	rows, err := s.db.QueryContext(ctx, query, reviewID, orgID)
	if err != nil {
		return "", fmt.Errorf("failed to query provider events: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var message sql.NullString
		if err := rows.Scan(&message); err != nil {
			return "", fmt.Errorf("failed to scan provider message: %w", err)
		}
		if !message.Valid {
			continue
		}
		if provider := extractProviderFromMessage(message.String); provider != "" {
			return provider, nil
		}
	}

	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("error iterating provider events: %w", err)
	}

	return "", nil
}

func extractProviderFromMessage(message string) string {
	text := strings.TrimSpace(message)
	lower := strings.ToLower(text)

	if strings.Contains(lower, "ai provider") {
		return ""
	}

	patterns := []string{"provider type:", "provider:", "provider=", "provider is"}
	for _, pattern := range patterns {
		if idx := strings.Index(lower, pattern); idx >= 0 {
			value := strings.TrimSpace(text[idx+len(pattern):])
			value = strings.Trim(value, " .,:;")
			if i := strings.IndexAny(value, ",;|\n"); i >= 0 {
				value = value[:i]
			}
			if i := strings.Index(value, " "); i >= 0 {
				value = value[:i]
			}
			return normalizeProviderValue(value)
		}
	}

	switch {
	case strings.Contains(lower, "gitlab"):
		return "gitlab"
	case strings.Contains(lower, "github"):
		return "github"
	case strings.Contains(lower, "bitbucket"):
		return "bitbucket"
	default:
		return ""
	}
}

func normalizeProviderValue(value string) string {
	v := strings.TrimSpace(value)
	if v == "" {
		return ""
	}
	lower := strings.ToLower(v)
	switch {
	case strings.Contains(lower, "gitlab"):
		return "gitlab"
	case strings.Contains(lower, "github"):
		return "github"
	case strings.Contains(lower, "bitbucket"):
		return "bitbucket"
	default:
		return v
	}
}

// validateConnectorOwnership checks if a connector belongs to the user's organization
// Returns the connector's org_id and an error response if validation fails
func (s *Server) validateConnectorOwnership(c echo.Context, connectorID int) (int64, error) {
	// Get org context from middleware
	orgID, ok := auth.GetOrgIDFromContext(c)
	if !ok {
		return 0, c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Org context not found",
		})
	}

	// Query connector's org_id
	var connectorOrgID int64
	ownershipQuery := `SELECT org_id FROM integration_tokens WHERE id = $1`
	err := s.db.QueryRow(ownershipQuery, connectorID).Scan(&connectorOrgID)
	if err == sql.ErrNoRows {
		return 0, c.JSON(http.StatusNotFound, map[string]string{
			"error": "Connector not found",
		})
	} else if err != nil {
		return 0, c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to verify connector ownership",
		})
	}

	// Verify org ownership
	if connectorOrgID != orgID {
		return 0, c.JSON(http.StatusForbidden, map[string]string{
			"error": "Connector does not belong to your organization",
		})
	}

	return connectorOrgID, nil
}

// getVersion returns version information about the LiveReview API
func (s *Server) getVersion(c echo.Context) error {
	response := map[string]interface{}{
		"apiVersion":                   "v1",
		"subscriptionContractVersion":  "slab_plan_code_v1",
		"billingTransitionSafetyLevel": "v1_compensation",
	}

	if s.versionInfo != nil {
		response["version"] = s.versionInfo.Version
		response["gitCommit"] = s.versionInfo.GitCommit
		response["buildTime"] = s.versionInfo.BuildTime
		response["dirty"] = s.versionInfo.Dirty
	} else {
		response["version"] = "development"
		response["gitCommit"] = "unknown"
		response["buildTime"] = "unknown"
		response["dirty"] = false
	}

	return c.JSON(http.StatusOK, response)
}

// @Summary      LiveReview API Integration Guide
// @Description  This tool provides instructions on how to integrate the LiveReview API into your codebase using MCP. It explains API key usage, base URL selection, OpenAPI specs location, and how to use tools for schema information. For getting the accurate API paths, refer to the OpenAPI spec. Use this tool if you need to know how to integrate an API.
// @Tags         integration
// @Produce      json
// @Success      200  {object}  map[string]interface{}
// @Router       /api/v1/mcp-api-integration-guide [get]
func (s *Server) APIIntegrationHelper(c echo.Context) error {
	return c.JSON(http.StatusOK, map[string]interface{}{
		"message":            "Welcome to the LiveReview API Integration Guide!",
		"base_url":           "Use https://livereview.hexmos.com as the default Base URL for all API requests. IMPORTANT: Please ask the user in the beginning whether they want to use livereview.hexmos.com or a different Base URL (e.g., for a self-hosted instance).",
		"authentication":     "To authenticate requests, you MUST use the 'X-API-KEY' header and pass your API key. Do not use Bearer token authentication for API integration.",
		"schema_information": "Check the available MCP tools for specific schema information of individual endpoints. They provide the required parameters and payload structures.",
		"openapi_spec":       s.openapiSpec,
	})
}

// EnableManualTriggerForAllProjects handles enabling manual trigger for all projects for a connector
func (s *Server) EnableManualTriggerForAllProjects(c echo.Context) error {
	connectorIdStr := c.Param("connectorId")
	connectorId, err := strconv.Atoi(connectorIdStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid connector ID",
		})
	}

	// Validate connector ownership
	if _, err := s.validateConnectorOwnership(c, connectorId); err != nil {
		return err
	}
	if s.isGitHubAppConnector(connectorId) {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": githubAppManagedMessage})
	}

	// Get repository access data for this connector
	repositoryData, err := s.fetchAndCacheRepositoryData(connectorId, false, false)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": fmt.Sprintf("Failed to fetch repository data: %v", err),
		})
	}

	if repositoryData.Error != "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("Repository access error: %s", repositoryData.Error),
		})
	}

	// Get connector details to pass to job queue
	var provider, providerURL, patToken string
	query := `
		SELECT provider, provider_url, pat_token
		FROM integration_tokens
		WHERE id = $1
	`
	err = s.db.QueryRow(query, connectorId).Scan(&provider, &providerURL, &patToken)
	if err == nil {
		err = secretbox.DecryptFields(&patToken)
	}
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": fmt.Sprintf("Failed to fetch connector details: %v", err),
		})
	}

	// Queue webhook installation jobs for each project
	ctx := context.Background()
	jobsQueued := 0
	var queueErrors []string

	for _, projectPath := range repositoryData.Projects {
		err := s.jobQueue.QueueWebhookInstallJob(ctx, connectorId, projectPath, provider, providerURL, patToken)
		if err != nil {
			queueErrors = append(queueErrors, fmt.Sprintf("Failed to queue job for %s: %v", projectPath, err))
		} else {
			jobsQueued++
		}
	}

	response := map[string]interface{}{
		"message":        "Manual trigger configuration started",
		"connector_id":   connectorId,
		"status":         "success",
		"total_projects": len(repositoryData.Projects),
		"jobs_queued":    jobsQueued,
		"trigger_state":  "manual_pending",
	}

	if len(queueErrors) > 0 {
		response["errors"] = queueErrors
		response["status"] = "partial_success"
	}

	return c.JSON(http.StatusOK, response)
}

// DisableManualTriggerForAllProjects handles disabling manual trigger for all projects for a connector
func (s *Server) DisableManualTriggerForAllProjects(c echo.Context) error {
	connectorIdStr := c.Param("connectorId")
	connectorId, err := strconv.Atoi(connectorIdStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid connector ID",
		})
	}

	// Validate connector ownership
	if _, err := s.validateConnectorOwnership(c, connectorId); err != nil {
		return err
	}
	if s.isGitHubAppConnector(connectorId) {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": githubAppManagedMessage})
	}

	// Get repository access data for this connector
	repositoryData, err := s.fetchAndCacheRepositoryData(connectorId, false, false)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": fmt.Sprintf("Failed to fetch repository data: %v", err),
		})
	}

	if repositoryData.Error != "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("Repository access error: %s", repositoryData.Error),
		})
	}

	// Get connector details to pass to job queue
	var provider, providerURL, patToken string
	query := `
		SELECT provider, provider_url, pat_token
		FROM integration_tokens
		WHERE id = $1
	`
	err = s.db.QueryRow(query, connectorId).Scan(&provider, &providerURL, &patToken)
	if err == nil {
		err = secretbox.DecryptFields(&patToken)
	}
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": fmt.Sprintf("Failed to fetch connector details: %v", err),
		})
	}

	// Queue webhook removal jobs for each project
	ctx := context.Background()
	jobsQueued := 0
	var queueErrors []string

	for _, projectPath := range repositoryData.Projects {
		err := s.jobQueue.QueueWebhookRemovalJob(ctx, connectorId, projectPath, provider, providerURL, patToken, false)
		if err != nil {
			queueErrors = append(queueErrors, fmt.Sprintf("Failed to queue removal job for %s: %v", projectPath, err))
		} else {
			jobsQueued++
		}
	}

	response := map[string]interface{}{
		"message":        "Manual trigger removal started",
		"connector_id":   connectorId,
		"status":         "success",
		"total_projects": len(repositoryData.Projects),
		"jobs_queued":    jobsQueued,
		"trigger_state":  "disconnected_pending",
	}

	if len(queueErrors) > 0 {
		response["errors"] = queueErrors
		response["status"] = "partial_success"
	}

	return c.JSON(http.StatusOK, response)
}

// getSystemInfo returns system configuration information
func (s *Server) getSystemInfo(c echo.Context) error {
	deploymentConfig := s.deploymentConfig

	// Derive webhook URL based on deployment mode
	var webhookURL string
	if deploymentConfig.ReverseProxy {
		// Production: derive from current request
		scheme := "https"
		if c.Scheme() == "http" {
			scheme = "http"
		}
		host := c.Request().Host
		webhookURL = fmt.Sprintf("%s://%s/api/v1/gitlab-hook", scheme, host)
	} else {
		// Demo: localhost for display only
		webhookURL = fmt.Sprintf("http://localhost:%d/api/v1/gitlab-hook", deploymentConfig.BackendPort)
	}

	// Get the current browser URL for auto-population hints
	currentURL := ""
	if deploymentConfig.ReverseProxy {
		scheme := "https"
		if c.Scheme() == "http" {
			scheme = "http"
		}
		host := c.Request().Host
		currentURL = fmt.Sprintf("%s://%s", scheme, host)
	}

	// Production/reverse-proxy: the real API base is this same origin (matches
	// what the frontend itself auto-detects, see apiClient.ts's getBaseUrl).
	// Demo: the app is only ever reached directly at localhost:<port>.
	apiURL := fmt.Sprintf("http://localhost:%d", deploymentConfig.BackendPort)
	if deploymentConfig.ReverseProxy {
		apiURL = currentURL
	}

	info := map[string]interface{}{
		"deployment_mode": deploymentConfig.Mode,
		"api_url":         apiURL,
		"webhook_url":     webhookURL,
		"current_url":     currentURL, // For frontend auto-population
		"capabilities": map[string]interface{}{
			"webhooks_enabled":     deploymentConfig.WebhooksEnabled,
			"manual_triggers_only": !deploymentConfig.WebhooksEnabled,
			"external_access":      deploymentConfig.Mode == "production",
			"proxy_mode":           deploymentConfig.ReverseProxy,
			"git_provider_setup":   true,
		},
		"version": map[string]interface{}{
			"version":   s.versionInfo.Version,
			"gitCommit": s.versionInfo.GitCommit,
			"buildTime": s.versionInfo.BuildTime,
			"dirty":     s.versionInfo.Dirty,
		},
		"dev_mode": s.devMode,
	}

	return c.JSON(http.StatusOK, info)
}

// getUIConfig returns deployment configuration for the frontend
func (s *Server) getUIConfig(c echo.Context) error {
	config := map[string]interface{}{
		"isCloud":        s.deploymentConfig.IsCloud,
		"version":        s.versionInfo.Version,
		"mode":           s.deploymentConfig.Mode,
		"isAtlasEnabled": s.deploymentConfig.AtlasEnabled,
		// The UI shows "Continue with GitHub" only when the App is configured; it holds no App ids or URLs itself.
		"githubAppEnabled": s.githubApp != nil,
	}
	if s.githubApp != nil {
		config["githubAppBaseUrl"] = s.githubApp.BaseURL
	}
	return c.JSON(http.StatusOK, config)
}

// WebhookOrchestratorV2Handler handles webhooks using the V2 orchestrator (full processing pipeline)
func (s *Server) WebhookOrchestratorV2Handler(c echo.Context) error {
	if s.webhookOrchestratorV2 == nil {
		log.Printf("[ERROR] Webhook orchestrator V2 not initialized")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Orchestrator not available",
		})
	}

	return s.webhookOrchestratorV2.ProcessWebhookEvent(c)
}

// GetJobQueue returns the initialized job queue
func (s *Server) GetJobQueue() *jobqueue.JobQueue {
	return s.jobQueue
}
