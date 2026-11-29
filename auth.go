package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultFactoryBaseURL         = "https://api.factory.ai"
	workosAuthEndpoint            = "https://api.workos.com/user_management/authenticate"
	workosDeviceAuthorizeEndpoint = "https://api.workos.com/user_management/authorize/device"
	factoryWhoamiEndpoint         = "https://api.factory.ai/api/cli/whoami"
	factoryBillingLimitsEndpoint  = "https://api.factory.ai/api/billing/limits"
	workosProdClientID            = "client_01HNM792M5G5G1A2THWPXKFMXB"
	keychainServiceName           = "Factory CLI"
	keychainAccountName           = "auth-encryption-key-security-cli"
	keychainAuthRelPath           = ".factory/auth.v2.loginkeychain"
	tokenRefreshSkewWindow        = 3 * time.Minute
)

// factoryAuthFile is the JSON structure stored in auths/factory*.json.
type factoryAuthFile struct {
	Type          string `json:"type"`
	OAuthProvider string `json:"oauth_provider,omitempty"`
	Source        string `json:"source,omitempty"`        // "keychain" to sync with ~/.factory/auth.v2.loginkeychain
	KeychainPath  string `json:"keychain_path,omitempty"` // optional custom path override
	APIKey        string `json:"api_key,omitempty"`       // static fk-... key
	AccessToken   string `json:"access_token,omitempty"`  // standalone WorkOS JWT
	RefreshToken  string `json:"refresh_token,omitempty"` // standalone WorkOS refresh token
	OrgID         string `json:"org_id,omitempty"`        // optional X-Factory-Org-Id
	BaseURL       string `json:"base_url,omitempty"`      // optional override (e.g. https://prem.factory.ai)
	Label         string `json:"label,omitempty"`
	Email         string `json:"email,omitempty"`
	UserID        string `json:"user_id,omitempty"`
	Prefix        string `json:"prefix,omitempty"`
	ProxyURL      string `json:"proxy_url,omitempty"`
	Disabled      bool   `json:"disabled,omitempty"`
}

// localDroidCreds matches ~/.factory/auth.v2.loginkeychain decrypted JSON.
type localDroidCreds struct {
	AccessToken          string         `json:"access_token"`
	RefreshToken         string         `json:"refresh_token"`
	ActiveOrganizationID string         `json:"active_organization_id,omitempty"`
	Whoami               *droidWhoami   `json:"whoami,omitempty"`
	Extra                map[string]any `json:"-"`
}

type droidWhoami struct {
	Region          string `json:"region,omitempty"`
	InferenceRegion string `json:"inferenceRegion,omitempty"`
	IsOnPrem        bool   `json:"isOnPrem,omitempty"`
	PremBaseHostV2  string `json:"premBaseHostV2,omitempty"`
	IsEnterprise    bool   `json:"isEnterprise,omitempty"`
	PrincipalKind   string `json:"principalKind,omitempty"`
	OrgID           string `json:"orgId,omitempty"`
	UserID          string `json:"userId,omitempty"`
	Email           string `json:"email,omitempty"`
}

type factoryBillingLimits struct {
	UsesTokenRateLimitsBilling bool   `json:"usesTokenRateLimitsBilling"`
	HasActiveSubscription      bool   `json:"hasActiveSubscription"`
	OveragePreference          string `json:"overagePreference"`
	CanManageOverage           bool   `json:"canManageOverage"`
	ExtraUsageBalanceCents     int64  `json:"extraUsageBalanceCents"`
	ExtraUsageAllowed          bool   `json:"extraUsageAllowed"`
	Limits                     *struct {
		Standard *factoryLimitTier `json:"standard"`
		Core     *factoryLimitTier `json:"core"`
	} `json:"limits"`
}

type factoryLimitTier struct {
	FiveHour *factoryLimitWindow `json:"fiveHour"`
	Weekly   *factoryLimitWindow `json:"weekly"`
	Monthly  *factoryLimitWindow `json:"monthly"`
}

type factoryLimitWindow struct {
	UsedPercent      float64 `json:"usedPercent"`
	WindowEnd        string  `json:"windowEnd"`
	SecondsRemaining *int64  `json:"secondsRemaining"`
}

type workosDeviceStartResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

type resolvedCreds struct {
	BearerToken string
	OrgID       string
	BaseURL     string
	IsAPIKey    bool
	ExpiresAt   time.Time
}

