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
	plan := "Inactive"
	if limits != nil && limits.HasActiveSubscription {
		plan = "Factory Subscription"
	}
	tierName := ""
	if limits != nil {
		switch strings.TrimSpace(limits.OveragePreference) {
		case "droidCore":
			tierName = "Overage: Droid Core"
		case "extraUsage":
			tierName = "Overage: Extra Usage"
		case "":
		default:
			tierName = "Overage: " + strings.TrimSpace(limits.OveragePreference)
		}
	}

	resp := map[string]any{
		"subscription": map[string]any{
			"plan":     plan,
			"tierName": tierName,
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
			groups = append(groups, map[string]any{
				"displayName": "Droid Core",
				"buckets":     coreBuckets,
			})
		}
	}
	resp["groups"] = groups
	return resp
}

func buildLimitTierBuckets(tier *factoryLimitTier) []map[string]any {
	if tier == nil {
		return nil
	}
	type namedWindow struct {
		label string
		win   *factoryLimitWindow
	}
	windows := []namedWindow{
		{label: "5h", win: tier.FiveHour},
		{label: "Weekly", win: tier.Weekly},
		{label: "Monthly", win: tier.Monthly},
	}
	buckets := make([]map[string]any, 0, len(windows))
	for _, item := range windows {
		if item.win == nil {
			continue
		}
		used := math.Max(0, math.Min(100, item.win.UsedPercent))
		remaining := math.Round((100.0-used)*100) / 10000.0
		bucket := map[string]any{
			"window":            item.label,
			"remainingFraction": remaining,
			"description":       fmt.Sprintf("%.0f%% used", used),
		}
		if reset := strings.TrimSpace(item.win.WindowEnd); reset != "" {
			bucket["resetTime"] = reset
		}
		buckets = append(buckets, bucket)
	}
	return buckets
}
