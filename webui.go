package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	mgmtRouteAccounts   = "/v0/management/plugins/factory-droid/accounts"
	mgmtRouteSave       = "/v0/management/plugins/factory-droid/accounts/save"
	mgmtRouteToggle     = "/v0/management/plugins/factory-droid/accounts/toggle"
	mgmtRouteTest       = "/v0/management/plugins/factory-droid/accounts/test"
	mgmtRouteOAuthStart = "/v0/management/plugins/factory-droid/oauth/start"
	mgmtRouteOAuthPoll  = "/v0/management/plugins/factory-droid/oauth/poll"
	resourcePathUI      = "/v0/resource/plugins/factory-anthropic/ui"
)

type managementRPCRequest struct {
	Method         string      `json:"Method"`
	Path           string      `json:"Path"`
	Headers        http.Header `json:"Headers"`
	Query          url.Values  `json:"Query"`
	Body           []byte      `json:"Body"`
	HostCallbackID string      `json:"host_callback_id"`
}

type managementRPCResponse struct {
	StatusCode int         `json:"StatusCode"`
	Headers    http.Header `json:"Headers"`
	Body       []byte      `json:"Body"`
}

type webOAuthSession struct {
	DeviceCode string
	UserCode   string
	ExpiresAt  time.Time
}

var (
	webOAuthMu       sync.Mutex
	webOAuthSessions = map[string]webOAuthSession{}
)

func handleManagementRegister() ([]byte, bool) {
	if pluginFlavor != "anthropic" {
		return okEnvelope(map[string]any{})
	}
	return okEnvelope(map[string]any{
		"routes": []map[string]any{
			{"Method": http.MethodGet, "Path": "/plugins/factory-droid/accounts"},
			{"Method": http.MethodPost, "Path": "/plugins/factory-droid/accounts/save"},
			{"Method": http.MethodPost, "Path": "/plugins/factory-droid/accounts/toggle"},
			{"Method": http.MethodPost, "Path": "/plugins/factory-droid/accounts/test"},
			{"Method": http.MethodPost, "Path": "/plugins/factory-droid/oauth/start"},
			{"Method": http.MethodPost, "Path": "/plugins/factory-droid/oauth/poll"},
		},
		"resources": []map[string]any{
			{
				"Path":        "/ui",
				"Menu":        "Factory Droid",
				"Description": "Manage Factory Droid credentials (WorkOS OAuth Login, API Keys, and OAuth tokens).",
			},
		},
	})
}

func handleManagementRequest(reqBytes []byte) ([]byte, bool) {
	var req managementRPCRequest
	if err := json.Unmarshal(reqBytes, &req); err != nil {
		return errorEnvelope("invalid_request", err.Error(), http.StatusBadRequest), false
	}

	path := strings.TrimRight(strings.TrimSpace(req.Path), "/")
	method := strings.ToUpper(strings.TrimSpace(req.Method))

	if method == http.MethodGet && (path == resourcePathUI || strings.HasSuffix(path, "/ui")) {
		return okEnvelope(managementRPCResponse{
			StatusCode: http.StatusOK,
			Headers: http.Header{
				"Content-Type":  {"text/html; charset=utf-8"},
				"Cache-Control": {"no-store"},
			},
			Body: []byte(factoryWebUIHTML),
		})
	}

	switch {
	case method == http.MethodGet && path == mgmtRouteAccounts:
		return okEnvelope(mgmtHandleListAccounts())
	case method == http.MethodPost && path == mgmtRouteSave:
		return okEnvelope(mgmtHandleSaveAccount(req))
	case method == http.MethodPost && path == mgmtRouteToggle:
		return okEnvelope(mgmtHandleToggleAccount(req))
	case method == http.MethodPost && path == mgmtRouteTest:
		return okEnvelope(mgmtHandleTestAccount(req))
	case method == http.MethodPost && path == mgmtRouteOAuthStart:
		return okEnvelope(mgmtHandleOAuthStart(req))
	case method == http.MethodPost && path == mgmtRouteOAuthPoll:
		return okEnvelope(mgmtHandleOAuthPoll(req))
	default:
		return okEnvelope(jsonMgmtResp(http.StatusNotFound, map[string]any{
			"error": "route not found",
		}))
	}
}

func jsonMgmtResp(status int, payload any) managementRPCResponse {
	body, _ := json.Marshal(payload)
	return managementRPCResponse{
		StatusCode: status,
		Headers: http.Header{
			"Content-Type":  {"application/json; charset=utf-8"},
			"Cache-Control": {"no-store"},
		},
		Body: body,
	}
}

type accountSummary struct {
	FileName      string   `json:"file_name"`
	AuthIndex     string   `json:"auth_index"`
	Label         string   `json:"label"`
	Mode          string   `json:"mode"`
	MaskedSecret  string   `json:"masked_secret"`
	OrgID         string   `json:"org_id,omitempty"`
	BaseURL       string   `json:"base_url"`
	Email         string   `json:"email,omitempty"`
	Prefix        string   `json:"prefix,omitempty"`
	ProxyURL      string   `json:"proxy_url,omitempty"`
	Disabled      bool     `json:"disabled"`
	Status        string   `json:"status,omitempty"`
	StatusMessage string   `json:"status_message,omitempty"`
	ExpiresAt     string   `json:"expires_at,omitempty"`
	Expired       bool     `json:"expired,omitempty"`
	HasRefresh    bool     `json:"has_refresh,omitempty"`
	Flavors       []string `json:"flavors"`
}

func isFactoryAuthEntry(entry hostAuthFileEntry) bool {
	p := strings.ToLower(strings.TrimSpace(entry.Provider))
	t := strings.ToLower(strings.TrimSpace(entry.Type))
	return strings.HasPrefix(p, "factory") || t == "factory"
}

func flavorFromEntry(entry hostAuthFileEntry) string {
	p := strings.ToLower(strings.TrimSpace(entry.Provider))
	if strings.HasPrefix(p, "factory-") {
		return strings.TrimPrefix(p, "factory-")
	}
	if idx := strings.LastIndex(entry.ID, "#"); idx > 0 && idx+1 < len(entry.ID) {
		return entry.ID[idx+1:]
	}
	return p
}

func baseFileNameForEntry(entry hostAuthFileEntry) string {
	name := strings.TrimSpace(entry.Name)
	if name == "" && strings.TrimSpace(entry.Path) != "" {
		name = filepath.Base(entry.Path)
	}
	if name == "" {
		name = strings.TrimSpace(entry.ID)
	}
	if idx := strings.Index(name, "#"); idx > 0 {
		name = name[:idx]
	}
	return filepath.Base(name)
}

