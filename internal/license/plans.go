package license

// PlanType represents the subscription plan type
type PlanType string

const (
	PlanFree30K              PlanType = "free_30k"
	PlanTeam32USD            PlanType = "team_32usd"
	PlanFree                 PlanType = PlanFree30K
	PlanTeam                 PlanType = PlanTeam32USD
	PlanEnterpriseSelfhosted PlanType = "enterprise-selfhosted"

	PlanStarter100K PlanType = PlanTeam32USD
	PlanLOC200K     PlanType = "loc_200k"
	PlanLOC400K     PlanType = "loc_400k"
	PlanLOC800K     PlanType = "loc_800k"
	PlanLOC1600K    PlanType = "loc_1600k"
	PlanLOC3200K    PlanType = "loc_3200k"
)

// PlanLimits defines the limits and features for each plan
type PlanLimits struct {
	PlanType         PlanType
	MaxReviewsPerDay int      // -1 for unlimited
	MaxOrganizations int      // -1 for unlimited
	MaxUsers         int      // per org, -1 for unlimited
	MonthlyLOCLimit  int      // -1 for unlimited
	MonthlyPriceUSD  int      // whole USD for now
	TrialDays        int      // 0 means no trial
	Features         []string // list of feature flags
	// Unlisted plans are never offered or accepted by self-serve (Razorpay) billing. The zero value
	// means listed, so every plan that existed before this field keeps its behaviour.
	Unlisted bool
	// MeteringPriceUSD feeds quota math (context allowance) in place of MonthlyPriceUSD when > 0.
	// 0 means "use MonthlyPriceUSD", which keeps every existing plan's metering unchanged.
	MeteringPriceUSD int
}

// FeatureAppSumoLTD marks a lifetime plan sold through AppSumo. Such plans are never sold, changed or
// cancelled through Razorpay.
const FeatureAppSumoLTD = "appsumo_ltd"

// FreePlanMaxMembers is how many active members a Cloud Free org may have (the same cap as the
// self-hosted Community tier). It is a constant rather than PlanLimits.MaxUsers because
// SyncPlanDefinitionsFromCatalog resets MaxUsers for every plan.
const FreePlanMaxMembers = 3

// PlanDefinitions maps each plan type to its limits
var PlanDefinitions = map[PlanType]PlanLimits{
	PlanFree30K: {
		PlanType:         PlanFree30K,
		MaxReviewsPerDay: 3,
		MaxOrganizations: 1,
		MaxUsers:         FreePlanMaxMembers,
		MonthlyLOCLimit:  30000,
		MonthlyPriceUSD:  0,
		TrialDays:        0,
		Features: []string{
			"basic_review",
			"email_support",
			"byok_required",
		},
	},
	PlanTeam32USD: {
		PlanType:         PlanTeam32USD,
		MaxReviewsPerDay: -1, // unlimited
		MaxOrganizations: -1, // unlimited
		MaxUsers:         -1, // unlimited (based on seats purchased)
		MonthlyLOCLimit:  100000,
		MonthlyPriceUSD:  32,
		TrialDays:        7,
		Features: []string{
			"unlimited_reviews",
			"multiple_orgs",
			"hosted_auto_model",
			"email_support",
			"priority_support",
		},
	},
	PlanLOC200K: {
		PlanType:         PlanLOC200K,
		MaxReviewsPerDay: -1,
		MaxOrganizations: -1,
		MaxUsers:         -1,
		MonthlyLOCLimit:  200000,
		MonthlyPriceUSD:  64,
		TrialDays:        0,
		Features: []string{
			"unlimited_reviews",
			"multiple_orgs",
			"hosted_auto_model",
			"email_support",
			"priority_support",
		},
	},
	PlanLOC400K: {
		PlanType:         PlanLOC400K,
		MaxReviewsPerDay: -1,
		MaxOrganizations: -1,
		MaxUsers:         -1,
		MonthlyLOCLimit:  400000,
		MonthlyPriceUSD:  128,
		TrialDays:        0,
		Features: []string{
			"unlimited_reviews",
			"multiple_orgs",
			"hosted_auto_model",
			"email_support",
			"priority_support",
		},
	},
	PlanLOC800K: {
		PlanType:         PlanLOC800K,
		MaxReviewsPerDay: -1,
		MaxOrganizations: -1,
		MaxUsers:         -1,
		MonthlyLOCLimit:  800000,
		MonthlyPriceUSD:  256,
		TrialDays:        0,
		Features: []string{
			"unlimited_reviews",
			"multiple_orgs",
			"hosted_auto_model",
			"email_support",
			"priority_support",
		},
	},
	PlanLOC1600K: {
		PlanType:         PlanLOC1600K,
		MaxReviewsPerDay: -1,
		MaxOrganizations: -1,
		MaxUsers:         -1,
		MonthlyLOCLimit:  1600000,
		MonthlyPriceUSD:  512,
		TrialDays:        0,
		Features: []string{
			"unlimited_reviews",
			"multiple_orgs",
			"hosted_auto_model",
			"email_support",
			"priority_support",
		},
	},
	PlanLOC3200K: {
		PlanType:         PlanLOC3200K,
		MaxReviewsPerDay: -1,
		MaxOrganizations: -1,
		MaxUsers:         -1,
		MonthlyLOCLimit:  3200000,
		MonthlyPriceUSD:  1024,
		TrialDays:        0,
		Features: []string{
			"unlimited_reviews",
			"multiple_orgs",
			"hosted_auto_model",
			"email_support",
			"priority_support",
		},
	},
	PlanEnterpriseSelfhosted: {
		PlanType:         PlanEnterpriseSelfhosted,
		MaxReviewsPerDay: -1,
		MaxOrganizations: -1,
		MaxUsers:         -1,
		MonthlyLOCLimit:  -1,
		MonthlyPriceUSD:  0,
		TrialDays:        0,
		Features: []string{
			"unlimited_reviews",
			"multiple_orgs",
			"hosted_auto_model",
			"email_support",
			"priority_support",
			"sso",
			"scim",
		},
	},
}

