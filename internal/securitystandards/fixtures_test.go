package securitystandards

import (
	"database/sql"
	"testing"
)

// seedFixtures makes the integration tests self-contained on a freshly
// migrated scratch DB: two orgs, one connector and one repository each
// (repository ids 1 and 2), idempotent.
func seedFixtures(t *testing.T, db *sql.DB) {
	t.Helper()
	stmts := []string{
		`INSERT INTO orgs (id, name) VALUES (1,'Org One') ON CONFLICT (id) DO NOTHING`,
		`INSERT INTO orgs (id, name) VALUES (2,'Org Two') ON CONFLICT (id) DO NOTHING`,
		`INSERT INTO integration_tokens (id, provider, provider_app_id, access_token, connection_name, provider_url, org_id)
		   VALUES (1,'github','a','t','c1','https://github.com',1) ON CONFLICT (id) DO NOTHING`,
		`INSERT INTO integration_tokens (id, provider, provider_app_id, access_token, connection_name, provider_url, org_id)
		   VALUES (2,'github','a','t','c2','https://github.com',2) ON CONFLICT (id) DO NOTHING`,
		`INSERT INTO repositories (id, org_id, connector_id, provider, provider_repo_id, full_name, name, web_url)
		   VALUES (1,1,1,'github','1','acme/app','app','https://github.com/acme/app') ON CONFLICT (id) DO NOTHING`,
		`INSERT INTO repositories (id, org_id, connector_id, provider, provider_repo_id, full_name, name, web_url)
		   VALUES (2,2,2,'github','2','other/app','app','https://github.com/other/app') ON CONFLICT (id) DO NOTHING`,
		// explicit ids above leave the serials behind; resync so later inserts don't collide
		`SELECT setval('orgs_id_seq', (SELECT max(id) FROM orgs))`,
		`SELECT setval('integration_tokens_id_seq', (SELECT max(id) FROM integration_tokens))`,
		`SELECT setval('repositories_id_seq', (SELECT max(id) FROM repositories))`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("seed fixture: %v\n%s", err, s)
		}
	}
}
