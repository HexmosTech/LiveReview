-- Scratch databases only: record every write that stores a secret unencrypted, with the
-- statement that did it, so a write path that skips secretbox.Encrypt cannot hide behind
-- the plaintext fallback. Install after migrations, run tests or the app, then:
--   SELECT tbl, col, count(*), query FROM secret_tripwire_log GROUP BY 1,2,4;
-- Test fixtures that seed plaintext rows show up too; their SQL is in *_test.go.
CREATE TABLE IF NOT EXISTS secret_tripwire_log (tbl text, col text, query text);
CREATE OR REPLACE FUNCTION secret_tripwire() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  col text;
  new_value text;
BEGIN
  FOREACH col IN ARRAY TG_ARGV LOOP
    new_value := CASE WHEN TG_TABLE_NAME = 'river_job' THEN to_jsonb(NEW)->'args'->>col ELSE to_jsonb(NEW)->>col END;
    IF COALESCE(new_value, '') NOT IN ('', 'NA') AND new_value NOT LIKE 'enc:v1:%'
       AND (TG_OP = 'INSERT' OR new_value IS DISTINCT FROM
            (CASE WHEN TG_TABLE_NAME = 'river_job' THEN to_jsonb(OLD)->'args'->>col ELSE to_jsonb(OLD)->>col END)) THEN
      INSERT INTO secret_tripwire_log VALUES (TG_TABLE_NAME, col, current_query());
    END IF;
  END LOOP;
  RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS secret_tripwire ON integration_tokens;
CREATE TRIGGER secret_tripwire BEFORE INSERT OR UPDATE ON integration_tokens
  FOR EACH ROW EXECUTE FUNCTION secret_tripwire('pat_token', 'access_token', 'refresh_token', 'client_secret');
DROP TRIGGER IF EXISTS secret_tripwire ON webhook_registry;
CREATE TRIGGER secret_tripwire BEFORE INSERT OR UPDATE ON webhook_registry
  FOR EACH ROW EXECUTE FUNCTION secret_tripwire('webhook_secret');
DROP TRIGGER IF EXISTS secret_tripwire ON river_job;
CREATE TRIGGER secret_tripwire BEFORE INSERT OR UPDATE ON river_job
  FOR EACH ROW EXECUTE FUNCTION secret_tripwire('pat', 'request_json');