// GetLimits returns the PlanLimits for a given plan type
func (p PlanType) GetLimits() PlanLimits {
	limits, exists := PlanDefinitions[p]
	if !exists {
		// Default to free plan if plan type not found
		return PlanDefinitions[PlanFree]
	}
	return limits
}

// HasFeature checks if the plan includes a specific feature
func (p PlanType) HasFeature(feature string) bool {
	limits := p.GetLimits()
	for _, f := range limits.Features {
		if f == feature {
			return true
		}
	}
	return false
}

// IsValid checks if the plan type is valid
func (p PlanType) IsValid() bool {
	_, exists := PlanDefinitions[p]
	return exists
}

// IsAppSumo reports whether the plan is an AppSumo lifetime plan.
func (p PlanType) IsAppSumo() bool {
	return p.IsValid() && p.HasFeature(FeatureAppSumoLTD)
}

// IsRazorpayTarget reports whether self-serve billing may move an org onto this plan. It rejects only
// AppSumo and unlisted plans, so every target that was accepted before (including free_30k for a
// downgrade) is still accepted.
func (p PlanType) IsRazorpayTarget() bool {
	if !p.IsValid() {
		return false
	}
	limits := p.GetLimits()
	return !limits.Unlisted && !p.HasFeature(FeatureAppSumoLTD)
}

// IsPurchasable reports whether the plan is shown as a card a user can buy: a listed, paid,
// non-AppSumo plan.
func (p PlanType) IsPurchasable() bool {
	return p.IsRazorpayTarget() && p.GetLimits().MonthlyPriceUSD > 0
}

// EffectiveMeteringPriceUSD is the price quota math uses for the context allowance.
func (l PlanLimits) EffectiveMeteringPriceUSD() int {
	if l.MeteringPriceUSD > 0 {
		return l.MeteringPriceUSD
	}
	return l.MonthlyPriceUSD
}

// String returns the string representation of the plan type
func (p PlanType) String() string {
	return string(p)
}

// IsToolsEligible returns true if the plan type is eligible for static analysis tool credit deduction.
// Only paid cloud plans (Team and LOC tiers) are eligible; free plans, community, and self-hosted are not.
func IsToolsEligible(p PlanType) bool {
	switch p {
	case PlanTeam32USD, PlanLOC200K, PlanLOC400K, PlanLOC800K, PlanLOC1600K, PlanLOC3200K:
		return true
	default:
		return false
	}
}

// BaseToolCreditsPer100KLOC defines the base monthly tool credit allowance for 100,000 LOC.
// All plan tiers scale proportionally from this single constant:
// (PlanLOC / 100,000) * BaseToolCreditsPer100KLOC
const BaseToolCreditsPer100KLOC = 50000.0

// GetToolCreditsLimit returns the monthly tool credit allowance for a given plan type.
// Free plans and ineligible plans return 0.0.
// Paid plans scale linearly with their MonthlyLOCLimit based on BaseToolCreditsPer100KLOC.
func (p PlanType) GetToolCreditsLimit() float64 {
	if !IsToolsEligible(p) {
		return 0.0
	}
	limits := p.GetLimits()
	if limits.MonthlyLOCLimit <= 0 {
		return 0.0
	}
	return (float64(limits.MonthlyLOCLimit) / 100000.0) * BaseToolCreditsPer100KLOC
}
