-- migrate:up

-- The UI's "Auto-map confident" action links a service to a repository when
-- the names are similar but not an exact/prefix match (the Sentry and New
-- Relic settings pages call this fuzzy auto-mapping). Record that provenance
-- distinctly from the server-side discovery sweep's name/deploy matches and
-- from manual links, so the mapping table can say where each link came from.
ALTER TABLE datadog_service_links
    DROP CONSTRAINT datadog_service_links_match_method_check;
ALTER TABLE datadog_service_links
    ADD CONSTRAINT datadog_service_links_match_method_check
    CHECK (match_method = ANY (ARRAY['tag_match', 'deploy_match', 'manual', 'fuzzy_match']));

-- migrate:down

ALTER TABLE datadog_service_links
    DROP CONSTRAINT datadog_service_links_match_method_check;
UPDATE datadog_service_links SET match_method = 'manual' WHERE match_method = 'fuzzy_match';
ALTER TABLE datadog_service_links
    ADD CONSTRAINT datadog_service_links_match_method_check
    CHECK (match_method = ANY (ARRAY['tag_match', 'deploy_match', 'manual']));
