-- migrate:up

-- metering_price_usd replaces monthly_price_usd in quota math only (the context allowance in
-- quota_module). NULL means "use monthly_price_usd", so every existing plan meters exactly as before.
-- AppSumo lifetime plans sell at monthly_price_usd = 0 but must meter context like their matching
-- self-serve slab; a $0 price would otherwise disable context metering entirely.
ALTER TABLE plan_catalog
ADD COLUMN IF NOT EXISTS metering_price_usd INTEGER NULL;

ALTER TABLE plan_catalog
ADD CONSTRAINT chk_plan_catalog_metering_price_non_negative
CHECK (metering_price_usd IS NULL OR metering_price_usd >= 0);

-- migrate:down

ALTER TABLE plan_catalog DROP CONSTRAINT IF EXISTS chk_plan_catalog_metering_price_non_negative;
ALTER TABLE plan_catalog DROP COLUMN IF EXISTS metering_price_usd;
