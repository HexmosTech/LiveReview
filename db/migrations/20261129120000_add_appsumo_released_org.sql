-- migrate:up

-- The org a license held when its deactivate arrived. AppSumo sends an upgrade (new key, prev = old key)
-- and then a deactivate of the old key; when the deactivate arrives first, the upgrade uses this to give
-- the org back its license on the new tier instead of leaving the buyer on Free.
ALTER TABLE appsumo_licenses ADD COLUMN IF NOT EXISTS released_org_id BIGINT NULL REFERENCES orgs(id);

-- migrate:down

ALTER TABLE appsumo_licenses DROP COLUMN IF EXISTS released_org_id;