type cachedTokenPair struct {
	AccessToken  string
	RefreshToken string
	UpdatedAt    time.Time
}

var (
	keychainMu      sync.Mutex
	cachedAESKey    []byte
	cachedFileMtime time.Time
	cachedFileSize  int64
	cachedFilePath  string
	cachedLocal     *localDroidCreds
	cachedRawMap    map[string]any

	// standaloneMu serializes single-use WorkOS refresh token rotations for standalone auth files.
	standaloneMu         sync.Mutex
	standaloneTokenCache = map[string]cachedTokenPair{}
)

func isFactoryAuthFile(cfg factoryAuthFile, reqProvider string) bool {
	t := strings.ToLower(strings.TrimSpace(cfg.Type))
	if t == "factory" || strings.HasPrefix(t, "factory-") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(cfg.OAuthProvider), "factory") {
		return true
	}
	p := strings.ToLower(strings.TrimSpace(reqProvider))
	return p == "factory" || strings.HasPrefix(p, "factory-")
}

func isTrustedFactoryOrigin(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "api.factory.ai", "api.eu.factory.ai", "prem.factory.ai", "prem.eu.factory.ai":
		return true
	default:
		return false
	}
}

func normalizeFactoryBaseURL(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if isTrustedFactoryOrigin(raw) {
		return raw
	}
	return defaultFactoryBaseURL
}

func parseJWTClaims(token string) (exp time.Time, orgID, email, sub string) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return time.Time{}, "", "", ""
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, "", "", ""
	}
	var claims struct {
		Exp           int64  `json:"exp"`
		ExternalOrgID string `json:"external_org_id"`
		OrgID         string `json:"org_id"`
		Email         string `json:"email"`
		Sub           string `json:"sub"`
	}
	if json.Unmarshal(payloadBytes, &claims) != nil {
		return time.Time{}, "", "", ""
	}
	if claims.Exp > 0 {
		exp = time.Unix(claims.Exp, 0).UTC()
	}
	org := strings.TrimSpace(claims.ExternalOrgID)
	if org == "" {
		org = strings.TrimSpace(claims.OrgID)
	}
	return exp, org, strings.TrimSpace(claims.Email), strings.TrimSpace(claims.Sub)
}

func parseJWTExpiryAndOrg(token string) (time.Time, string) {
	exp, org, _, _ := parseJWTClaims(token)
	return exp, org
}

func defaultKeychainFilePath(custom string) (string, error) {
	if p := strings.TrimSpace(custom); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("factory: resolve home dir: %w", err)
	}
	return filepath.Join(home, keychainAuthRelPath), nil
}

func loadMacKeychainAESKeyLocked() ([]byte, error) {
	if len(cachedAESKey) == 32 {
		return cachedAESKey, nil
	}
	out, err := exec.Command("security", "find-generic-password", "-s", keychainServiceName, "-a", keychainAccountName, "-w").Output()
	if err != nil {
		return nil, fmt.Errorf("factory: read macOS keychain encryption key: %w", err)
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("factory: invalid keychain AES key length (%d)", len(key))
	}
	cachedAESKey = key
	return cachedAESKey, nil
}

func decryptDroidBlob(raw string, key []byte) ([]byte, error) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 3 {
		return nil, errors.New("factory: invalid encrypted keychain blob format")
	}
	iv, err := base64.StdEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("factory: decode iv: %w", err)
	}
	tag, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("factory: decode tag: %w", err)
	}
	ct, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("factory: decode ciphertext: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if len(iv) == 0 {
		return nil, errors.New("factory: empty iv")
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return nil, err
	}
	combined := make([]byte, 0, len(ct)+len(tag))
	combined = append(combined, ct...)
	combined = append(combined, tag...)
	return gcm.Open(nil, iv, combined, nil)
}

func encryptDroidBlob(plain []byte, key []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	// Factory CLI uses 16-byte IV with AES-256-GCM.
	const ivLen = 16
	gcm, err := cipher.NewGCMWithNonceSize(block, ivLen)
	if err != nil {
		return "", err
	}
	iv := make([]byte, ivLen)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, iv, plain, nil)
	tagSize := gcm.Overhead()
	ct := sealed[:len(sealed)-tagSize]
	tag := sealed[len(sealed)-tagSize:]
	return base64.StdEncoding.EncodeToString(iv) + ":" +
		base64.StdEncoding.EncodeToString(tag) + ":" +
		base64.StdEncoding.EncodeToString(ct), nil
}

