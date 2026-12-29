package aiconnectors

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/lib/pq"
)

// An org's own key resolves to its own provider and model, without touching the database.
func TestResolveConnectorOptionsOwnKey(t *testing.T) {
	s := &Storage{}
	record := &ConnectorRecord{
		ProviderName:  "gemini",
		Provider:      ProviderGemini,
		ApiKey:        "k",
		SelectedModel: sql.NullString{String: "gemini-3-flash", Valid: true},
	}
	options, err := s.ResolveConnectorOptions(context.Background(), record)
	if err != nil {
		t.Fatalf("ResolveConnectorOptions: %v", err)
	}
	if options.Provider != ProviderGemini || options.ModelConfig.Model != "gemini-3-flash" || options.APIKey != "k" {
		t.Errorf("got provider=%s model=%s, want the connector's own", options.Provider, options.ModelConfig.Model)
	}
}

// The "LiveReview AI Model" connector resolves to the active managed configuration. Before, chat handed
// NewConnector the provider "livereview-default-ai", which it rejects, so Livi said no AI provider was configured.
func TestResolveConnectorOptionsManaged(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil || db.Ping() != nil {
		t.Skip("db not reachable")
	}
	t.Cleanup(func() { _ = db.Close() })
	var active int
	if err := db.QueryRow(`SELECT COUNT(*) FROM system_default_ai_configs WHERE tier_name = 'default' AND is_active`).Scan(&active); err != nil || active == 0 {
		t.Skip("no active managed AI configuration for tier default")
	}

	record := &ConnectorRecord{ProviderName: ManagedProviderName, Provider: Provider(ManagedProviderName), SelectedModel: sql.NullString{String: "default", Valid: true}}
	options, err := NewStorage(db).ResolveConnectorOptions(context.Background(), record)
	if err != nil {
		t.Fatalf("ResolveConnectorOptions: %v", err)
	}
	if options.Provider == Provider(ManagedProviderName) || options.ModelConfig.Model == "" {
		t.Fatalf("managed connector resolved to provider=%q model=%q, want the managed configuration's", options.Provider, options.ModelConfig.Model)
	}
	if options.APIKey == "" {
		t.Skip("the managed configuration has no API key, as on a freshly seeded database")
	}
	if _, err := NewConnector(context.Background(), options); err != nil {
		t.Fatalf("NewConnector on the resolved managed options: %v", err)
	}
}
