package api

import (
	"reflect"
	"testing"

	"github.com/livereview/internal/license"
)

func planCodes(items []map[string]interface{}) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it["plan_code"].(string))
	}
	return out
}

// The existing plans keep the order they had (ascending LOC) and every item keeps its old fields;
// the only additions are purchasable and source.
func TestGetSortedLOCPlansExistingOrderAndFields(t *testing.T) {
	items := make([]map[string]interface{}, 0)
	for _, it := range getSortedLOCPlans() {
		if it["source"] != "appsumo" {
			items = append(items, it)
		}
	}
	want := []string{"enterprise-selfhosted", "free_30k", "team_32usd", "loc_200k", "loc_400k", "loc_800k", "loc_1600k", "loc_3200k"}
	if got := planCodes(items); !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	wantSource := map[string]string{
		"enterprise-selfhosted": "enterprise", "free_30k": "free", "team_32usd": "razorpay",
		"loc_200k": "razorpay", "loc_400k": "razorpay", "loc_800k": "razorpay", "loc_1600k": "razorpay", "loc_3200k": "razorpay",
	}
	for _, it := range items {
		code := it["plan_code"].(string)
		limits := license.PlanType(code).GetLimits()
		if it["monthly_loc_limit"] != limits.MonthlyLOCLimit || it["monthly_price_usd"] != limits.MonthlyPriceUSD || it["trial_days"] != limits.TrialDays {
			t.Fatalf("%s: existing fields changed: %v", code, it)
		}
		if it["source"] != wantSource[code] {
			t.Fatalf("%s: source = %v, want %s", code, it["source"], wantSource[code])
		}
		if it["purchasable"] != (limits.MonthlyPriceUSD > 0) {
			t.Fatalf("%s: purchasable = %v", code, it["purchasable"])
		}
		if len(it) != 6 {
			t.Fatalf("%s: unexpected field set %v", code, it)
		}
	}
}

// Plans with equal LOC limits come from a map; the order must not depend on map iteration.
func TestGetSortedLOCPlansDeterministicWithTies(t *testing.T) {
	saved := license.PlanDefinitions
	t.Cleanup(func() { license.PlanDefinitions = saved })
	defs := map[license.PlanType]license.PlanLimits{}
	for k, v := range saved {
		defs[k] = v
	}
	defs["appsumo_t1"] = license.PlanLimits{PlanType: "appsumo_t1", MonthlyLOCLimit: 100000, Unlisted: true,
		Features: []string{license.FeatureAppSumoLTD}}
	license.PlanDefinitions = defs
	// Every AppSumo tier ties on LOC with a listed slab; the listed slab must come first each time.
	want := map[string]string{"appsumo_t1": "team_32usd", "appsumo_t2": "loc_200k", "appsumo_t3": "loc_400k", "appsumo_t4": "loc_800k"}
	pos := map[string]int{}
	for i, c := range planCodes(getSortedLOCPlans()) {
		pos[c] = i
	}
	for as, slab := range want {
		if pos[as] != pos[slab]+1 {
			t.Fatalf("%s must sort right after %s: %v", as, slab, planCodes(getSortedLOCPlans()))
		}
	}

	first := planCodes(getSortedLOCPlans())
	for i := 0; i < 50; i++ {
		if got := planCodes(getSortedLOCPlans()); !reflect.DeepEqual(got, first) {
			t.Fatalf("run %d: order %v differs from %v", i, got, first)
		}
	}
	// The listed slab comes before the unlisted AppSumo plan at the same LOC.
	idx := map[string]int{}
	for i, c := range first {
		idx[c] = i
	}
	if idx["team_32usd"] > idx["appsumo_t1"] {
		t.Fatalf("listed team_32usd must sort before unlisted appsumo_t1: %v", first)
	}
	for _, it := range getSortedLOCPlans() {
		if it["plan_code"] == "appsumo_t1" && (it["purchasable"] != false || it["source"] != "appsumo") {
			t.Fatalf("appsumo item fields wrong: %v", it)
		}
	}
}
