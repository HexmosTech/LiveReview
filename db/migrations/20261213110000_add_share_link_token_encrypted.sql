-- migrate:up
-- The share URL can be shown again in the Share dialog. token_hash is still what
-- authenticates a guest; this copy is AES-GCM encrypted with a key derived from
-- JWT_SECRET, so a database dump alone yields no working link.
ALTER TABLE review_share_links ADD COLUMN token_encrypted TEXT;

-- migrate:down
ALTER TABLE review_share_links DROP COLUMN token_encrypted;
