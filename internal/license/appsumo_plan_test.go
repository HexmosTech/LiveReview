package license

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withPlanDefinitions swaps PlanDefinitions for one test and restores it afterwards.
func withPlanDefinitions(t *testing.T, defs map[PlanType]PlanLimits) {
	t.Helper()
	saved := PlanDefinitions
	PlanDefinitions = defs
	t.Cleanup(func() { PlanDefinitions = saved })
}

func TestPlanHelpersOnExistingPlansAreUnchanged(t *testing.T) {
	for code := range PlanDefinitions {
		if PlanTier(code) > 0 {
			continue // the AppSumo tiers themselves are covered below
		}
		if code.IsAppSumo() {
			t.Fatalf("%s: existing plan reported as AppSumo", code)
		}
		if !code.IsRazorpayTarget() {
			t.Fatalf("%s: existing plan must stay a valid self-serve target (was IsValid before)", code)
		}
		limits := code.GetLimits()
		if got, want := limits.EffectiveMeteringPriceUSD(), limits.MonthlyPriceUSD; got != want {
			t.Fatalf("%s: metering price %d, want monthly price %d", code, got, want)
		}
		if got, want := code.IsPurchasable(), limits.MonthlyPriceUSD > 0; got != want {
			t.Fatalf("%s: IsPurchasable=%v, want %v", code, got, want)
		}
	}
	if PlanType("not_a_plan").IsRazorpayTarget() || PlanType("not_a_plan").IsAppSumo() {
		t.Fatalf("unknown plan must not be a target or AppSumo")
	}
}

func TestPlanHelpersOnAppSumoPlan(t *testing.T) {
	defs := map[PlanType]PlanLimits{}
	for k, v := range PlanDefinitions {
		defs[k] = v
	}
	defs["appsumo_t1"] = PlanLimits{
		PlanType:         "appsumo_t1",
		MonthlyLOCLimit:  100000,
		Features:         []string{FeatureAppSumoLTD, "byok_required"},
		Unlisted:         true,
		MeteringPriceUSD: 32,
	}
	withPlanDefinitions(t, defs)

	p := PlanType("appsumo_t1")
	if !p.IsAppSumo() {
		t.Fatalf("expected AppSumo")
	}
	if p.IsRazorpayTarget() || p.IsPurchasable() {
		t.Fatalf("AppSumo plan must never be a self-serve target or purchasable")
	}
	if got := p.GetLimits().EffectiveMeteringPriceUSD(); got != 32 {
		t.Fatalf("metering price = %d, want 32", got)
	}
}

func appSumoCatalogJSON(code, flags string, listed string) string {
	listedField := ""
	if listed != "" {
		listedField = `,"listed":` + listed
	}
	return `{"default_plan_code":"free_30k","plans":[
	 {"code":"free_30k","display_name":"Free","active":true,"rank":0,"monthly_price_usd":0,"monthly_loc_limit":30000,"feature_flags":[],"trial_policy":{"enabled":false,"days":0},"envelope_visibility":{"show_price":true}},
	 {"code":"` + code + `","display_name":"X","active":true,"rank":11,"monthly_price_usd":0,"monthly_loc_limit":100000,"feature_flags":[` + flags + `],"trial_policy":{"enabled":false,"days":0},"envelope_visibility":{"show_price":false},"metering_price_usd":32` + listedField + `}]}`
}

