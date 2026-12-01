package license

import "fmt"

// AppSumo lifetime tiers (Cloud only). They are sold on AppSumo, never through Razorpay: unlisted, $0
// sale price, and a metering price equal to the matching self-serve slab so quota math meters context
// the same way. config/plan_catalog.json is the runtime source of truth; these defaults mirror it.
const (
	PlanAppSumoT1 PlanType = "appsumo_t1"
	PlanAppSumoT2 PlanType = "appsumo_t2"
	PlanAppSumoT3 PlanType = "appsumo_t3"
	PlanAppSumoT4 PlanType = "appsumo_t4"
)

// AppSumoManagedLOCAllowance is the one-time number of reviewed LOC an AppSumo org may run on the
// LiveReview model ("our model") before it must bring its own AI key.
const AppSumoManagedLOCAllowance int64 = 30000

type appSumoTier struct {
	tier             int
	plan             PlanType
	monthlyLOC       int
	rank             int
	meteringPriceUSD int
}

var appSumoTiers = []appSumoTier{
	{1, PlanAppSumoT1, 100000, 11, 32},
	{2, PlanAppSumoT2, 200000, 21, 64},
	{3, PlanAppSumoT3, 400000, 31, 128},
	{4, PlanAppSumoT4, 800000, 41, 256},
}

var appSumoFeatures = []string{FeatureAppSumoLTD, "usage_envelope_v1", "byok_required"}

// AppSumoPlanCodes lists every AppSumo plan code, in tier order.
func AppSumoPlanCodes() []PlanType {
	out := make([]PlanType, 0, len(appSumoTiers))
	for _, t := range appSumoTiers {
		out = append(out, t.plan)
	}
	return out
}

// TierPlan maps an AppSumo license tier (1..4) to its plan code.
func TierPlan(tier int) (PlanType, error) {
	for _, t := range appSumoTiers {
		if t.tier == tier {
			return t.plan, nil
		}
	}
	return "", fmt.Errorf("unknown AppSumo tier %d", tier)
}

// PlanTier is the inverse of TierPlan (0 when the plan is not an AppSumo tier).
func PlanTier(plan PlanType) int {
	for _, t := range appSumoTiers {
		if t.plan == plan {
			return t.tier
		}
	}
	return 0
}

func appSumoPlanLimits() map[PlanType]PlanLimits {
	out := make(map[PlanType]PlanLimits, len(appSumoTiers))
	for _, t := range appSumoTiers {
		out[t.plan] = PlanLimits{
			PlanType:         t.plan,
			MaxReviewsPerDay: -1,
			MaxOrganizations: -1,
			MaxUsers:         -1,
			MonthlyLOCLimit:  t.monthlyLOC,
			MonthlyPriceUSD:  0,
			TrialDays:        0,
			Features:         append([]string(nil), appSumoFeatures...),
			Unlisted:         true,
			MeteringPriceUSD: t.meteringPriceUSD,
		}
	}
	return out
}

func appSumoCatalogEntries() []PlanCatalogEntry {
	out := make([]PlanCatalogEntry, 0, len(appSumoTiers))
	for _, t := range appSumoTiers {
		listed := false
		metering := t.meteringPriceUSD
		out = append(out, PlanCatalogEntry{
			Code:               t.plan,
			DisplayName:        fmt.Sprintf("AppSumo Tier %d", t.tier),
			Active:             true,
			Rank:               t.rank,
			MonthlyPriceUSD:    0,
			MonthlyLOCLimit:    t.monthlyLOC,
			FeatureFlags:       append([]string(nil), appSumoFeatures...),
			TrialPolicy:        PlanTrialPolicy{Enabled: false, Days: 0},
			EnvelopeVisibility: PlanEnvelopeVisibility{ShowPrice: false},
			Listed:             &listed,
			MeteringPriceUSD:   &metering,
		})
	}
	return out
}

func init() {
	for code, limits := range appSumoPlanLimits() {
		PlanDefinitions[code] = limits
	}
}

// ValidateAppSumoPlansLoaded reports an error when any AppSumo tier is missing from the loaded plan
// definitions or is not flagged as AppSumo. Cloud startup calls it after SyncPlanDefinitionsFromCatalog:
// a code missing from the catalog file would otherwise silently normalize to free_30k.
func ValidateAppSumoPlansLoaded() error {
	for _, t := range appSumoTiers {
		if !t.plan.IsValid() {
			return fmt.Errorf("AppSumo plan %s is missing from the plan catalog", t.plan)
		}
		if !t.plan.IsAppSumo() {
			return fmt.Errorf("AppSumo plan %s is missing the %s flag", t.plan, FeatureAppSumoLTD)
		}
		if t.plan.GetLimits().MonthlyLOCLimit != t.monthlyLOC {
			return fmt.Errorf("AppSumo plan %s has monthly LOC %d, want %d", t.plan, t.plan.GetLimits().MonthlyLOCLimit, t.monthlyLOC)
		}
	}
	return nil
}
