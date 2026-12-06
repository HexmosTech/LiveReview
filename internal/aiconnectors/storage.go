package aiconnectors

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"time"

	storageaiconnectors "github.com/livereview/storage/aiconnectors"
	"github.com/rs/zerolog/log"
)

// ConnectorRecord represents a connector record in the database
type ConnectorRecord struct {
	ID             int64          `json:"id"`
	ProviderName   string         `json:"provider_name"` // Maps to provider_name in DB
	Provider       Provider       `json:"provider"`      // For internal use, derived from ProviderName
	Role           string         `json:"role"`
	ApiKey         string         `json:"api_key"`
	ConnectorName  string         `json:"connector_name"`    // Maps to connector_name in DB
	BaseURL        sql.NullString `json:"base_url"`          // Base URL for providers like Ollama
	SelectedModel  sql.NullString `json:"selected_model"`    // Selected model for the connector
	GCPProjectID   sql.NullString `json:"gcp_project_id"`    // GCP project ID for Gemini Enterprise
	GCPLocation    sql.NullString `json:"gcp_location"`      // GCP region/location for Gemini Enterprise
	AWSAccessKeyID sql.NullString `json:"aws_access_key_id"` // AWS Access Key ID for Bedrock
	AWSRegion      sql.NullString `json:"aws_region"`        // AWS region for Bedrock
	DisplayOrder   int            `json:"display_order"`
	OrgID          int64          `json:"org_id"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`

	// Additional fields for internal use (not stored in the table directly)
	Model         string `json:"-"`
	Configuration string `json:"-"`
	IsActive      bool   `json:"-"`
}

// Storage provides methods to store and retrieve connectors
type Storage struct {
	store *storageaiconnectors.ConnectorStore
	db    *sql.DB
}

// NewStorage creates a new storage instance
func NewStorage(db *sql.DB) *Storage {
	return &Storage{
		store: storageaiconnectors.NewConnectorStore(db),
		db:    db,
	}
}

// CreateConnector creates a new connector in the database
func (s *Storage) CreateConnector(ctx context.Context, orgID int64, connector *ConnectorRecord) error {
	query := `
	INSERT INTO ai_connectors (
		provider_name, role, api_key, connector_name, base_url, selected_model, gcp_project_id, gcp_location, aws_access_key_id, aws_region, display_order, org_id,
		created_at, updated_at
	) VALUES (
		$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12,
		NOW(), NOW()
	) RETURNING id, created_at, updated_at
	`

	// Debug logging to see what display_order is being inserted
	log.Debug().
		Str("provider_name", connector.ProviderName).
		Str("connector_name", connector.ConnectorName).
		Int("display_order", connector.DisplayOrder).
		Msg("Inserting connector with display_order")

	// Convert string values to sql.NullString for database insertion
	var baseURL, selectedModel interface{}
	if connector.BaseURL.Valid && connector.BaseURL.String != "" {
		baseURL = connector.BaseURL.String
	} else {
		baseURL = nil
	}

	if connector.SelectedModel.Valid && connector.SelectedModel.String != "" {
		selectedModel = connector.SelectedModel.String
	} else {
		selectedModel = nil
	}

	var gcpProjectID, gcpLocation interface{}
	if connector.GCPProjectID.Valid && connector.GCPProjectID.String != "" {
		gcpProjectID = connector.GCPProjectID.String
	} else {
		gcpProjectID = nil
	}

	if connector.GCPLocation.Valid && connector.GCPLocation.String != "" {
		gcpLocation = connector.GCPLocation.String
	} else {
		gcpLocation = nil
	}

	var awsAccessKeyID, awsRegion interface{}
	if connector.AWSAccessKeyID.Valid && connector.AWSAccessKeyID.String != "" {
		awsAccessKeyID = connector.AWSAccessKeyID.String
	} else {
		awsAccessKeyID = nil
	}

	if connector.AWSRegion.Valid && connector.AWSRegion.String != "" {
		awsRegion = connector.AWSRegion.String
	} else {
		awsRegion = nil
	}

	connector.Role = normalizedConnectorRole(connector.Role)
	connector.OrgID = orgID

	err := s.store.QueryRowContext(
		ctx, query,
		connector.ProviderName, connector.Role, connector.ApiKey, connector.ConnectorName,
		baseURL, selectedModel, gcpProjectID, gcpLocation, awsAccessKeyID, awsRegion, connector.DisplayOrder, connector.OrgID,
	).Scan(&connector.ID, &connector.CreatedAt, &connector.UpdatedAt)

	if err != nil {
		return fmt.Errorf("failed to create connector: %w", err)
	}

	// Set the Provider based on ProviderName
	connector.Provider = Provider(connector.ProviderName)

	return nil
}

