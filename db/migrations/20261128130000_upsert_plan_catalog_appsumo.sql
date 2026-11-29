-- migrate:up

-- AppSumo lifetime tiers (Cloud only). Sold on AppSumo, never through Razorpay: $0 sale price, and a
-- metering price equal to the matching self-serve slab so quota math meters context the same way.
-- config/plan_catalog.json is the runtime source of truth; these rows satisfy the plan_code FKs.
INSERT INTO plan_catalog (
    plan_code, display_name, active, rank, monthly_price_usd, monthly_loc_limit,
    feature_flags, trial_enabled, trial_days, envelope_show_price, metering_price_usd
)
VALUES
    ('appsumo_t1', 'AppSumo Tier 1', TRUE, 11, 0, 100000, '["appsumo_ltd", "usage_envelope_v1", "byok_required"]'::jsonb, FALSE, 0, FALSE, 32),
    ('appsumo_t2', 'AppSumo Tier 2', TRUE, 21, 0, 200000, '["appsumo_ltd", "usage_envelope_v1", "byok_required"]'::jsonb, FALSE, 0, FALSE, 64),
    ('appsumo_t3', 'AppSumo Tier 3', TRUE, 31, 0, 400000, '["appsumo_ltd", "usage_envelope_v1", "byok_required"]'::jsonb, FALSE, 0, FALSE, 128),
    ('appsumo_t4', 'AppSumo Tier 4', TRUE, 41, 0, 800000, '["appsumo_ltd", "usage_envelope_v1", "byok_required"]'::jsonb, FALSE, 0, FALSE, 256)
ON CONFLICT (plan_code) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    active = EXCLUDED.active,
    rank = EXCLUDED.rank,
    monthly_price_usd = EXCLUDED.monthly_price_usd,
    monthly_loc_limit = EXCLUDED.monthly_loc_limit,
    feature_flags = EXCLUDED.feature_flags,
    trial_enabled = EXCLUDED.trial_enabled,
    trial_days = EXCLUDED.trial_days,
    envelope_show_price = EXCLUDED.envelope_show_price,
    metering_price_usd = EXCLUDED.metering_price_usd,
    updated_at = NOW();

-- Usage settlement needs an active quota policy per plan and provider (the enterprise plan once broke
-- billing by missing these; see 20260622180000). Copy each matching slab's CURRENT rows, so later rate
-- changes (20260702130000, 20260905010000, 20260905030000) carry over instead of the original seed.
INSERT INTO quota_policy_catalog (
    plan_code, provider_key, input_chars_per_loc, output_chars_per_loc, chars_per_token,
    loc_budget_ratio, context_budget_ratio, ops_reserved_ratio,
    input_cost_per_million_tokens_usd, output_cost_per_million_tokens_usd, rounding_scale, active
)
SELECT
    m.appsumo_code, q.provider_key, q.input_chars_per_loc, q.output_chars_per_loc, q.chars_per_token,
    q.loc_budget_ratio, q.context_budget_ratio, q.ops_reserved_ratio,
    q.input_cost_per_million_tokens_usd, q.output_cost_per_million_tokens_usd, q.rounding_scale, q.active
FROM (
    VALUES
        ('appsumo_t1', 'team_32usd'),
        ('appsumo_t2', 'loc_200k'),
        ('appsumo_t3', 'loc_400k'),
        ('appsumo_t4', 'loc_800k')
) AS m(appsumo_code, slab_code)
JOIN quota_policy_catalog q ON q.plan_code = m.slab_code
ON CONFLICT (plan_code, provider_key) DO NOTHING;

-- migrate:down

DELETE FROM quota_policy_catalog WHERE plan_code IN ('appsumo_t1', 'appsumo_t2', 'appsumo_t3', 'appsumo_t4');
DELETE FROM plan_catalog WHERE plan_code IN ('appsumo_t1', 'appsumo_t2', 'appsumo_t3', 'appsumo_t4');