func readLocalKeychainCredsLocked(path string) (*localDroidCreds, map[string]any, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, fmt.Errorf("factory: stat local auth file: %w", err)
	}
	if cachedLocal != nil && cachedFilePath == path && cachedFileMtime.Equal(info.ModTime()) && cachedFileSize == info.Size() {
		return cachedLocal, cachedRawMap, nil
	}
	key, err := loadMacKeychainAESKeyLocked()
	if err != nil {
		return nil, nil, err
	}
	rawBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("factory: read local auth file: %w", err)
	}
	plain, err := decryptDroidBlob(string(rawBytes), key)
	if err != nil {
		return nil, nil, fmt.Errorf("factory: decrypt local auth file: %w", err)
	}
	var creds localDroidCreds
	if err := json.Unmarshal(plain, &creds); err != nil {
		return nil, nil, fmt.Errorf("factory: parse local auth json: %w", err)
	}
	var rawMap map[string]any
	if err := json.Unmarshal(plain, &rawMap); err != nil {
		rawMap = map[string]any{}
	}
	cachedLocal = &creds
	cachedRawMap = rawMap
	cachedFilePath = path
	cachedFileMtime = info.ModTime()
	cachedFileSize = info.Size()
	return cachedLocal, cachedRawMap, nil
}

func writeLocalKeychainCredsLocked(path string, rawMap map[string]any, accessToken, refreshToken string) error {
	key, err := loadMacKeychainAESKeyLocked()
	if err != nil {
		return err
	}
	if rawMap == nil {
		rawMap = map[string]any{}
	}
	rawMap["access_token"] = accessToken
	if refreshToken != "" {
		rawMap["refresh_token"] = refreshToken
	}
	plain, err := json.Marshal(rawMap)
	if err != nil {
		return err
	}
	enc, err := encryptDroidBlob(plain, key)
	if err != nil {
		return err
	}
	tmpPath := path + ".cpa.tmp"
	if err := os.WriteFile(tmpPath, []byte(enc), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	cachedLocal = nil
	cachedRawMap = nil
	return nil
}

func workosStartDeviceFlow(hostCallbackID string) (workosDeviceStartResponse, error) {
	form := url.Values{
		"client_id": {workosProdClientID},
	}
	headers := http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"},
		"Accept":       {"application/json"},
		"User-Agent":   {droidUserAgent},
	}
	resp, err := hostHTTPDo(hostCallbackID, http.MethodPost, workosDeviceAuthorizeEndpoint, headers, []byte(form.Encode()))
	if err != nil {
		return workosDeviceStartResponse{}, fmt.Errorf("factory: workos device authorize failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return workosDeviceStartResponse{}, fmt.Errorf("factory: workos device authorize returned HTTP %d: %s", resp.StatusCode, truncateText(string(resp.Body), 240))
	}
	var parsed workosDeviceStartResponse
	if err := json.Unmarshal(resp.Body, &parsed); err != nil || strings.TrimSpace(parsed.DeviceCode) == "" {
		return workosDeviceStartResponse{}, errors.New("factory: invalid workos device authorize response")
	}
	if parsed.ExpiresIn <= 0 {
		parsed.ExpiresIn = 600
	}
	if parsed.Interval <= 0 {
		parsed.Interval = 5
	}
	return parsed, nil
}

func workosPollDeviceFlow(hostCallbackID, deviceCode string) (status, accessToken, refreshToken, errMsg string, err error) {
	form := url.Values{
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
		"device_code": {deviceCode},
		"client_id":   {workosProdClientID},
	}
	headers := http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"},
		"Accept":       {"application/json"},
		"User-Agent":   {droidUserAgent},
	}
	resp, errHTTP := hostHTTPDo(hostCallbackID, http.MethodPost, workosAuthEndpoint, headers, []byte(form.Encode()))
	if errHTTP != nil {
		return "", "", "", "", fmt.Errorf("factory: workos device poll failed: %w", errHTTP)
	}
	var parsed struct {
		AccessToken      string `json:"access_token"`
		RefreshToken     string `json:"refresh_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
		Message          string `json:"message"`
	}
	_ = json.Unmarshal(resp.Body, &parsed)

	if resp.StatusCode >= 200 && resp.StatusCode < 300 && strings.TrimSpace(parsed.AccessToken) != "" {
		return "success", strings.TrimSpace(parsed.AccessToken), strings.TrimSpace(parsed.RefreshToken), "", nil
	}

	errCode := strings.ToLower(strings.TrimSpace(parsed.Error))
	switch errCode {
	case "authorization_pending", "slow_down":
		return "pending", "", "", "", nil
	case "expired_token":
		return "error", "", "", "Login code expired. Please start a new Factory login.", nil
	case "access_denied":
		return "error", "", "", "Factory authorization was denied by user.", nil
	}

	detail := firstNonEmpty(parsed.ErrorDescription, parsed.Message, parsed.Error, truncateText(string(resp.Body), 240))
	return "error", "", "", fmt.Sprintf("WorkOS error (HTTP %d): %s", resp.StatusCode, detail), nil
}

func fetchFactoryWhoami(hostCallbackID, bearerToken string, isAPIKey bool) (*droidWhoami, error) {
	headers := http.Header{
		"Authorization":             {"Bearer " + strings.TrimSpace(bearerToken)},
		"Accept":                    {"application/json"},
		"User-Agent":                {droidUserAgent},
		"X-Factory-Client":          {"cli"},
		"X-Client-Version":          {droidClientVersion},
		"X-Factory-Whoami-Extended": {"true"},
	}
	if !isAPIKey {
		if _, orgID := parseJWTExpiryAndOrg(bearerToken); orgID != "" {
			headers.Set("X-Factory-Org-Id", orgID)
		}
	}
	resp, err := hostHTTPDo(hostCallbackID, http.MethodGet, factoryWhoamiEndpoint, headers, nil)
	if err != nil {
		return nil, fmt.Errorf("factory: whoami request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("factory: whoami returned HTTP %d: %s", resp.StatusCode, truncateText(string(resp.Body), 240))
	}
	var whoami droidWhoami
	if err := json.Unmarshal(resp.Body, &whoami); err != nil {
		return nil, fmt.Errorf("factory: parse whoami response: %w", err)
	}
	return &whoami, nil
}

func fetchFactoryBillingLimits(hostCallbackID string, creds resolvedCreds) (*factoryBillingLimits, int, error) {
	headers := http.Header{
		"Authorization":    {"Bearer " + strings.TrimSpace(creds.BearerToken)},
		"Accept":           {"application/json"},
		"User-Agent":       {droidUserAgent},
		"X-Factory-Client": {"cli"},
		"X-Client-Version": {droidClientVersion},
	}
	if !creds.IsAPIKey && strings.TrimSpace(creds.OrgID) != "" {
		headers.Set("X-Factory-Org-Id", strings.TrimSpace(creds.OrgID))
	}
	resp, err := hostHTTPDo(hostCallbackID, http.MethodGet, factoryBillingLimitsEndpoint, headers, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("factory: billing limits request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("factory: billing limits returned HTTP %d: %s", resp.StatusCode, truncateText(string(resp.Body), 240))
	}
	var limits factoryBillingLimits
	if err := json.Unmarshal(resp.Body, &limits); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("factory: parse billing limits response: %w", err)
	}
	return &limits, resp.StatusCode, nil
}

func workosRefreshTokens(hostCallbackID, refreshToken string) (newAccess string, newRefresh string, statusCode int, err error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {workosProdClientID},
	}
	headers := http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"},
		"Accept":       {"application/json"},
		"User-Agent":   {droidUserAgent},
	}
	resp, err := hostHTTPDo(hostCallbackID, http.MethodPost, workosAuthEndpoint, headers, []byte(form.Encode()))
	if err != nil {
		return "", "", 0, fmt.Errorf("factory: workos refresh request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", resp.StatusCode, fmt.Errorf("factory: workos refresh returned HTTP %d: %s", resp.StatusCode, truncateText(string(resp.Body), 240))
	}
	var parsed struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(resp.Body, &parsed); err != nil || strings.TrimSpace(parsed.AccessToken) == "" {
		return "", "", resp.StatusCode, errors.New("factory: invalid workos refresh response")
	}
	if strings.TrimSpace(parsed.RefreshToken) == "" {
		parsed.RefreshToken = refreshToken
	}
	return parsed.AccessToken, parsed.RefreshToken, resp.StatusCode, nil
}

func tokenCacheKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:12])
}

func resolveCredentials(authCfg factoryAuthFile, hostCallbackID string, forceRefresh bool) (resolvedCreds, *factoryAuthFile, error) {
	if key := strings.TrimSpace(authCfg.APIKey); key != "" {
		return resolvedCreds{
			BearerToken: key,
			BaseURL:     normalizeFactoryBaseURL(authCfg.BaseURL),
			IsAPIKey:    true,
			ExpiresAt:   time.Now().UTC().Add(365 * 24 * time.Hour),
		}, nil, nil
	}

	if strings.EqualFold(strings.TrimSpace(authCfg.Source), "keychain") {
		path, err := defaultKeychainFilePath(authCfg.KeychainPath)
		if err != nil {
			return resolvedCreds{}, nil, err
		}
		keychainMu.Lock()
		defer keychainMu.Unlock()

		creds, rawMap, err := readLocalKeychainCredsLocked(path)
		if err != nil {
			return resolvedCreds{}, nil, err
		}
		exp, jwtOrg := parseJWTExpiryAndOrg(creds.AccessToken)
		needsRefresh := forceRefresh || strings.TrimSpace(creds.AccessToken) == "" || (!exp.IsZero() && time.Now().UTC().Add(tokenRefreshSkewWindow).After(exp))
		if needsRefresh {
			// Force disk re-read first in case Factory.app / droid CLI already rotated the token.
			cachedLocal = nil
			creds, rawMap, err = readLocalKeychainCredsLocked(path)
			if err != nil {
				return resolvedCreds{}, nil, err
			}
			exp, jwtOrg = parseJWTExpiryAndOrg(creds.AccessToken)
			stillNeeds := forceRefresh || strings.TrimSpace(creds.AccessToken) == "" || (!exp.IsZero() && time.Now().UTC().Add(tokenRefreshSkewWindow).After(exp))
			if stillNeeds && strings.TrimSpace(creds.RefreshToken) != "" {
				newAccess, newRefresh, _, errRefresh := workosRefreshTokens(hostCallbackID, creds.RefreshToken)
				if errRefresh != nil {
					return resolvedCreds{}, nil, errRefresh
				}
				if errSave := writeLocalKeychainCredsLocked(path, rawMap, newAccess, newRefresh); errSave != nil {
					return resolvedCreds{}, nil, fmt.Errorf("factory: persist rotated keychain credentials: %w", errSave)
				}
				creds.AccessToken = newAccess
				creds.RefreshToken = newRefresh
				exp, jwtOrg = parseJWTExpiryAndOrg(newAccess)
			}
		}

		orgID := strings.TrimSpace(authCfg.OrgID)
		if orgID == "" {
			orgID = strings.TrimSpace(creds.ActiveOrganizationID)
		}
		if orgID == "" && creds.Whoami != nil {
			orgID = strings.TrimSpace(creds.Whoami.OrgID)
		}
		if orgID == "" {
			orgID = jwtOrg
		}
		baseURL := strings.TrimSpace(authCfg.BaseURL)
		if baseURL == "" && creds.Whoami != nil {
			baseURL = strings.TrimSpace(creds.Whoami.PremBaseHostV2)
		}
		return resolvedCreds{
			BearerToken: creds.AccessToken,
			OrgID:       orgID,
			BaseURL:     normalizeFactoryBaseURL(baseURL),
			ExpiresAt:   exp,
		}, nil, nil
	}

	// Standalone access_token / refresh_token file mode.
	standaloneMu.Lock()
	defer standaloneMu.Unlock()

	token := strings.TrimSpace(authCfg.AccessToken)
	refreshToken := strings.TrimSpace(authCfg.RefreshToken)
	oldRefreshKey := ""
	if refreshToken != "" {
		oldRefreshKey = tokenCacheKey(refreshToken)
		if cached, ok := standaloneTokenCache[oldRefreshKey]; ok {
			token = cached.AccessToken
			refreshToken = cached.RefreshToken
		}
	}

	exp, jwtOrg := parseJWTExpiryAndOrg(token)
	var updatedCfg *factoryAuthFile
	if (forceRefresh || token == "" || (!exp.IsZero() && time.Now().UTC().Add(tokenRefreshSkewWindow).After(exp))) && refreshToken != "" {
		newAccess, newRefresh, _, errRefresh := workosRefreshTokens(hostCallbackID, refreshToken)
		if errRefresh != nil {
			return resolvedCreds{}, nil, errRefresh
		}
		token = newAccess
		refreshToken = newRefresh
		exp, jwtOrg = parseJWTExpiryAndOrg(token)

		pair := cachedTokenPair{
			AccessToken:  newAccess,
			RefreshToken: newRefresh,
			UpdatedAt:    time.Now().UTC(),
		}
		if oldRefreshKey != "" {
			standaloneTokenCache[oldRefreshKey] = pair
		}
		standaloneTokenCache[tokenCacheKey(newRefresh)] = pair

		copyCfg := authCfg
		copyCfg.Type = "factory"
		copyCfg.OAuthProvider = "factory"
		copyCfg.AccessToken = newAccess
		copyCfg.RefreshToken = newRefresh
		updatedCfg = &copyCfg
	}
	if token == "" {
		return resolvedCreds{}, nil, errors.New("factory: missing api_key, access_token, or keychain source")
	}
	orgID := strings.TrimSpace(authCfg.OrgID)
	if orgID == "" {
		orgID = jwtOrg
	}
	return resolvedCreds{
		BearerToken: token,
		OrgID:       orgID,
		BaseURL:     normalizeFactoryBaseURL(authCfg.BaseURL),
		ExpiresAt:   exp,
	}, updatedCfg, nil
}

func buildFactoryAuthFileFromTokens(hostCallbackID, accessToken, refreshToken, customLabel, customBaseURL, customOrgID string) (string, factoryAuthFile, *droidWhoami) {
	_, jwtOrg, jwtEmail, jwtSub := parseJWTClaims(accessToken)
	whoami, _ := fetchFactoryWhoami(hostCallbackID, accessToken, false)

	orgID := strings.TrimSpace(customOrgID)
	if orgID == "" && whoami != nil {
		orgID = strings.TrimSpace(whoami.OrgID)
	}
	if orgID == "" {
		orgID = jwtOrg
	}

	baseURL := strings.TrimSpace(customBaseURL)
	if baseURL == "" && whoami != nil {
		baseURL = strings.TrimSpace(whoami.PremBaseHostV2)
	}
	baseURL = normalizeFactoryBaseURL(baseURL)

	email := jwtEmail
	userID := jwtSub
	if whoami != nil {
		if strings.TrimSpace(whoami.Email) != "" {
			email = strings.TrimSpace(whoami.Email)
		}
		if strings.TrimSpace(whoami.UserID) != "" {
			userID = strings.TrimSpace(whoami.UserID)
		}
	}

	label := strings.TrimSpace(customLabel)
	if label == "" {
		if email != "" {
			label = "Factory Droid (" + email + ")"
		} else if userID != "" {
			label = "Factory Droid (" + truncateText(userID, 16) + ")"
		} else {
			label = "Factory Droid (OAuth)"
		}
	}

	slugSource := firstNonEmpty(email, userID, orgID, generateRandomHex(6))
	fileName := sanitizeAuthFileName("factory-" + slugSource)

	cfg := factoryAuthFile{
		Type:          "factory",
		OAuthProvider: "factory",
		AccessToken:   strings.TrimSpace(accessToken),
		RefreshToken:  strings.TrimSpace(refreshToken),
		OrgID:         orgID,
		BaseURL:       baseURL,
		Label:         label,
		Email:         email,
		UserID:        userID,
	}
	return fileName, cfg, whoami
}

func sanitizeAuthFileName(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, ".json")
	s = strings.TrimSuffix(s, ".JSON")
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	clean := strings.Trim(b.String(), "-._")
	for strings.Contains(clean, "..") {
		clean = strings.ReplaceAll(clean, "..", "-")
	}
	for strings.Contains(clean, "--") {
		clean = strings.ReplaceAll(clean, "--", "-")
	}
	if clean == "" {
		clean = "factory-" + generateRandomHex(6)
	}
	if !strings.HasPrefix(clean, "factory") {
		clean = "factory-" + clean
	}
	if len(clean) > 64 {
		clean = strings.TrimRight(clean[:64], "-._")
	}
	return clean + ".json"
}

func generateRandomHex(numBytes int) string {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