// GetConnectorByID retrieves a connector by ID
func (s *Storage) GetConnectorByID(ctx context.Context, orgID int64, id int64) (*ConnectorRecord, error) {
	query := `
	SELECT id, provider_name, role, api_key, connector_name, base_url, selected_model, gcp_project_id, gcp_location, aws_access_key_id, aws_region, display_order,
	       org_id, created_at, updated_at
	FROM ai_connectors
	WHERE id = $1 AND org_id = $2
	`

	var connector ConnectorRecord
	err := s.store.QueryRowContext(ctx, query, id, orgID).Scan(
		&connector.ID, &connector.ProviderName, &connector.Role, &connector.ApiKey, &connector.ConnectorName,
		&connector.BaseURL, &connector.SelectedModel, &connector.GCPProjectID, &connector.GCPLocation, &connector.AWSAccessKeyID, &connector.AWSRegion, &connector.DisplayOrder,
		&connector.OrgID, &connector.CreatedAt, &connector.UpdatedAt,
	)

	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("connector not found: %d", id)
		}
		return nil, fmt.Errorf("failed to get connector: %w", err)
	}

	// Set the Provider based on ProviderName
	connector.Provider = Provider(connector.ProviderName)
	connector.Role = normalizedConnectorRole(connector.Role)

	return &connector, nil
}

// GetConnectorsByProvider retrieves all connectors for a specific provider
func (s *Storage) GetConnectorsByProvider(ctx context.Context, orgID int64, provider Provider) ([]*ConnectorRecord, error) {
	query := `
	SELECT id, provider_name, role, api_key, connector_name, base_url, selected_model, gcp_project_id, gcp_location, aws_access_key_id, aws_region, display_order,
	       org_id, created_at, updated_at
	FROM ai_connectors
	WHERE provider_name = $1 AND org_id = $2
	ORDER BY role ASC, display_order ASC
	`

	rows, err := s.store.QueryContext(ctx, query, string(provider), orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to get connectors by provider: %w", err)
	}
	defer rows.Close()

	var connectors []*ConnectorRecord
	for rows.Next() {
		var connector ConnectorRecord
		err := rows.Scan(
			&connector.ID, &connector.ProviderName, &connector.Role, &connector.ApiKey, &connector.ConnectorName,
			&connector.BaseURL, &connector.SelectedModel, &connector.GCPProjectID, &connector.GCPLocation, &connector.AWSAccessKeyID, &connector.AWSRegion, &connector.DisplayOrder,
			&connector.OrgID, &connector.CreatedAt, &connector.UpdatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan connector: %w", err)
		}

		// Set the Provider based on ProviderName
		connector.Provider = Provider(connector.ProviderName)
		connector.Role = normalizedConnectorRole(connector.Role)

		connectors = append(connectors, &connector)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating connectors: %w", err)
	}

	return connectors, nil
}