func mgmtHandleListAccounts() managementRPCResponse {
	listed, err := hostAuthList()
	if err != nil {
		return jsonMgmtResp(http.StatusInternalServerError, map[string]any{
			"error": err.Error(),
		})
	}

	type grouped struct {
		primary hostAuthFileEntry
		flavors map[string]bool
	}
	byFile := map[string]*grouped{}
	for _, entry := range listed.Files {
		if !isFactoryAuthEntry(entry) {
			continue
		}
		fileName := baseFileNameForEntry(entry)
		g, ok := byFile[fileName]
		if !ok {
			g = &grouped{
				primary: entry,
				flavors: map[string]bool{},
			}
			byFile[fileName] = g
		}
		fl := flavorFromEntry(entry)
		if fl != "" {
			g.flavors[fl] = true
		}
		// Prefer anthropic entry as primary when present.
		if fl == "anthropic" {
			g.primary = entry
		}
	}

	accounts := make([]accountSummary, 0, len(byFile))
	for fileName, g := range byFile {
		entry := g.primary
		var cfg factoryAuthFile
		if strings.TrimSpace(entry.AuthIndex) != "" {
			if got, errGet := hostAuthGet(entry.AuthIndex); errGet == nil && len(got.JSON) > 0 {
				_ = json.Unmarshal(got.JSON, &cfg)
			}
		}

		mode := "oauth"
		masked := ""
		var exp time.Time
		hasRefresh := strings.TrimSpace(cfg.RefreshToken) != ""
		if strings.TrimSpace(cfg.APIKey) != "" {
			mode = "api_key"
			masked = maskSecret(cfg.APIKey)
		} else if strings.EqualFold(strings.TrimSpace(cfg.Source), "keychain") {
			mode = "keychain"
			masked = "macOS Keychain"
		} else {
			mode = "oauth"
			masked = maskSecret(firstNonEmpty(cfg.AccessToken, cfg.RefreshToken))
			exp, _ = parseJWTExpiryAndOrg(cfg.AccessToken)
		}

		flavors := make([]string, 0, len(g.flavors))
		for _, order := range []string{"anthropic", "responses", "chat"} {
			if g.flavors[order] {
				flavors = append(flavors, order)
			}
		}

		summary := accountSummary{
			FileName:      fileName,
			AuthIndex:     entry.AuthIndex,
			Label:         firstNonEmpty(cfg.Label, entry.Label, fileName),
			Mode:          mode,
			MaskedSecret:  masked,
			OrgID:         strings.TrimSpace(cfg.OrgID),
			BaseURL:       normalizeFactoryBaseURL(cfg.BaseURL),
			Email:         firstNonEmpty(cfg.Email, entry.Email),
			Prefix:        strings.TrimSpace(cfg.Prefix),
			ProxyURL:      strings.TrimSpace(cfg.ProxyURL),
			Disabled:      cfg.Disabled || entry.Disabled,
			Status:        entry.Status,
			StatusMessage: entry.StatusMessage,
			HasRefresh:    hasRefresh,
			Flavors:       flavors,
		}
		if !exp.IsZero() {
			summary.ExpiresAt = exp.Format(time.RFC3339)
			summary.Expired = time.Now().UTC().After(exp)
		}
		accounts = append(accounts, summary)
	}

	sort.Slice(accounts, func(i, j int) bool {
		return strings.ToLower(accounts[i].FileName) < strings.ToLower(accounts[j].FileName)
	})

	return jsonMgmtResp(http.StatusOK, map[string]any{
		"version":     pluginVersion,
		"model_count": len(allFactoryModels()),
		"accounts":    accounts,
	})
}

func allFactoryModels() []modelSpec {
	out := make([]modelSpec, 0, len(anthropicModels)+len(responsesModels)+len(chatModels))
	out = append(out, anthropicModels...)
	out = append(out, responsesModels...)
	out = append(out, chatModels...)
	return out
}

func mgmtHandleSaveAccount(req managementRPCRequest) managementRPCResponse {
	var body struct {
		FileName     string `json:"file_name"`
		AuthIndex    string `json:"auth_index"`
		Mode         string `json:"mode"` // "api_key" or "oauth"
		Label        string `json:"label"`
		APIKey       string `json:"api_key"`
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		OrgID        string `json:"org_id"`
		BaseURL      string `json:"base_url"`
		Prefix       string `json:"prefix"`
		ProxyURL     string `json:"proxy_url"`
		Disabled     bool   `json:"disabled"`
		Verify       bool   `json:"verify"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "invalid JSON body: " + err.Error()})
	}

	var existing factoryAuthFile
	isEdit := strings.TrimSpace(body.AuthIndex) != "" && strings.TrimSpace(body.FileName) != ""
	if isEdit {
		if got, errGet := hostAuthGet(strings.TrimSpace(body.AuthIndex)); errGet == nil && len(got.JSON) > 0 {
			_ = json.Unmarshal(got.JSON, &existing)
		}
	}

	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		if strings.TrimSpace(body.APIKey) != "" || strings.TrimSpace(existing.APIKey) != "" {
			mode = "api_key"
		} else {
			mode = "oauth"
		}
	}

	cfg := existing
	cfg.Type = "factory"
	cfg.Source = ""
	cfg.KeychainPath = ""
	cfg.Label = strings.TrimSpace(body.Label)
	cfg.Prefix = strings.TrimSpace(body.Prefix)
	cfg.ProxyURL = strings.TrimSpace(body.ProxyURL)
	cfg.Disabled = body.Disabled

	var whoami *droidWhoami

	switch mode {
	case "api_key":
		apiKey := strings.TrimSpace(body.APIKey)
		if apiKey == "" {
			apiKey = strings.TrimSpace(existing.APIKey)
		}
		if apiKey == "" {
			return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "api_key is required"})
		}
		cfg.APIKey = apiKey
		cfg.AccessToken = ""
		cfg.RefreshToken = ""
		cfg.OrgID = ""
		cfg.BaseURL = normalizeFactoryBaseURL(firstNonEmpty(body.BaseURL, existing.BaseURL, "https://prem.factory.ai"))
		if cfg.Label == "" {
			cfg.Label = "Factory Droid (API Key)"
		}
		if body.Verify {
			var errWhoami error
			whoami, errWhoami = fetchFactoryWhoami(req.HostCallbackID, apiKey, true)
			if errWhoami != nil {
				return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "Verification failed: " + errWhoami.Error()})
			}
			if strings.TrimSpace(body.BaseURL) == "" && whoami != nil && strings.TrimSpace(whoami.PremBaseHostV2) != "" {
				cfg.BaseURL = normalizeFactoryBaseURL(whoami.PremBaseHostV2)
			}
		}

	case "oauth":
		accessToken := strings.TrimSpace(body.AccessToken)
		refreshToken := strings.TrimSpace(body.RefreshToken)
		if accessToken == "" {
			accessToken = strings.TrimSpace(existing.AccessToken)
		}
		if refreshToken == "" {
			refreshToken = strings.TrimSpace(existing.RefreshToken)
		}
		if accessToken == "" && refreshToken == "" {
			return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "access_token or refresh_token is required"})
		}
		// If only refresh_token was provided (or access_token is expired), refresh immediately.
		exp, _ := parseJWTExpiryAndOrg(accessToken)
		if (accessToken == "" || (!exp.IsZero() && time.Now().UTC().After(exp))) && refreshToken != "" {
			newAccess, newRefresh, _, errRefresh := workosRefreshTokens(req.HostCallbackID, refreshToken)
			if errRefresh != nil {
				return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "Token refresh failed: " + errRefresh.Error()})
			}
			accessToken = newAccess
			refreshToken = newRefresh
		}

		cfg.APIKey = ""
		cfg.AccessToken = accessToken
		cfg.RefreshToken = refreshToken

		_, jwtOrg, jwtEmail, jwtSub := parseJWTClaims(accessToken)
		if body.Verify || strings.TrimSpace(body.OrgID) == "" || strings.TrimSpace(body.BaseURL) == "" {
			w, errWhoami := fetchFactoryWhoami(req.HostCallbackID, accessToken, false)
			if errWhoami != nil && body.Verify {
				return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "Verification failed: " + errWhoami.Error()})
			}
			whoami = w
		}
		orgID := firstNonEmpty(body.OrgID, existing.OrgID)
		if orgID == "" && whoami != nil {
			orgID = strings.TrimSpace(whoami.OrgID)
		}
		if orgID == "" {
			orgID = jwtOrg
		}
		cfg.OrgID = orgID

		baseURL := firstNonEmpty(body.BaseURL, existing.BaseURL)
		if baseURL == "" && whoami != nil {
			baseURL = strings.TrimSpace(whoami.PremBaseHostV2)
		}
		cfg.BaseURL = normalizeFactoryBaseURL(baseURL)

		if jwtEmail != "" {
			cfg.Email = jwtEmail
		}
		if jwtSub != "" {
			cfg.UserID = jwtSub
		}
		if whoami != nil {
			if strings.TrimSpace(whoami.Email) != "" {
				cfg.Email = strings.TrimSpace(whoami.Email)
			}
			if strings.TrimSpace(whoami.UserID) != "" {
				cfg.UserID = strings.TrimSpace(whoami.UserID)
			}
		}
		if cfg.Label == "" {
			if cfg.Email != "" {
				cfg.Label = "Factory Droid (" + cfg.Email + ")"
			} else {
				cfg.Label = "Factory Droid (OAuth)"
			}
		}

	default:
		return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "unsupported mode: " + mode})
	}

	fileName := strings.TrimSpace(body.FileName)
	if fileName == "" {
		slug := firstNonEmpty(cfg.Email, cfg.Label, generateRandomHex(4))
		fileName = sanitizeAuthFileName("factory-" + slug)
	} else {
		fileName = sanitizeAuthFileName(fileName)
	}

	rawJSON, errMarshal := json.MarshalIndent(cfg, "", "  ")
	if errMarshal != nil {
		return jsonMgmtResp(http.StatusInternalServerError, map[string]any{"error": errMarshal.Error()})
	}
	saved, errSave := hostAuthSave(fileName, rawJSON)
	if errSave != nil {
		return jsonMgmtResp(http.StatusInternalServerError, map[string]any{"error": "save failed: " + errSave.Error()})
	}

	return jsonMgmtResp(http.StatusOK, map[string]any{
		"ok":        true,
		"file_name": saved.Name,
		"base_url":  cfg.BaseURL,
		"org_id":    cfg.OrgID,
		"whoami":    whoami,
	})
}

func mgmtHandleToggleAccount(req managementRPCRequest) managementRPCResponse {
	var body struct {
		AuthIndex string `json:"auth_index"`
		Disabled  bool   `json:"disabled"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
	}
	if strings.TrimSpace(body.AuthIndex) == "" {
		return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "auth_index is required"})
	}
	got, errGet := hostAuthGet(strings.TrimSpace(body.AuthIndex))
	if errGet != nil {
		return jsonMgmtResp(http.StatusNotFound, map[string]any{"error": errGet.Error()})
	}
	var cfg factoryAuthFile
	if err := json.Unmarshal(got.JSON, &cfg); err != nil {
		return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "invalid auth file JSON"})
	}
	cfg.Disabled = body.Disabled
	rawJSON, errMarshal := json.MarshalIndent(cfg, "", "  ")
	if errMarshal != nil {
		return jsonMgmtResp(http.StatusInternalServerError, map[string]any{"error": errMarshal.Error()})
	}
	fileName := sanitizeAuthFileName(firstNonEmpty(got.Name, filepath.Base(got.Path)))
	if _, errSave := hostAuthSave(fileName, rawJSON); errSave != nil {
		return jsonMgmtResp(http.StatusInternalServerError, map[string]any{"error": errSave.Error()})
	}
	return jsonMgmtResp(http.StatusOK, map[string]any{
		"ok":        true,
		"file_name": fileName,
		"disabled":  cfg.Disabled,
	})
}

