# Security standards: validation tooling

| What | How | Needs |
|---|---|---|
| Catalog is faithful to primary sources | `python3 scripts/securitystandards/verify_catalog.py` | network only |
| Regenerate catalog from extracts | `python3 scripts/securitystandards/build_catalog.py` | - |
| Unit + DB integration tests | `SECSTD_TEST_DB=<scratch url> go test ./internal/securitystandards/... -count=1` | scratch Postgres, migrated |
| HTTP end-to-end (auth, tenancy, audit, certificates) | `e2e_env.sh up`, then `python3 e2e_http.py --base http://localhost:8899 --db "$(cat $E2E_WORKDIR/db_url)"` | Postgres, dbmate, river |
| Prompt quality golden set (19 cases) | `go run ./scripts/securitystandards/eval prompts -out DIR -map MAP` -> run the prompts through any model -> `eval score -replies R.json -map MAP`, or `eval run` with `ANTHROPIC_API_KEY` | a model |
| Fixtures for manual/UI checks | `go run ./scripts/securitystandards/seed_e2e -db <scratch url> -org <id>` | enabled standards |

Notes
- Everything that writes refuses to run unless the database name contains `scratch`.
- `e2e_env.sh` starts the server from an empty directory on purpose: the server loads `./.env` and would otherwise override `DATABASE_URL` with your dev database.
- Review jobs run in a separate worker process (`livereview worker`); the API process alone only queues them. With `LIVEREVIEW_MOCK_AI=true` the mock model tags security comments with a CWE when standards are enabled, so the whole pipeline (prompt -> CWE -> controls -> persistence -> UI) can be exercised without an LLM. The org also needs a plan that is not BYOK-only, or an `ai_connectors` row.
- `eval prompts -map` hides case names from the model (file names like `neg-...` would give the answer away).
- Re-run `verify_catalog.py` after any catalog change and the golden set after any change to `prompts.BuildSecurityStandardsSection`.