// GetAllConnectors retrieves all connectors
func (s *Storage) GetAllConnectors(ctx context.Context, orgID int64) ([]*ConnectorRecord, error) {
	query := `
	SELECT id, provider_name, role, api_key, connector_name, base_url, selected_model, gcp_project_id, gcp_location, aws_access_key_id, aws_region, display_order,
	       org_id, created_at, updated_at
	FROM ai_connectors
	WHERE org_id = $1
	ORDER BY role ASC, display_order ASC
	`

	rows, err := s.store.QueryContext(ctx, query, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to get all connectors: %w", err)
	}
	defer rows.Close()

	var connectors []*ConnectorRecord
	for rows.Next() {
		var connector ConnectorRecord
		err := rows.Scan(
			&connector.ID, &connector.ProviderName, &connector.Role, &connector.ApiKey, &connector.ConnectorName,
			&connector.BaseURL, &connector.SelectedModel, &connector.GCPProjectID, &connector.GCPLocation, &connector.AWSAccessKeyID, &connector.AWSRegion, &connector.DisplayOrder,
			&connector.OrgID, &connector.CreatedAt, &connector.UpdatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan connector: %w", err)
		}

		// Set the Provider based on ProviderName
		connector.Provider = Provider(connector.ProviderName)
		connector.Role = normalizedConnectorRole(connector.Role)

		connectors = append(connectors, &connector)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating connectors: %w", err)
	}

	return connectors, nil
}

func (s *Storage) GetConnectorsByRole(ctx context.Context, orgID int64, role string) ([]*ConnectorRecord, error) {
	normalizedRole := normalizedConnectorRole(role)
	query := `
	SELECT id, provider_name, role, api_key, connector_name, base_url, selected_model, gcp_project_id, gcp_location, aws_access_key_id, aws_region, display_order,
	       org_id, created_at, updated_at
	FROM ai_connectors
	WHERE org_id = $1 AND role = $2
	ORDER BY display_order ASC
	`

	rows, err := s.store.QueryContext(ctx, query, orgID, normalizedRole)
	if err != nil {
		return nil, fmt.Errorf("failed to get connectors by role: %w", err)
	}
	defer rows.Close()

	var connectors []*ConnectorRecord
	for rows.Next() {
		var connector ConnectorRecord
		if err := rows.Scan(
			&connector.ID, &connector.ProviderName, &connector.Role, &connector.ApiKey, &connector.ConnectorName,
			&connector.BaseURL, &connector.SelectedModel, &connector.GCPProjectID, &connector.GCPLocation, &connector.AWSAccessKeyID, &connector.AWSRegion, &connector.DisplayOrder,
			&connector.OrgID, &connector.CreatedAt, &connector.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("failed to scan connector: %w", err)
		}
		connector.Provider = Provider(connector.ProviderName)
		connector.Role = normalizedConnectorRole(connector.Role)
		connectors = append(connectors, &connector)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating connectors: %w", err)
	}

	return connectors, nil
}

// UpdateConnector updates a connector in the database
func (s *Storage) UpdateConnector(ctx context.Context, connector *ConnectorRecord) error {
	query := `
	UPDATE ai_connectors
	SET provider_name = $1, role = $2, api_key = $3, connector_name = $4, base_url = $5, selected_model = $6, gcp_project_id = $7, gcp_location = $8, aws_access_key_id = $9, aws_region = $10, display_order = $11,
	    updated_at = NOW()
	WHERE id = $12 AND org_id = $13
	RETURNING updated_at
	`

	// Convert string values to interface{} for database update
	var baseURL, selectedModel interface{}
	if connector.BaseURL.Valid && connector.BaseURL.String != "" {
		baseURL = connector.BaseURL.String
	} else {
		baseURL = nil
	}

	if connector.SelectedModel.Valid && connector.SelectedModel.String != "" {
		selectedModel = connector.SelectedModel.String
	} else {
		selectedModel = nil
	}

	var gcpProjectID, gcpLocation interface{}
	if connector.GCPProjectID.Valid && connector.GCPProjectID.String != "" {
		gcpProjectID = connector.GCPProjectID.String
	} else {
		gcpProjectID = nil
	}

	if connector.GCPLocation.Valid && connector.GCPLocation.String != "" {
		gcpLocation = connector.GCPLocation.String
	} else {
		gcpLocation = nil
	}

	var awsAccessKeyID, awsRegion interface{}
	if connector.AWSAccessKeyID.Valid && connector.AWSAccessKeyID.String != "" {
		awsAccessKeyID = connector.AWSAccessKeyID.String
	} else {
		awsAccessKeyID = nil
	}

	if connector.AWSRegion.Valid && connector.AWSRegion.String != "" {
		awsRegion = connector.AWSRegion.String
	} else {
		awsRegion = nil
	}

	connector.Role = normalizedConnectorRole(connector.Role)

	err := s.store.QueryRowContext(
		ctx, query,
		connector.ProviderName, connector.Role, connector.ApiKey, connector.ConnectorName,
		baseURL, selectedModel, gcpProjectID, gcpLocation, awsAccessKeyID, awsRegion, connector.DisplayOrder,
		connector.ID, connector.OrgID,
	).Scan(&connector.UpdatedAt)

	if err != nil {
		return fmt.Errorf("failed to update connector: %w", err)
	}

	// Update the Provider based on ProviderName
	connector.Provider = Provider(connector.ProviderName)

	return nil
}