func mgmtHandleTestAccount(req managementRPCRequest) managementRPCResponse {
	var body struct {
		AuthIndex    string `json:"auth_index"`
		APIKey       string `json:"api_key"`
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		BaseURL      string `json:"base_url"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
	}

	var cfg factoryAuthFile
	var fileName string
	if strings.TrimSpace(body.AuthIndex) != "" {
		got, errGet := hostAuthGet(strings.TrimSpace(body.AuthIndex))
		if errGet != nil {
			return jsonMgmtResp(http.StatusNotFound, map[string]any{"error": errGet.Error()})
		}
		if err := json.Unmarshal(got.JSON, &cfg); err != nil {
			return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "invalid auth file JSON"})
		}
		fileName = got.Name
	} else {
		cfg = factoryAuthFile{
			Type:         "factory",
			APIKey:       strings.TrimSpace(body.APIKey),
			AccessToken:  strings.TrimSpace(body.AccessToken),
			RefreshToken: strings.TrimSpace(body.RefreshToken),
			BaseURL:      strings.TrimSpace(body.BaseURL),
		}
	}

	creds, updatedCfg, errCred := resolveCredentials(cfg, req.HostCallbackID, false)
	if errCred != nil {
		return jsonMgmtResp(http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": errCred.Error(),
		})
	}
	if updatedCfg != nil && fileName != "" {
		persistRotatedAuthIfNeeded(fileName, updatedCfg)
	}

	whoami, errWhoami := fetchFactoryWhoami(req.HostCallbackID, creds.BearerToken, creds.IsAPIKey)
	if errWhoami != nil {
		return jsonMgmtResp(http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": errWhoami.Error(),
		})
	}

	return jsonMgmtResp(http.StatusOK, map[string]any{
		"ok":       true,
		"base_url": creds.BaseURL,
		"org_id":   firstNonEmpty(whoami.OrgID, creds.OrgID),
		"whoami":   whoami,
	})
}

func pruneExpiredWebOAuthSessionsLocked(now time.Time) {
	for id, sess := range webOAuthSessions {
		if now.After(sess.ExpiresAt) {
			delete(webOAuthSessions, id)
		}
	}
}

func mgmtHandleOAuthStart(req managementRPCRequest) managementRPCResponse {
	deviceResp, err := workosStartDeviceFlow(req.HostCallbackID)
	if err != nil {
		return jsonMgmtResp(http.StatusBadGateway, map[string]any{"error": err.Error()})
	}
	sessionID := generateRandomHex(16)
	now := time.Now().UTC()
	expiresAt := now.Add(time.Duration(deviceResp.ExpiresIn) * time.Second)

	webOAuthMu.Lock()
	pruneExpiredWebOAuthSessionsLocked(now)
	webOAuthSessions[sessionID] = webOAuthSession{
		DeviceCode: deviceResp.DeviceCode,
		UserCode:   deviceResp.UserCode,
		ExpiresAt:  expiresAt,
	}
	webOAuthMu.Unlock()

	return jsonMgmtResp(http.StatusOK, map[string]any{
		"session_id":                sessionID,
		"user_code":                 deviceResp.UserCode,
		"verification_uri":          deviceResp.VerificationURI,
		"verification_uri_complete": firstNonEmpty(deviceResp.VerificationURIComplete, deviceResp.VerificationURI),
		"expires_in":                deviceResp.ExpiresIn,
		"interval":                  deviceResp.Interval,
	})
}

func mgmtHandleOAuthPoll(req managementRPCRequest) managementRPCResponse {
	var body struct {
		SessionID string `json:"session_id"`
		Label     string `json:"label"`
		BaseURL   string `json:"base_url"`
		Prefix    string `json:"prefix"`
		ProxyURL  string `json:"proxy_url"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return jsonMgmtResp(http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
	}
	sessionID := strings.TrimSpace(body.SessionID)
	webOAuthMu.Lock()
	sess, ok := webOAuthSessions[sessionID]
	webOAuthMu.Unlock()
	if !ok {
		return jsonMgmtResp(http.StatusNotFound, map[string]any{
			"status": "error",
			"error":  "Login session not found or expired.",
		})
	}
	if time.Now().UTC().After(sess.ExpiresAt) {
		webOAuthMu.Lock()
		delete(webOAuthSessions, sessionID)
		webOAuthMu.Unlock()
		return jsonMgmtResp(http.StatusOK, map[string]any{
			"status": "error",
			"error":  "Login session expired. Please start again.",
		})
	}

	status, accessToken, refreshToken, errMsg, err := workosPollDeviceFlow(req.HostCallbackID, sess.DeviceCode)
	if err != nil {
		return jsonMgmtResp(http.StatusBadGateway, map[string]any{
			"status": "error",
			"error":  err.Error(),
		})
	}
	if status == "pending" {
		return jsonMgmtResp(http.StatusOK, map[string]any{
			"status": "pending",
		})
	}

	webOAuthMu.Lock()
	delete(webOAuthSessions, sessionID)
	webOAuthMu.Unlock()

	if status != "success" {
		return jsonMgmtResp(http.StatusOK, map[string]any{
			"status": "error",
			"error":  firstNonEmpty(errMsg, "Factory authorization failed"),
		})
	}

	fileName, cfg, whoami := buildFactoryAuthFileFromTokens(req.HostCallbackID, accessToken, refreshToken, body.Label, body.BaseURL, "")
	cfg.Prefix = strings.TrimSpace(body.Prefix)
	cfg.ProxyURL = strings.TrimSpace(body.ProxyURL)

	rawJSON, errMarshal := json.MarshalIndent(cfg, "", "  ")
	if errMarshal != nil {
		return jsonMgmtResp(http.StatusInternalServerError, map[string]any{
			"status": "error",
			"error":  errMarshal.Error(),
		})
	}
	saved, errSave := hostAuthSave(fileName, rawJSON)
	if errSave != nil {
		return jsonMgmtResp(http.StatusInternalServerError, map[string]any{
			"status": "error",
			"error":  "save failed: " + errSave.Error(),
		})
	}
	return jsonMgmtResp(http.StatusOK, map[string]any{
		"status":    "success",
		"file_name": saved.Name,
		"label":     cfg.Label,
		"base_url":  cfg.BaseURL,
		"org_id":    cfg.OrgID,
		"whoami":    whoami,
	})
}

const factoryWebUIHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Factory Droid Credentials</title>
<style>
:root{
  --bg:#f8fafc;--card:#ffffff;--border:#e2e8f0;--text:#0f172a;--muted:#64748b;
  --accent:#2563eb;--accent-hover:#1d4ed8;--danger:#dc2626;--danger-bg:#fef2f2;
  --ok:#15803d;--ok-bg:#f0fdf4;--warn:#b45309;--warn-bg:#fffbeb;--input:#ffffff;
  --code-bg:#f1f5f9;--shadow:0 1px 3px rgba(15,23,42,.08);
}
@media(prefers-color-scheme:dark){
  :root{
    --bg:#0b1120;--card:#111827;--border:#1f2937;--text:#f1f5f9;--muted:#94a3b8;
    --accent:#3b82f6;--accent-hover:#2563eb;--danger:#f87171;--danger-bg:#2a1215;
    --ok:#4ade80;--ok-bg:#0d2818;--warn:#fbbf24;--warn-bg:#2b2108;--input:#0f172a;
    --code-bg:#1e293b;--shadow:0 1px 4px rgba(0,0,0,.35);
  }
}
*{box-sizing:border-box}
body{margin:0;padding:24px;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;background:var(--bg);color:var(--text);line-height:1.5}
.wrap{max-width:960px;margin:0 auto}
.header{display:flex;align-items:center;justify-content:space-between;gap:12px;margin-bottom:20px;flex-wrap:wrap}
.brand{display:flex;align-items:center;gap:12px}
.brand img{width:34px;height:34px;border-radius:8px;background:#111}
.brand h1{margin:0;font-size:20px;font-weight:700}
.brand p{margin:2px 0 0;font-size:13px;color:var(--muted)}
.toolbar{display:flex;gap:8px;align-items:center;flex-wrap:wrap}
.card{background:var(--card);border:1px solid var(--border);border-radius:12px;padding:18px;box-shadow:var(--shadow);margin-bottom:18px}
.card h2{margin:0 0 12px;font-size:16px;font-weight:600}
button{cursor:pointer;border:1px solid var(--border);background:var(--card);color:var(--text);padding:8px 14px;border-radius:8px;font-size:13px;font-weight:500;transition:all .15s}
button:hover{border-color:var(--accent)}
button:disabled{opacity:.55;cursor:not-allowed}
button.primary{background:var(--accent);border-color:var(--accent);color:#fff}
button.primary:hover{background:var(--accent-hover)}
button.danger{color:var(--danger);border-color:color-mix(in srgb,var(--danger) 35%,var(--border))}
button.danger:hover{background:var(--danger-bg)}
button.sm{padding:5px 10px;font-size:12px}
input,select,textarea{width:100%;padding:9px 11px;border:1px solid var(--border);border-radius:8px;background:var(--input);color:var(--text);font-size:13px;font-family:inherit}
textarea{min-height:76px;resize:vertical;font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px}
input:focus,select:focus,textarea:focus{outline:none;border-color:var(--accent)}
label{display:block;font-size:12px;font-weight:600;margin-bottom:5px;color:var(--muted)}
.grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px}
@media(max-width:680px){.grid{grid-template-columns:1fr}}
.field{margin-bottom:12px}
.tabs{display:flex;gap:6px;border-bottom:1px solid var(--border);margin-bottom:16px;flex-wrap:wrap}
.tab{border:none;border-bottom:2px solid transparent;border-radius:0;padding:8px 14px;background:transparent;color:var(--muted);font-weight:600}
.tab.active{color:var(--accent);border-bottom-color:var(--accent)}
.badge{display:inline-flex;align-items:center;padding:2px 8px;border-radius:999px;font-size:11px;font-weight:600;background:var(--code-bg);color:var(--text)}
.badge.ok{background:var(--ok-bg);color:var(--ok)}
.badge.warn{background:var(--warn-bg);color:var(--warn)}
.badge.err{background:var(--danger-bg);color:var(--danger)}
.acct-list{display:flex;flex-direction:column;gap:10px}
.acct{border:1px solid var(--border);border-radius:10px;padding:14px;display:flex;justify-content:space-between;gap:14px;align-items:flex-start;flex-wrap:wrap}
.acct-main{min-width:240px;flex:1}
.acct-title{display:flex;align-items:center;gap:8px;flex-wrap:wrap;font-weight:600;font-size:14px;margin-bottom:6px}
.acct-meta{display:flex;flex-wrap:wrap;gap:6px 14px;font-size:12px;color:var(--muted)}
.acct-meta code{background:var(--code-bg);padding:1px 6px;border-radius:4px;color:var(--text);font-size:11px}
.acct-actions{display:flex;gap:6px;flex-wrap:wrap}
.alert{padding:10px 13px;border-radius:8px;font-size:13px;margin-bottom:14px;border:1px solid var(--border)}
.alert.ok{background:var(--ok-bg);color:var(--ok);border-color:color-mix(in srgb,var(--ok) 30%,var(--border))}
.alert.err{background:var(--danger-bg);color:var(--danger);border-color:color-mix(in srgb,var(--danger) 30%,var(--border))}
.alert.info{background:var(--code-bg);color:var(--text)}
.device-box{border:1px dashed var(--accent);border-radius:10px;padding:16px;text-align:center;margin-top:12px;background:color-mix(in srgb,var(--accent) 5%,var(--card))}
.user-code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:26px;font-weight:800;letter-spacing:3px;margin:10px 0}
.device-link{display:inline-block;margin:6px 0;color:var(--accent);word-break:break-all;font-size:13px}
.row{display:flex;gap:8px;align-items:center;flex-wrap:wrap}
.check-row{display:flex;align-items:center;gap:8px;font-size:13px;color:var(--muted);margin:8px 0 12px}
.check-row input{width:auto}
.hidden{display:none!important}
.hint{font-size:12px;color:var(--muted);margin-top:4px}
.empty{text-align:center;padding:28px 12px;color:var(--muted);font-size:13px}
</style>
</head>
<body>
<div class="wrap">
  <div class="header">
    <div class="brand">
      <img src="https://app.factory.ai/logo-180.png" alt="Factory">
      <div>
        <h1>Factory Droid</h1>
        <p id="subtitle">Manage Factory Droid OAuth accounts and API keys</p>
      </div>
    </div>
    <div class="toolbar">
      <button class="sm" id="langBtn" type="button">EN / 中文</button>
      <button class="sm hidden" id="refreshBtn" type="button">刷新</button>
      <button class="sm hidden" id="lockBtn" type="button">锁定</button>
    </div>
  </div>

  <div id="toast" class="alert hidden"></div>

  <!-- Unlock Gate -->
  <div id="authCard" class="card">
    <h2 id="unlockTitle">连接管理接口</h2>
    <p class="hint" id="unlockHint" style="margin-bottom:12px">
      出于安全隔离，插件自定义页面需使用 CLIProxyAPI 的管理密钥（Management Key）调用受保护的凭证管理接口。你也可以直接在左侧「OAuth 登录」页面一键完成 Factory 登录。
    </p>
    <div class="field">
      <label for="mgmtKeyInput" id="mgmtKeyLabel">管理密钥 (Management Secret Key)</label>
      <input id="mgmtKeyInput" type="password" placeholder="输入 config.yaml 中的 management.secret-key">
    </div>
    <label class="check-row">
      <input id="rememberKey" type="checkbox">
      <span id="rememberLabel">在此浏览器中记住密钥 (localStorage)</span>
    </label>
    <button id="unlockBtn" class="primary" type="button">解锁并加载凭证</button>
  </div>

  <!-- Main Workspace -->
  <div id="appBody" class="hidden">
    <div class="card">
      <div class="row" style="justify-content:space-between;margin-bottom:12px">
        <h2 style="margin:0" id="accountsTitle">已配置的 Factory 凭证</h2>
        <span class="badge" id="statsBadge">0 accounts</span>
      </div>
      <div id="accountsList" class="acct-list"></div>
    </div>

    <div class="card">
      <h2 id="addTitle">添加或更新凭证</h2>
      <div class="tabs">
        <button class="tab active" data-tab="oauth" type="button" id="tabOAuth">WorkOS 扫码/网页登录</button>
        <button class="tab" data-tab="apikey" type="button" id="tabApiKey">API Key (fk-...)</button>
        <button class="tab" data-tab="token" type="button" id="tabToken">手动导入 OAuth Token</button>
      </div>

      <!-- Tab 1: WorkOS Device Flow -->
      <div id="pane-oauth">
        <div class="grid">
          <div class="field">
            <label for="oauthLabel" class="lbl-name">备注名称（可选）</label>
            <input id="oauthLabel" type="text" placeholder="例如：Factory Pro 主账号">
          </div>
          <div class="field">
            <label for="oauthBaseUrl" class="lbl-baseurl">上游地址（留空自动探测）</label>
            <select id="oauthBaseUrl">
              <option value="">自动（由 whoami 返回）</option>
              <option value="https://prem.factory.ai">https://prem.factory.ai</option>
              <option value="https://api.factory.ai">https://api.factory.ai</option>
              <option value="https://prem.eu.factory.ai">https://prem.eu.factory.ai</option>
              <option value="https://api.eu.factory.ai">https://api.eu.factory.ai</option>
            </select>
          </div>
        </div>
        <div class="row">
          <button id="startOAuthBtn" class="primary" type="button">开始 Factory 登录</button>
          <button id="cancelOAuthBtn" class="hidden" type="button">取消等待</button>
        </div>
        <div id="deviceBox" class="device-box hidden">
          <div class="hint" id="deviceStepHint">1. 点击下方链接并在浏览器中确认授权（验证码已自动填入）</div>
          <div class="user-code" id="deviceCode">---- ----</div>
          <div><a id="deviceLink" class="device-link" href="#" target="_blank" rel="noopener noreferrer"></a></div>
          <div class="row" style="justify-content:center;margin-top:10px">
            <button id="openDeviceBtn" class="primary sm" type="button">打开授权页面</button>
            <button id="copyCodeBtn" class="sm" type="button">复制验证码</button>
          </div>
          <div class="hint" id="devicePollStatus" style="margin-top:10px">正在等待授权完成…</div>
        </div>
      </div>

      <!-- Tab 2: API Key -->
      <div id="pane-apikey" class="hidden">
        <input id="akFileName" type="hidden">
        <input id="akAuthIndex" type="hidden">
        <div id="akEditBanner" class="alert info hidden"></div>
        <div class="grid">
          <div class="field">
            <label for="akLabel" class="lbl-name">备注名称</label>
            <input id="akLabel" type="text" placeholder="例如：Factory API Key">
          </div>
          <div class="field">
            <label for="akBaseUrl" class="lbl-baseurl">上游地址</label>
            <select id="akBaseUrl">
              <option value="https://prem.factory.ai">https://prem.factory.ai (默认推荐)</option>
              <option value="https://api.factory.ai">https://api.factory.ai</option>
              <option value="https://prem.eu.factory.ai">https://prem.eu.factory.ai</option>
              <option value="https://api.eu.factory.ai">https://api.eu.factory.ai</option>
            </select>
          </div>
        </div>
        <div class="field">
          <label for="akKey" id="akKeyLabel">Factory API Key</label>
          <input id="akKey" type="password" placeholder="fk-...">
          <div class="hint" id="akKeyHint">编辑已有账号时留空表示保留原密钥</div>
        </div>
        <div class="grid">
          <div class="field">
            <label for="akPrefix">模型前缀 Prefix（可选）</label>
            <input id="akPrefix" type="text" placeholder="留空则使用默认 factory/*">
          </div>
          <div class="field">
            <label for="akProxy">独立代理 Proxy URL（可选）</label>
            <input id="akProxy" type="text" placeholder="http://127.0.0.1:7890">
          </div>
        </div>
        <div class="row">
          <button id="saveAkVerifyBtn" class="primary" type="button">验证并保存</button>
          <button id="saveAkBtn" type="button">直接保存</button>
          <button id="resetAkBtn" class="hidden" type="button">取消编辑</button>
        </div>
      </div>

      <!-- Tab 3: Manual OAuth Tokens -->
      <div id="pane-token" class="hidden">
        <input id="tkFileName" type="hidden">
        <input id="tkAuthIndex" type="hidden">
        <div id="tkEditBanner" class="alert info hidden"></div>
        <div class="grid">
          <div class="field">
            <label for="tkLabel" class="lbl-name">备注名称</label>
            <input id="tkLabel" type="text" placeholder="例如：Factory OAuth">
          </div>
          <div class="field">
            <label for="tkBaseUrl" class="lbl-baseurl">上游地址（留空自动探测）</label>
            <select id="tkBaseUrl">
              <option value="">自动（由 whoami 返回）</option>
              <option value="https://prem.factory.ai">https://prem.factory.ai</option>
              <option value="https://api.factory.ai">https://api.factory.ai</option>
              <option value="https://prem.eu.factory.ai">https://prem.eu.factory.ai</option>
              <option value="https://api.eu.factory.ai">https://api.eu.factory.ai</option>
            </select>
          </div>
        </div>
        <div class="field">
          <label for="tkRefresh">Refresh Token（推荐填写，支持自动续期）</label>
          <textarea id="tkRefresh" placeholder="WorkOS refresh_token（只填 refresh_token 也可自动换取 access_token）"></textarea>
        </div>
        <div class="field">
          <label for="tkAccess">Access Token（可选 JWT）</label>
          <textarea id="tkAccess" placeholder="eyJhbGciOi..."></textarea>
        </div>
        <div class="grid">
          <div class="field">
            <label for="tkOrgId">Organization ID（可选，留空自动获取）</label>
            <input id="tkOrgId" type="text" placeholder="org_...">
          </div>
          <div class="field">
            <label for="tkPrefix">模型前缀 Prefix（可选）</label>
            <input id="tkPrefix" type="text" placeholder="留空则使用默认 factory/*">
          </div>
        </div>
        <div class="row">
          <button id="saveTkVerifyBtn" class="primary" type="button">验证并保存</button>
          <button id="saveTkBtn" type="button">直接保存</button>
          <button id="resetTkBtn" class="hidden" type="button">取消编辑</button>
        </div>
      </div>
    </div>
  </div>
</div>

<script>
(function(){
  const STORAGE_KEY = 'factory_droid_mgmt_key';
  const API_BASE = '/v0/management/plugins/factory-droid';
  let lang = (navigator.language || '').toLowerCase().startsWith('zh') ? 'zh' : 'en';
  let mgmtKey = sessionStorage.getItem(STORAGE_KEY) || localStorage.getItem(STORAGE_KEY) || '';
  let pollTimer = null;
  let currentOAuthSession = null;
  let accountsCache = [];

  const I18N = {
    zh: {
      subtitle: '管理 Factory Droid OAuth 账号、WorkOS 网页登录与 API Key',
      refresh: '刷新', lock: '锁定',
      unlockTitle: '连接管理接口',
      unlockHint: '出于安全隔离，插件页面需使用 CLIProxyAPI 的管理密钥（Management Key）调用受保护接口。你也可以直接在左侧「OAuth 登录」页面一键完成 Factory 登录。',
      mgmtKeyLabel: '管理密钥 (Management Secret Key)',
      rememberLabel: '在此浏览器中记住密钥 (localStorage)',
      unlockBtn: '解锁并加载凭证',
      accountsTitle: '已配置的 Factory 凭证',
      addTitle: '添加或更新凭证',
      tabOAuth: 'WorkOS 网页登录',
      tabApiKey: 'API Key (fk-...)',
      tabToken: '手动导入 Token',
      startOAuth: '开始 Factory 登录',
      cancelOAuth: '取消等待',
      openDevice: '打开授权页面',
      copyCode: '复制验证码',
      waitingAuth: '正在等待浏览器授权完成…',
      noAccounts: '暂无 Factory Droid 凭证。请使用下方「WorkOS 网页登录」或填写 API Key 添加。',
      btnTest: '测试', btnEdit: '编辑', btnDisable: '禁用', btnEnable: '启用', btnDelete: '删除',
      disabled: '已禁用', active: '已启用', expired: 'Token 已过期',
      confirmDelete: '确定要删除凭证文件 ',
      savedOk: '凭证已保存并生效！',
      loginOk: 'Factory 登录成功，凭证已自动保存！',
      copied: '已复制到剪贴板',
      authFailed: '管理密钥验证失败，请检查密钥是否正确。'
    },
    en: {
      subtitle: 'Manage Factory Droid OAuth accounts, WorkOS device login, and API keys',
      refresh: 'Refresh', lock: 'Lock',
      unlockTitle: 'Connect to Management API',
      unlockHint: 'For security isolation, enter your CLIProxyAPI Management Secret Key to manage credentials. You can also start Factory OAuth Login directly from the built-in OAuth Login page.',
      mgmtKeyLabel: 'Management Secret Key',
      rememberLabel: 'Remember key in this browser (localStorage)',
      unlockBtn: 'Unlock & Load Credentials',
      accountsTitle: 'Configured Factory Credentials',
      addTitle: 'Add or Update Credential',
      tabOAuth: 'WorkOS Browser Login',
      tabApiKey: 'API Key (fk-...)',
      tabToken: 'Import OAuth Token',
      startOAuth: 'Start Factory Login',
      cancelOAuth: 'Cancel',
      openDevice: 'Open Authorization Page',
      copyCode: 'Copy Code',
      waitingAuth: 'Waiting for browser authorization...',
      noAccounts: 'No Factory Droid credentials yet. Use WorkOS Browser Login or add an API key below.',
      btnTest: 'Test', btnEdit: 'Edit', btnDisable: 'Disable', btnEnable: 'Enable', btnDelete: 'Delete',
      disabled: 'Disabled', active: 'Active', expired: 'Token Expired',
      confirmDelete: 'Delete credential file ',
      savedOk: 'Credential saved and active!',
      loginOk: 'Factory login succeeded and credential was saved!',
      copied: 'Copied to clipboard',
      authFailed: 'Management key rejected. Please check your secret key.'
    }
  };
  const t = (k) => (I18N[lang] && I18N[lang][k]) || k;

  const $ = (id) => document.getElementById(id);

  function applyLang() {
    $('subtitle').textContent = t('subtitle');
    $('refreshBtn').textContent = t('refresh');
    $('lockBtn').textContent = t('lock');
    $('unlockTitle').textContent = t('unlockTitle');
    $('unlockHint').textContent = t('unlockHint');
    $('mgmtKeyLabel').textContent = t('mgmtKeyLabel');
    $('rememberLabel').textContent = t('rememberLabel');
    $('unlockBtn').textContent = t('unlockBtn');
    $('accountsTitle').textContent = t('accountsTitle');
    $('addTitle').textContent = t('addTitle');
    $('tabOAuth').textContent = t('tabOAuth');
    $('tabApiKey').textContent = t('tabApiKey');
    $('tabToken').textContent = t('tabToken');
    $('startOAuthBtn').textContent = t('startOAuth');
    $('cancelOAuthBtn').textContent = t('cancelOAuth');
    $('openDeviceBtn').textContent = t('openDevice');
    $('copyCodeBtn').textContent = t('copyCode');
    renderAccounts(accountsCache);
  }

  function showToast(msg, kind) {
    const el = $('toast');
    el.textContent = msg;
    el.className = 'alert ' + (kind || 'info');
    el.classList.remove('hidden');
  }
  function hideToast() { $('toast').classList.add('hidden'); }

  async function apiFetch(url, opts) {
    const headers = Object.assign({ 'Content-Type': 'application/json' }, (opts && opts.headers) || {});
    if (mgmtKey) headers['Authorization'] = 'Bearer ' + mgmtKey;
    const resp = await fetch(url, Object.assign({}, opts || {}, { headers }));
    let data = {};
    const text = await resp.text();
    try { data = text ? JSON.parse(text) : {}; } catch(_) { data = { error: text }; }
    if (!resp.ok) {
      const err = new Error(data.error || data.message || ('HTTP ' + resp.status));
      err.status = resp.status;
      throw err;
    }
    return data;
  }

  function setUnlocked(unlocked) {
    $('authCard').classList.toggle('hidden', unlocked);
    $('appBody').classList.toggle('hidden', !unlocked);
    $('refreshBtn').classList.toggle('hidden', !unlocked);
    $('lockBtn').classList.toggle('hidden', !unlocked);
  }

  async function loadAccounts(silentAuthErr) {
    try {
      const data = await apiFetch(API_BASE + '/accounts', { method: 'GET' });
      accountsCache = data.accounts || [];
      $('statsBadge').textContent = accountsCache.length + ' accounts · ' + (data.model_count || 0) + ' models';
      setUnlocked(true);
      renderAccounts(accountsCache);
      return true;
    } catch (e) {
      if (e.status === 401 || e.status === 403) {
        setUnlocked(false);
        if (!silentAuthErr) showToast(t('authFailed'), 'err');
      } else {
        showToast(e.message, 'err');
      }
      return false;
    }
  }

  function esc(str) {
    return String(str || '').replace(/[&<>"']/g, (c) => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  }

  function renderAccounts(list) {
    const container = $('accountsList');
    container.innerHTML = '';
    if (!list || list.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'empty';
      empty.textContent = t('noAccounts');
      container.appendChild(empty);
      return;
    }
    list.forEach((acct) => {
      const card = document.createElement('div');
      card.className = 'acct';
      const statusBadge = acct.disabled
        ? '<span class="badge warn">' + esc(t('disabled')) + '</span>'
        : '<span class="badge ok">' + esc(t('active')) + '</span>';
      const expBadge = (acct.expired && !acct.has_refresh)
        ? '<span class="badge err">' + esc(t('expired')) + '</span>' : '';
      const modeBadge = '<span class="badge">' + esc(acct.mode.toUpperCase()) + '</span>';
      const flavors = (acct.flavors || []).join(' · ') || 'pending';

      card.innerHTML =
        '<div class="acct-main">' +
          '<div class="acct-title">' + esc(acct.label) + ' ' + modeBadge + ' ' + statusBadge + ' ' + expBadge + '</div>' +
          '<div class="acct-meta">' +
            '<span>File: <code>' + esc(acct.file_name) + '</code></span>' +
            '<span>Key: <code>' + esc(acct.masked_secret || '-') + '</code></span>' +
            '<span>Host: <code>' + esc(acct.base_url) + '</code></span>' +
            (acct.org_id ? '<span>Org: <code>' + esc(acct.org_id) + '</code></span>' : '') +
            (acct.email ? '<span>Email: <code>' + esc(acct.email) + '</code></span>' : '') +
            '<span>Flavors: <code>' + esc(flavors) + '</code></span>' +
          '</div>' +
        '</div>' +
        '<div class="acct-actions"></div>';

      const actions = card.querySelector('.acct-actions');

      const testBtn = document.createElement('button');
      testBtn.className = 'sm';
      testBtn.textContent = t('btnTest');
      testBtn.onclick = () => testAccount(acct, testBtn);
      actions.appendChild(testBtn);

      if (acct.mode !== 'keychain') {
        const editBtn = document.createElement('button');
        editBtn.className = 'sm';
        editBtn.textContent = t('btnEdit');
        editBtn.onclick = () => startEditAccount(acct);
        actions.appendChild(editBtn);
      }

      const toggleBtn = document.createElement('button');
      toggleBtn.className = 'sm';
      toggleBtn.textContent = acct.disabled ? t('btnEnable') : t('btnDisable');
      toggleBtn.onclick = () => toggleAccount(acct, toggleBtn);
      actions.appendChild(toggleBtn);

      const delBtn = document.createElement('button');
      delBtn.className = 'sm danger';
      delBtn.textContent = t('btnDelete');
      delBtn.onclick = () => deleteAccount(acct, delBtn);
      actions.appendChild(delBtn);

      container.appendChild(card);
    });
  }

  async function testAccount(acct, btn) {
    btn.disabled = true;
    hideToast();
    try {
      const res = await apiFetch(API_BASE + '/accounts/test', {
        method: 'POST',
        body: JSON.stringify({ auth_index: acct.auth_index })
      });
      const w = res.whoami || {};
      showToast('OK · ' + acct.label + ' · org=' + (res.org_id || '-') + ' · region=' + (w.inferenceRegion || w.region || '-') + ' · host=' + (w.premBaseHostV2 || res.base_url), 'ok');
    } catch (e) {
      showToast('Test failed (' + acct.label + '): ' + e.message, 'err');
    } finally {
      btn.disabled = false;
    }
  }

  async function toggleAccount(acct, btn) {
    btn.disabled = true;
    hideToast();
    try {
      await apiFetch(API_BASE + '/accounts/toggle', {
        method: 'POST',
        body: JSON.stringify({ auth_index: acct.auth_index, disabled: !acct.disabled })
      });
      setTimeout(() => loadAccounts(false), 300);
    } catch (e) {
      showToast(e.message, 'err');
    } finally {
      btn.disabled = false;
    }
  }

  async function deleteAccount(acct, btn) {
    if (!confirm(t('confirmDelete') + acct.file_name + ' ?')) return;
    btn.disabled = true;
    hideToast();
    try {
      const q = encodeURIComponent(acct.file_name);
      try {
        await apiFetch('/v8/management/credentials?name=' + q, { method: 'DELETE' });
      } catch (e) {
        if (e.status === 404) {
          await apiFetch('/v0/management/auth-files?name=' + q, { method: 'DELETE' });
        } else {
          throw e;
        }
      }
      showToast('Deleted ' + acct.file_name, 'ok');
      setTimeout(() => loadAccounts(false), 300);
    } catch (e) {
      showToast(e.message, 'err');
    } finally {
      btn.disabled = false;
    }
  }

  function switchTab(tab) {
    document.querySelectorAll('.tab').forEach((el) => el.classList.toggle('active', el.dataset.tab === tab));
    ['oauth', 'apikey', 'token'].forEach((id) => $('pane-' + id).classList.toggle('hidden', id !== tab));
  }

  function startEditAccount(acct) {
    if (acct.mode === 'api_key') {
      switchTab('apikey');
      $('akFileName').value = acct.file_name;
      $('akAuthIndex').value = acct.auth_index;
      $('akLabel').value = acct.label || '';
      $('akBaseUrl').value = acct.base_url || 'https://prem.factory.ai';
      $('akKey').value = '';
      $('akPrefix').value = acct.prefix || '';
      $('akProxy').value = acct.proxy_url || '';
      $('akEditBanner').textContent = 'Editing: ' + acct.file_name + ' (' + acct.masked_secret + ')';
      $('akEditBanner').classList.remove('hidden');
      $('resetAkBtn').classList.remove('hidden');
    } else {
      switchTab('token');
      $('tkFileName').value = acct.file_name;
      $('tkAuthIndex').value = acct.auth_index;
      $('tkLabel').value = acct.label || '';
      $('tkBaseUrl').value = acct.base_url || '';
      $('tkOrgId').value = acct.org_id || '';
      $('tkPrefix').value = acct.prefix || '';
      $('tkAccess').value = '';
      $('tkRefresh').value = '';
      $('tkEditBanner').textContent = 'Editing: ' + acct.file_name + ' (leave token fields blank to keep existing tokens)';
      $('tkEditBanner').classList.remove('hidden');
      $('resetTkBtn').classList.remove('hidden');
    }
    window.scrollTo({ top: document.body.scrollHeight, behavior: 'smooth' });
  }

  function resetApiKeyForm() {
    $('akFileName').value = '';
    $('akAuthIndex').value = '';
    $('akLabel').value = '';
    $('akKey').value = '';
    $('akPrefix').value = '';
    $('akProxy').value = '';
    $('akEditBanner').classList.add('hidden');
    $('resetAkBtn').classList.add('hidden');
  }

  function resetTokenForm() {
    $('tkFileName').value = '';
    $('tkAuthIndex').value = '';
    $('tkLabel').value = '';
    $('tkAccess').value = '';
    $('tkRefresh').value = '';
    $('tkOrgId').value = '';
    $('tkPrefix').value = '';
    $('tkEditBanner').classList.add('hidden');
    $('resetTkBtn').classList.add('hidden');
  }

  async function saveApiKey(verify) {
    hideToast();
    const payload = {
      file_name: $('akFileName').value.trim(),
      auth_index: $('akAuthIndex').value.trim(),
      mode: 'api_key',
      label: $('akLabel').value.trim(),
      api_key: $('akKey').value.trim(),
      base_url: $('akBaseUrl').value.trim(),
      prefix: $('akPrefix').value.trim(),
      proxy_url: $('akProxy').value.trim(),
      verify: !!verify
    };
    $('saveAkVerifyBtn').disabled = true;
    $('saveAkBtn').disabled = true;
    try {
      const res = await apiFetch(API_BASE + '/accounts/save', {
        method: 'POST',
        body: JSON.stringify(payload)
      });
      showToast(t('savedOk') + ' (' + res.file_name + ')', 'ok');
      resetApiKeyForm();
      setTimeout(() => loadAccounts(false), 350);
    } catch (e) {
      showToast(e.message, 'err');
    } finally {
      $('saveAkVerifyBtn').disabled = false;
      $('saveAkBtn').disabled = false;
    }
  }

  async function saveToken(verify) {
    hideToast();
    const payload = {
      file_name: $('tkFileName').value.trim(),
      auth_index: $('tkAuthIndex').value.trim(),
      mode: 'oauth',
      label: $('tkLabel').value.trim(),
      access_token: $('tkAccess').value.trim(),
      refresh_token: $('tkRefresh').value.trim(),
      org_id: $('tkOrgId').value.trim(),
      base_url: $('tkBaseUrl').value.trim(),
      prefix: $('tkPrefix').value.trim(),
      verify: !!verify
    };
    $('saveTkVerifyBtn').disabled = true;
    $('saveTkBtn').disabled = true;
    try {
      const res = await apiFetch(API_BASE + '/accounts/save', {
        method: 'POST',
        body: JSON.stringify(payload)
      });
      showToast(t('savedOk') + ' (' + res.file_name + ')', 'ok');
      resetTokenForm();
      setTimeout(() => loadAccounts(false), 350);
    } catch (e) {
      showToast(e.message, 'err');
    } finally {
      $('saveTkVerifyBtn').disabled = false;
      $('saveTkBtn').disabled = false;
    }
  }

  function stopOAuthPoll() {
    if (pollTimer) { clearInterval(pollTimer); pollTimer = null; }
    currentOAuthSession = null;
    $('deviceBox').classList.add('hidden');
    $('cancelOAuthBtn').classList.add('hidden');
    $('startOAuthBtn').disabled = false;
  }

  async function startOAuth() {
    hideToast();
    stopOAuthPoll();
    $('startOAuthBtn').disabled = true;
    try {
      const res = await apiFetch(API_BASE + '/oauth/start', { method: 'POST', body: '{}' });
      currentOAuthSession = res.session_id;
      $('deviceCode').textContent = res.user_code || '';
      const link = res.verification_uri_complete || res.verification_uri || '';
      $('deviceLink').href = link;
      $('deviceLink').textContent = link;
      $('devicePollStatus').textContent = t('waitingAuth');
      $('deviceBox').classList.remove('hidden');
      $('cancelOAuthBtn').classList.remove('hidden');

      const intervalMs = Math.max(3000, (res.interval || 5) * 1000);
      pollTimer = setInterval(async () => {
        if (!currentOAuthSession) return;
        try {
          const pollRes = await apiFetch(API_BASE + '/oauth/poll', {
            method: 'POST',
            body: JSON.stringify({
              session_id: currentOAuthSession,
              label: $('oauthLabel').value.trim(),
              base_url: $('oauthBaseUrl').value.trim()
            })
          });
          if (pollRes.status === 'success') {
            stopOAuthPoll();
            showToast(t('loginOk') + ' (' + pollRes.file_name + ')', 'ok');
            setTimeout(() => loadAccounts(false), 400);
          } else if (pollRes.status === 'error') {
            stopOAuthPoll();
            showToast(pollRes.error || 'OAuth failed', 'err');
          }
        } catch (e) {
          stopOAuthPoll();
          showToast(e.message, 'err');
        }
      }, intervalMs);
    } catch (e) {
      $('startOAuthBtn').disabled = false;
      showToast(e.message, 'err');
    }
  }

  // Event bindings
  $('langBtn').onclick = () => { lang = lang === 'zh' ? 'en' : 'zh'; applyLang(); };
  $('refreshBtn').onclick = () => { hideToast(); loadAccounts(false); };
  $('lockBtn').onclick = () => {
    stopOAuthPoll();
    mgmtKey = '';
    sessionStorage.removeItem(STORAGE_KEY);
    localStorage.removeItem(STORAGE_KEY);
    $('mgmtKeyInput').value = '';
    setUnlocked(false);
    hideToast();
  };
  $('unlockBtn').onclick = async () => {
    hideToast();
    mgmtKey = $('mgmtKeyInput').value.trim();
    if (!mgmtKey) { showToast(t('authFailed'), 'err'); return; }
    const ok = await loadAccounts(false);
    if (ok) {
      sessionStorage.setItem(STORAGE_KEY, mgmtKey);
      if ($('rememberKey').checked) localStorage.setItem(STORAGE_KEY, mgmtKey);
      else localStorage.removeItem(STORAGE_KEY);
    }
  };
  $('mgmtKeyInput').addEventListener('keydown', (e) => { if (e.key === 'Enter') $('unlockBtn').click(); });

  document.querySelectorAll('.tab').forEach((el) => {
    el.onclick = () => switchTab(el.dataset.tab);
  });

  $('startOAuthBtn').onclick = startOAuth;
  $('cancelOAuthBtn').onclick = stopOAuthPoll;
  $('openDeviceBtn').onclick = () => {
    const href = $('deviceLink').href;
    if (href && href !== '#') window.open(href, '_blank', 'noopener,noreferrer');
  };
  $('copyCodeBtn').onclick = async () => {
    try {
      await navigator.clipboard.writeText($('deviceCode').textContent.trim());
      showToast(t('copied'), 'ok');
    } catch(_) {}
  };

  $('saveAkVerifyBtn').onclick = () => saveApiKey(true);
  $('saveAkBtn').onclick = () => saveApiKey(false);
  $('resetAkBtn').onclick = resetApiKeyForm;

  $('saveTkVerifyBtn').onclick = () => saveToken(true);
  $('saveTkBtn').onclick = () => saveToken(false);
  $('resetTkBtn').onclick = resetTokenForm;

  applyLang();
  // Auto-probe immediately (works seamlessly if key is cached or localhost keyless mode).
  loadAccounts(true);
})();
</script>
</body>
</html>
`