func TestValidatePlanCatalogAppSumoRules(t *testing.T) {
	cases := []struct {
		name    string
		json    string
		wantErr string
	}{
		{"valid appsumo plan", appSumoCatalogJSON("appsumo_t1", `"appsumo_ltd"`, "false"), ""},
		{"appsumo prefix must be unlisted", appSumoCatalogJSON("appsumo_t1", `"appsumo_ltd"`, ""), "listed=false"},
		{"appsumo prefix needs flag", appSumoCatalogJSON("appsumo_t1", ``, "false"), "flag"},
		{"flag needs appsumo prefix", appSumoCatalogJSON("ltd_t1", `"appsumo_ltd"`, "false"), "prefix"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParsePlanCatalogJSON([]byte(tc.json))
			if tc.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestSyncPlanDefinitionsCarriesListedAndMeteringPrice(t *testing.T) {
	withPlanDefinitions(t, PlanDefinitions)
	path := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(path, []byte(appSumoCatalogJSON("appsumo_t1", `"appsumo_ltd"`, "false")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SyncPlanDefinitionsFromCatalog(path); err != nil {
		t.Fatalf("sync: %v", err)
	}
	l := PlanType("appsumo_t1").GetLimits()
	if !l.Unlisted || l.MeteringPriceUSD != 32 {
		t.Fatalf("got Unlisted=%v MeteringPriceUSD=%d, want true/32", l.Unlisted, l.MeteringPriceUSD)
	}
	free := PlanFree30K.GetLimits()
	if free.Unlisted || free.MeteringPriceUSD != 0 {
		t.Fatalf("free plan picked up fields it does not declare: %+v", free)
	}
}

// The shipped catalog must still parse and keep its existing plans listed with no metering override.
func TestShippedCatalogExistingPlansUnchanged(t *testing.T) {
	catalog, err := LoadPlanCatalogFromFile("../../config/plan_catalog.json")
	if err != nil {
		t.Fatalf("load shipped catalog: %v", err)
	}
	for _, p := range catalog.Plans {
		if strings.HasPrefix(string(p.Code), "appsumo_") {
			continue
		}
		if !p.IsListed() || p.MeteringPriceUSD != nil {
			t.Fatalf("%s: existing plan must stay listed with no metering override", p.Code)
		}
	}
}

// The Go defaults and config/plan_catalog.json must describe the same AppSumo tiers.
func TestAppSumoTiersMatchShippedCatalog(t *testing.T) {
	catalog, err := LoadPlanCatalogFromFile("../../config/plan_catalog.json")
	if err != nil {
		t.Fatalf("load shipped catalog: %v", err)
	}
	idx := CatalogIndex(catalog)
	for _, want := range appSumoCatalogEntries() {
		got, ok := idx[want.Code]
		if !ok {
			t.Fatalf("%s missing from config/plan_catalog.json", want.Code)
		}
		if got.MonthlyLOCLimit != want.MonthlyLOCLimit || got.MonthlyPriceUSD != 0 || got.IsListed() ||
			got.MeteringPriceUSD == nil || *got.MeteringPriceUSD != *want.MeteringPriceUSD ||
			!got.HasFlag(FeatureAppSumoLTD) || !got.HasFlag("byok_required") || got.TrialPolicy.Enabled {
			t.Fatalf("%s differs between JSON and Go defaults: %+v vs %+v", want.Code, got, want)
		}
	}
	withPlanDefinitions(t, PlanDefinitions)
	if err := SyncPlanDefinitionsFromCatalog("../../config/plan_catalog.json"); err != nil {
		t.Fatalf("sync shipped catalog: %v", err)
	}
	if err := ValidateAppSumoPlansLoaded(); err != nil {
		t.Fatalf("ValidateAppSumoPlansLoaded after syncing shipped catalog: %v", err)
	}
}

func TestTierPlanMapping(t *testing.T) {
	for tier, want := range map[int]PlanType{1: PlanAppSumoT1, 2: PlanAppSumoT2, 3: PlanAppSumoT3, 4: PlanAppSumoT4} {
		got, err := TierPlan(tier)
		if err != nil || got != want || PlanTier(want) != tier {
			t.Fatalf("tier %d: got %s err %v", tier, got, err)
		}
	}
	for _, bad := range []int{0, 5, -1} {
		if _, err := TierPlan(bad); err == nil {
			t.Fatalf("tier %d: expected error", bad)
		}
	}
}

func TestValidateAppSumoPlansLoadedDetectsMissingTier(t *testing.T) {
	defs := map[PlanType]PlanLimits{}
	for k, v := range PlanDefinitions {
		defs[k] = v
	}
	delete(defs, PlanAppSumoT3)
	withPlanDefinitions(t, defs)
	if err := ValidateAppSumoPlansLoaded(); err == nil {
		t.Fatalf("expected an error for a missing tier")
	}
}