// DeleteConnector deletes a connector from the database
func (s *Storage) DeleteConnector(ctx context.Context, orgID int64, id int64) error {
	query := `DELETE FROM ai_connectors WHERE id = $1 AND org_id = $2`

	result, err := s.store.ExecContext(ctx, query, id, orgID)
	if err != nil {
		return fmt.Errorf("failed to delete connector: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get affected rows: %w", err)
	}

	if rows == 0 {
		return fmt.Errorf("connector not found: %d", id)
	}

	return nil
}

// GetConnectorOptions creates ConnectorOptions from a ConnectorRecord
func (s *Storage) GetConnectorOptions(ctx context.Context, r *ConnectorRecord) ConnectorOptions {
	selectedModel := r.GetSelectedModel()
	log.Debug().
		Str("provider", r.ProviderName).
		Str("connector_name", r.ConnectorName).
		Str("selected_model_raw", selectedModel).
		Bool("selected_model_valid", r.SelectedModel.Valid).
		Msg("GetConnectorOptions extracting model from record")

	options := ConnectorOptions{
		Provider:       r.Provider,
		APIKey:         r.ApiKey,
		BaseURL:        r.BaseURL.String, // Extract string from sql.NullString
		GCPProjectID:   r.GCPProjectID.String,
		GCPLocation:    r.GCPLocation.String,
		AWSAccessKeyID: r.AWSAccessKeyID.String,
		AWSRegion:      r.AWSRegion.String,
		ModelConfig: ModelConfig{
			Model: selectedModel, // Use helper method
		},
	}

	// Use default model if not specified
	if options.ModelConfig.Model == "" {
		defaultModel := s.GetDefaultModel(ctx, r.Provider)
		log.Warn().
			Str("provider", r.ProviderName).
			Str("default_model", defaultModel).
			Msg("selected_model is empty, falling back to default")
		options.ModelConfig.Model = defaultModel
	}

	// Set default values if not specified
	if options.ModelConfig.Temperature == 0 {
		options.ModelConfig.Temperature = 0.7
	}

	return options
}

// ManagedProviderName is the provider_name of an org's "LiveReview AI Model" connector (aidefault.ProviderName).
const ManagedProviderName = "livereview-default-ai"

// ResolveConnectorOptions is GetConnectorOptions for any connector, the "LiveReview AI Model" one included. That one
// has no key or real provider of its own: its options come from the active managed configuration for its tier, the
// same way reviews resolve it (aiselection.buildDefaultAIConfig). Chat and the chat bots build their connector through
// this; GetConnectorOptions alone gives NewConnector the unsupported provider "livereview-default-ai".
func (s *Storage) ResolveConnectorOptions(ctx context.Context, r *ConnectorRecord) (ConnectorOptions, error) {
	if r.ProviderName != ManagedProviderName {
		return s.GetConnectorOptions(ctx, r), nil
	}
	tier := r.GetSelectedModel()
	if tier == "" {
		tier = "default"
	}
	options, err := s.GetSystemManagedConfig(ctx, tier)
	if err != nil {
		return ConnectorOptions{}, fmt.Errorf("failed to resolve the LiveReview AI Model (tier %s): %w", tier, err)
	}
	if options.ModelConfig.Temperature == 0 {
		options.ModelConfig.Temperature = 0.7 // as GetConnectorOptions defaults it
	}
	return options, nil
}

