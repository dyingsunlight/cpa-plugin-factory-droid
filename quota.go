package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
)

func handleQuotaIdentifier() ([]byte, bool) {
	return okEnvelope(map[string]any{
		"identifier": "factory-anthropic",
	})
}

func handleQuotaDescribe() ([]byte, bool) {
	return okEnvelope(map[string]any{
		"supported_providers": []string{"factory-anthropic", "factory"},
		"display_name":        "Factory Droid",
		"supports_reset":      false,
	})
}

func handleQuotaFetch(reqBytes []byte) ([]byte, bool) {
	var req struct {
		AuthIndex      string            `json:"auth_index"`
		AuthID         string            `json:"auth_id"`
		Provider       string            `json:"provider"`
		StorageJSON    []byte            `json:"storage_json"`
		Metadata       map[string]any    `json:"metadata"`
		Attributes     map[string]string `json:"attributes"`
		HostCallbackID string            `json:"host_callback_id"`
	}
	if err := json.Unmarshal(reqBytes, &req); err != nil {
		return errorEnvelope("invalid_request", err.Error(), http.StatusBadRequest), false
	}

	var cfg factoryAuthFile
	if len(req.StorageJSON) > 0 {
		_ = json.Unmarshal(req.StorageJSON, &cfg)
	}
	if cfg.APIKey == "" && cfg.AccessToken == "" && cfg.RefreshToken == "" && cfg.Source == "" && strings.TrimSpace(req.AuthIndex) != "" {
		if got, errGet := hostAuthGet(strings.TrimSpace(req.AuthIndex)); errGet == nil && len(got.JSON) > 0 {
			_ = json.Unmarshal(got.JSON, &cfg)
		}
	}
	if cfg.Source == "" {
		if src, ok := req.Metadata["source"].(string); ok {
			cfg.Source = src
		}
	}

	var limits *factoryBillingLimits
	var errFetch error
	for attempt := 0; attempt < 2; attempt++ {
		creds, updatedCfg, errCred := resolveCredentials(cfg, req.HostCallbackID, attempt > 0)
		if errCred != nil {
			return errorEnvelope("authentication_error", errCred.Error(), http.StatusUnauthorized), false
		}
		persistRotatedAuthIfNeeded(req.AuthID, updatedCfg)

		var statusCode int
		limits, statusCode, errFetch = fetchFactoryBillingLimits(req.HostCallbackID, creds)
		if errFetch != nil && statusCode == http.StatusUnauthorized && attempt == 0 && !creds.IsAPIKey {
			continue
		}
		break
	}
	if errFetch != nil {
		return errorEnvelope("quota_fetch_failed", errFetch.Error(), http.StatusBadGateway), false
	}

	return okEnvelope(buildQuotaFetchResponse(limits))
}

func handleQuotaReset() ([]byte, bool) {
	return okEnvelope(map[string]any{
		"success": false,
		"message": "Factory Droid quota resets automatically per billing window.",
	})
}

func buildQuotaFetchResponse(limits *factoryBillingLimits) map[string]any {
	// The management panel shows tierName before plan, so both carry the
	// subscription state; the overage preference goes into the Droid Core group.
	plan := "Inactive"
	if limits != nil && limits.HasActiveSubscription {
		plan = "Factory Subscription"
	}
	overage := ""
	if limits != nil {
		switch strings.TrimSpace(limits.OveragePreference) {
		case "droidCore":
			overage = "Droid Core"
		case "extraUsage":
			overage = "Extra Usage"
		default:
			overage = strings.TrimSpace(limits.OveragePreference)
		}
	}

	resp := map[string]any{
		"subscription": map[string]any{
			"plan":     plan,
			"tierName": plan,
		},
	}

	if limits != nil && (limits.ExtraUsageAllowed || limits.ExtraUsageBalanceCents > 0) {
		resp["summary"] = []map[string]any{
			{
				"key":      "extra_usage_balance",
				"label":    "Extra Usage Balance",
				"value":    float64(limits.ExtraUsageBalanceCents) / 100.0,
				"format":   "currency",
				"currency": "USD",
			},
		}
	}

	groups := make([]map[string]any, 0, 2)
	if limits != nil && limits.Limits != nil {
		if stdBuckets := buildLimitTierBuckets(limits.Limits.Standard); len(stdBuckets) > 0 {
			groups = append(groups, map[string]any{
				"displayName": "Standard",
				"buckets":     stdBuckets,
			})
		}
		if coreBuckets := buildLimitTierBuckets(limits.Limits.Core); len(coreBuckets) > 0 {
			core := map[string]any{
				"displayName": "Droid Core",
				"buckets":     coreBuckets,
			}
			if overage != "" {
				core["description"] = "Overage preference: " + overage
			}
			groups = append(groups, core)
		}
	}
	resp["groups"] = groups
	return resp
}

func buildLimitTierBuckets(tier *factoryLimitTier) []map[string]any {
	if tier == nil {
		return nil
	}
	// window uses the keys the panel recognizes for ordering; displayName is the
	// row label (the panel falls back to description, then window, without it).
	type namedWindow struct {
		window string
		label  string
		win    *factoryLimitWindow
	}
	windows := []namedWindow{
		{window: "5h", label: "5-hour", win: tier.FiveHour},
		{window: "weekly", label: "Weekly", win: tier.Weekly},
		{window: "monthly", label: "Monthly", win: tier.Monthly},
	}
	buckets := make([]map[string]any, 0, len(windows))
	for _, item := range windows {
		if item.win == nil {
			continue
		}
		used := math.Max(0, math.Min(100, item.win.UsedPercent))
		remaining := math.Round((100.0-used)*100) / 10000.0
		description := fmt.Sprintf("%.0f%% used", used)
		reset := strings.TrimSpace(item.win.WindowEnd)
		if reset == "" {
			description += " (window not started)"
		}
		bucket := map[string]any{
			"window":            item.window,
			"displayName":       item.label,
			"remainingFraction": remaining,
			"description":       description,
		}
		if reset != "" {
			bucket["resetTime"] = reset
		}
		buckets = append(buckets, bucket)
	}
	return buckets
}
