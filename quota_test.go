package main

import (
	"encoding/json"
	"testing"
)

func TestBuildQuotaFetchResponseLabels(t *testing.T) {
	raw := `{"hasActiveSubscription":true,"overagePreference":"droidCore","extraUsageAllowed":true,"extraUsageBalanceCents":0,
	"limits":{"standard":{"fiveHour":{"usedPercent":12,"windowEnd":"2026-11-29T20:01:17.190Z"},"weekly":{"usedPercent":19,"windowEnd":"2026-12-06T09:15:50.142Z"},"monthly":{"usedPercent":33,"windowEnd":"2026-12-13T08:28:42.184Z"}},
	"core":{"fiveHour":{"usedPercent":0,"windowEnd":null},"weekly":{"usedPercent":10,"windowEnd":"2026-11-30T10:07:00.955Z"},"monthly":{"usedPercent":4,"windowEnd":"2026-12-23T10:07:00.955Z"}}}}`
	var limits factoryBillingLimits
	if err := json.Unmarshal([]byte(raw), &limits); err != nil {
		t.Fatal(err)
	}
	resp := buildQuotaFetchResponse(&limits)

	sub := resp["subscription"].(map[string]any)
	if sub["tierName"] != "Factory Subscription" || sub["plan"] != "Factory Subscription" {
		t.Fatalf("subscription = %v", sub)
	}

	groups := resp["groups"].([]map[string]any)
	if len(groups) != 2 {
		t.Fatalf("groups = %d", len(groups))
	}
	wantWindows := []string{"5h", "weekly", "monthly"}
	wantStandardDesc := []string{"5-hour", "Weekly", "Monthly"}
	wantCoreDesc := []string{"5-hour (not started)", "Weekly", "Monthly"}
	for gi, g := range groups {
		buckets := g["buckets"].([]map[string]any)
		if len(buckets) != 3 {
			t.Fatalf("%v buckets = %d", g["displayName"], len(buckets))
		}
		wantDesc := wantStandardDesc
		if gi == 1 {
			wantDesc = wantCoreDesc
		}
		for i, b := range buckets {
			if b["window"] != wantWindows[i] || b["description"] != wantDesc[i] {
				t.Fatalf("%v bucket %d = %v", g["displayName"], i, b)
			}
		}
	}
	if groups[0]["displayName"] != "Standard" {
		t.Fatalf("standard displayName = %v", groups[0]["displayName"])
	}
	if groups[1]["displayName"] != "Droid Core (Overage: Droid Core)" {
		t.Fatalf("core displayName = %v", groups[1]["displayName"])
	}
	core5h := groups[1]["buckets"].([]map[string]any)[0]
	if _, ok := core5h["resetTime"]; ok {
		t.Fatalf("core 5h unexpectedly has resetTime = %v", core5h)
	}
	if std := groups[0]["buckets"].([]map[string]any)[2]; std["remainingFraction"] != 0.67 {
		t.Fatalf("standard monthly remaining = %v", std["remainingFraction"])
	}
}