// GetProviderModels returns the available models for a provider
func (s *Storage) GetProviderModels(ctx context.Context, provider Provider) []string {
	if provider == ProviderOllama {
		return []string{"llama3", "mistral", "codellama", "neural-chat"}
	}
	if provider == ProviderGeminiEnterprise {
		provider = ProviderGemini
	}

	if s.db == nil {
		return []string{}
	}

	query := `
		SELECT model_id 
		FROM ai_models 
		WHERE provider = $1 AND is_active = true 
		ORDER BY name ASC
	`
	rows, err := s.db.QueryContext(ctx, query, string(provider))
	if err != nil {
		log.Error().Err(err).Str("provider", string(provider)).Msg("Failed to query provider models")
		return []string{}
	}
	defer rows.Close()

	var models []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err == nil {
			models = append(models, m)
		}
	}

	return models
}

// GetDefaultModel returns the default model for a provider
func (s *Storage) GetDefaultModel(ctx context.Context, provider Provider) string {
	if provider == ProviderOllama {
		return "llama3"
	}
	if provider == ProviderGeminiEnterprise {
		provider = ProviderGemini
	}
	if provider == ProviderAnthropicCompatible {
		provider = ProviderClaude
	}

	if s.db == nil {
		return ""
	}

	var modelID string
	query := `
		SELECT model_id 
		FROM ai_models 
		WHERE provider = $1 AND is_active = true AND is_default = true 
		LIMIT 1
	`
	err := s.db.QueryRowContext(ctx, query, string(provider)).Scan(&modelID)
	if err != nil {
		// Fallback: try fetching the first active model from database
		queryFallback := `
			SELECT model_id 
			FROM ai_models 
			WHERE provider = $1 AND is_active = true 
			ORDER BY name ASC 
			LIMIT 1
		`
		errFallback := s.db.QueryRowContext(ctx, queryFallback, string(provider)).Scan(&modelID)
		if errFallback != nil {
			return ""
		}
	}
	return modelID
}

// Helper methods to get string values from sql.NullString fields
func (r *ConnectorRecord) GetBaseURL() string {
	if r.BaseURL.Valid {
		return r.BaseURL.String
	}
	return ""
}

func (r *ConnectorRecord) GetSelectedModel() string {
	if r.SelectedModel.Valid {
		return r.SelectedModel.String
	}
	return ""
}

// We don't need the CreateConnectorTable and CreateConnectorIndexes methods since the table
// already exists through migrations.

// ToAPIResponse converts a ConnectorRecord to a format suitable for API responses
func (r *ConnectorRecord) ToAPIResponse() map[string]interface{} {
	return map[string]interface{}{
		"id":                r.ID,
		"provider":          r.ProviderName,
		"role":              normalizedConnectorRole(r.Role),
		"name":              r.ConnectorName,
		"display_order":     r.DisplayOrder,
		"created_at":        r.CreatedAt,
		"updated_at":        r.UpdatedAt,
		"api_key_preview":   maskAPIKey(r.ApiKey),
		"model":             r.Model,
		"is_active":         r.IsActive,
		"base_url":          r.GetBaseURL(),
		"selected_model":    r.GetSelectedModel(),
		"gcp_project_id":    r.GCPProjectID.String,
		"gcp_location":      r.GCPLocation.String,
		"aws_access_key_id": r.AWSAccessKeyID.String,
		"aws_region":        r.AWSRegion.String,
	}
}

// maskAPIKey returns a masked version of the API key for display purposes
func maskAPIKey(apiKey string) string {
	if len(apiKey) <= 8 {
		return "****"
	}
	return apiKey[:4] + "..." + apiKey[len(apiKey)-4:]
}

