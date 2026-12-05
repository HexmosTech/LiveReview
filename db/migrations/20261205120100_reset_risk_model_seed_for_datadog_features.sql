-- migrate:up

-- riskscore.FeatureSpecs grew by the 9 Datadog production-signals features
-- (internal/riskscore/features.go / datadog_features.go), so Prior() is now
-- 42 weights long (bias + 41 features). EnsureSeedModel only inserts the
-- shared seed row (org_id IS NULL, update_kind = 'seed') when one doesn't
-- already exist, and never updates one in place - so an older deployment
-- that already bootstrapped a shorter seed would keep scoring with a weight
-- vector that silently ignores every Sentry/New Relic/Datadog feature added
-- after it was created (Score/scoreRaw stop at len(w)).
--
-- Deleting only a stale, too-short seed lets EnsureSeedModel's existing
-- idempotent bootstrap reinsert it from the current Prior() the next time a
-- review is scored. Org-specific trained models are untouched; a refit
-- widens them to the current feature count on its own schedule.
DELETE FROM risk_model_versions
WHERE org_id IS NULL
  AND update_kind = 'seed'
  AND json_array_length(weights_json::json) < 42;

-- migrate:down

-- Data-only reset; EnsureSeedModel reinserts the current Prior(), same as
-- after any fresh deploy. There is no way to reconstruct the exact shorter
-- vector this migration removed.
DELETE FROM risk_model_versions WHERE org_id IS NULL AND update_kind = 'seed';