// GetSystemManagedConfig retrieves the master configuration for the managed AI tier from system_default_ai_configs
func (s *Storage) GetSystemManagedConfig(ctx context.Context, tier string) (ConnectorOptions, error) {
	query := `
		SELECT provider_name, model_name, master_api_key, COALESCE(gcp_location, '')
		FROM system_default_ai_configs
		WHERE tier_name = $1 AND is_active = true
		LIMIT 1
	`

	var provider, model, apiKey, gcpLocation string
	var err error
	if s.store != nil {
		err = s.store.QueryRowContext(ctx, query, tier).Scan(&provider, &model, &apiKey, &gcpLocation)
	} else {
		return ConnectorOptions{}, fmt.Errorf("storage store not initialized")
	}

	if err != nil {
		if err == sql.ErrNoRows {
			return ConnectorOptions{}, fmt.Errorf("no active system default AI config found for tier: %s", tier)
		}
		return ConnectorOptions{}, fmt.Errorf("failed to query system default AI config: %w", err)
	}

	options := ConnectorOptions{
		Provider: Provider(provider),
		APIKey:   apiKey,
		BaseURL:  ResolveBaseURLForProviderName(provider, ""),
		ModelConfig: ModelConfig{
			Model: model,
		},
	}
	if options.Provider == ProviderGeminiEnterprise {
		// Vertex AI: the master key is a service-account JSON; its project is the one billed.
		options.GCPProjectID = ServiceAccountProjectID(apiKey)
		options.GCPLocation = gcpLocation
	}
	return options, nil
}

// GetMaxDisplayOrder returns the maximum display_order value in the database
func (s *Storage) GetMaxDisplayOrder(ctx context.Context, orgID int64) (int, error) {
	query := `SELECT COALESCE(MAX(display_order), 0) FROM ai_connectors WHERE org_id = $1`

	var maxOrder int
	err := s.store.QueryRowContext(ctx, query, orgID).Scan(&maxOrder)
	if err != nil {
		return 0, fmt.Errorf("failed to get max display order: %w", err)
	}

	if maxOrder == 0 {
		log.Debug().Msg("No existing connectors found, max display order is 0 (first connector will get order 1)")
	} else {
		log.Debug().
			Int("max_order", maxOrder).
			Msg("Retrieved max display order from database")
	}

	return maxOrder, nil
}

func (s *Storage) GetMaxDisplayOrderByRole(ctx context.Context, orgID int64, role string) (int, error) {
	query := `SELECT COALESCE(MAX(display_order), 0) FROM ai_connectors WHERE org_id = $1 AND role = $2`

	var maxOrder int
	err := s.store.QueryRowContext(ctx, query, orgID, normalizedConnectorRole(role)).Scan(&maxOrder)
	if err != nil {
		return 0, fmt.Errorf("failed to get max display order by role: %w", err)
	}

	return maxOrder, nil
}

// UpdateDisplayOrders updates the display order for multiple connectors
func (s *Storage) UpdateDisplayOrders(ctx context.Context, orgID int64, updates []DisplayOrderUpdate) error {
	if len(updates) == 0 {
		return nil
	}

	parsed := make([]storageaiconnectors.DisplayOrderUpdate, 0, len(updates))
	for _, update := range updates {
		connectorID, err := strconv.ParseInt(update.ID, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid connector ID %s: %w", update.ID, err)
		}
		parsed = append(parsed, storageaiconnectors.DisplayOrderUpdate{ConnectorID: connectorID, DisplayOrder: update.DisplayOrder})
	}
	return s.store.UpdateDisplayOrders(ctx, orgID, parsed)
}

// DisplayOrderUpdate represents a display order update for a connector
type DisplayOrderUpdate struct {
	ID           string `json:"id"`
	DisplayOrder int    `json:"display_order"`
}

func normalizedConnectorRole(role string) string {
	normalized := storageaiconnectors.NormalizeConnectorRole(role)
	if normalized == "" {
		return storageaiconnectors.AIConnectorRoleLeader
	}
	return normalized
}
