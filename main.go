package main

/*
#include <stdint.h>
#include <stdlib.h>

typedef struct {
	void* ptr;
	size_t len;
} cliproxy_buffer;

typedef int (*cliproxy_host_call_fn)(void*, const char*, const uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_host_free_fn)(void*, size_t);

typedef struct {
	uint32_t abi_version;
	void* host_ctx;
	cliproxy_host_call_fn call;
	cliproxy_host_free_fn free_buffer;
} cliproxy_host_api;

typedef int (*cliproxy_plugin_call_fn)(char*, uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_plugin_free_fn)(void*, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);

typedef struct {
	uint32_t abi_version;
	cliproxy_plugin_call_fn call;
	cliproxy_plugin_free_fn free_buffer;
	cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

extern int cliproxyPluginCall(char*, uint8_t*, size_t, cliproxy_buffer*);
extern void cliproxyPluginFree(void*, size_t);
extern void cliproxyPluginShutdown(void);

static const cliproxy_host_api* stored_host;

static void store_host_api(const cliproxy_host_api* host) {
	stored_host = host;
}

static int call_host_api(const char* method, const uint8_t* request, size_t request_len, cliproxy_buffer* response) {
	if (stored_host == NULL || stored_host->call == NULL) {
		return 1;
	}
	return stored_host->call(stored_host->host_ctx, method, request, request_len, response);
}

static void free_host_buffer(void* ptr, size_t len) {
	if (stored_host != NULL && stored_host->free_buffer != NULL && ptr != NULL) {
		stored_host->free_buffer(ptr, len);
	}
}
*/
import "C"

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"
)

// pluginVersion is injected at build time via -ldflags.
var (
	pluginVersion = "0.4.2"
)

const (
	abiVersion     uint32 = 1
	schemaVersion  uint32 = 10
	pluginID              = "factory-droid"
	providerID            = "factory"
	pluginAuthor          = "dyingsunlight"
	pluginRepoURL         = "https://github.com/dyingsunlight/cpa-plugin-factory-droid"
	factoryLogoURL        = "https://app.factory.ai/logo-180.png"
)

type rpcEnvelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code             string `json:"code"`
	Message          string `json:"message"`
	HTTPStatus       int    `json:"http_status,omitempty"`
	CredentialScoped bool   `json:"credential_scoped,omitempty"`
}

func main() {}

//export cliproxy_plugin_init
func cliproxy_plugin_init(host *C.cliproxy_host_api, plugin *C.cliproxy_plugin_api) C.int {
	if plugin == nil {
		return 1
	}
	C.store_host_api(host)
	plugin.abi_version = C.uint32_t(abiVersion)
	plugin.call = C.cliproxy_plugin_call_fn(C.cliproxyPluginCall)
	plugin.free_buffer = C.cliproxy_plugin_free_fn(C.cliproxyPluginFree)
	plugin.shutdown = C.cliproxy_plugin_shutdown_fn(C.cliproxyPluginShutdown)
	return 0
}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, requestLen C.size_t, response *C.cliproxy_buffer) (rc C.int) {
	defer func() {
		if r := recover(); r != nil {
			writeResponse(response, errorEnvelope("plugin_panic", fmt.Sprintf("panic: %v", r), http.StatusInternalServerError))
			rc = 1
		}
	}()
	if response != nil {
		response.ptr = nil
		response.len = 0
	}
	if method == nil {
		writeResponse(response, errorEnvelope("invalid_method", "method is required", http.StatusBadRequest))
		return 1
	}
	var reqBytes []byte
	if request != nil && requestLen > 0 {
		reqBytes = C.GoBytes(unsafe.Pointer(request), C.int(requestLen))
	}
	raw, ok := dispatchMethod(C.GoString(method), reqBytes)
	writeResponse(response, raw)
	if !ok {
		return 1
	}
	return 0
}

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, length C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
	_ = length
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {}

func dispatchMethod(method string, reqBytes []byte) ([]byte, bool) {
	switch method {
	case "plugin.register", "plugin.reconfigure":
		return handleRegister()
	case "plugin.quiesce", "plugin.shutdown":
		return okEnvelope(map[string]any{})
	case "auth.identifier":
		return handleAuthIdentifier()
	case "auth.parse":
		return handleAuthParse(reqBytes)
	case "auth.refresh":
		return handleAuthRefresh(reqBytes)
	case "auth.login.start":
		return handleAuthLoginStart(reqBytes)
	case "auth.login.poll":
		return handleAuthLoginPoll(reqBytes)
	case "quota.identifier":
		return handleQuotaIdentifier()
	case "quota.describe":
		return handleQuotaDescribe()
	case "quota.fetch":
		return handleQuotaFetch(reqBytes)
	case "quota.reset":
		return handleQuotaReset()
	case "model.static", "model.for_auth":
		return handleModels()
	case "executor.identifier":
		return okEnvelope(map[string]any{"identifier": providerID})
	case "executor.execute":
		return handleExecute(reqBytes)
	case "executor.execute_stream":
		return handleExecuteStream(reqBytes)
	case "executor.count_tokens":
		return errorEnvelope("not_implemented", "count_tokens is not supported by factory plugin", http.StatusNotImplemented), false
	case "executor.http_request":
		return errorEnvelope("not_implemented", "http_request is not supported by factory plugin", http.StatusNotImplemented), false
	default:
		return errorEnvelope("unknown_method", "unknown method: "+method, http.StatusNotImplemented), false
	}
}

func handleRegister() ([]byte, bool) {
	formats := supportedExecutorFormats()
	caps := map[string]any{
		"model_provider":          true,
		"auth_provider":           true,
		"quota_provider":          true,
		"executor":                true,
		"executor_model_scope":    "oauth",
		"executor_input_formats":  formats,
		"executor_output_formats": formats,
	}
	return okEnvelope(map[string]any{
		"schema_version": schemaVersion,
		"metadata": map[string]any{
			"Name":             pluginID,
			"Version":          pluginVersion,
			"Author":           pluginAuthor,
			"GitHubRepository": pluginRepoURL,
			"Logo":             factoryLogoURL,
			"ConfigFields":     []any{},
		},
		"capabilities": caps,
	})
}

func handleAuthIdentifier() ([]byte, bool) {
	return okEnvelope(map[string]any{
		"identifier": providerID,
		"entries": []map[string]any{
			{
				"identifier": providerID,
				"name":       "Factory Droid",
				"logo":       factoryLogoURL,
			},
		},
	})
}

func buildAuthRecord(fileName string, cfg factoryAuthFile, rawJSON []byte) []map[string]any {
	label := strings.TrimSpace(cfg.Label)
	if label == "" {
		if strings.EqualFold(strings.TrimSpace(cfg.Source), "keychain") {
			label = "Factory Droid (Local Keychain)"
		} else if strings.TrimSpace(cfg.APIKey) != "" {
			label = "Factory Droid (API Key)"
		} else if strings.TrimSpace(cfg.Email) != "" {
			label = "Factory Droid (" + strings.TrimSpace(cfg.Email) + ")"
		} else {
			label = "Factory Droid"
		}
	}

	nextRefresh := time.Now().UTC().Add(30 * time.Minute)
	if strings.TrimSpace(cfg.APIKey) != "" {
		nextRefresh = time.Now().UTC().Add(365 * 24 * time.Hour)
	} else if exp, _ := parseJWTExpiryAndOrg(cfg.AccessToken); !exp.IsZero() {
		nextRefresh = exp.Add(-tokenRefreshSkewWindow)
	}

	meta := map[string]any{
		"type":           providerID,
		"oauth_provider": providerID,
		"source":         cfg.Source,
	}
	if strings.TrimSpace(cfg.Email) != "" {
		meta["email"] = strings.TrimSpace(cfg.Email)
	}
	return []map[string]any{
		{
			"Provider":         providerID,
			"ID":               fileName,
			"FileName":         fileName,
			"Label":            label,
			"Prefix":           strings.TrimSpace(cfg.Prefix),
			"ProxyURL":         strings.TrimSpace(cfg.ProxyURL),
			"Disabled":         cfg.Disabled,
			"StorageJSON":      rawJSON,
			"NextRefreshAfter": nextRefresh,
			"Metadata":         meta,
			"Attributes": map[string]string{
				"oauth_provider": providerID,
			},
		},
	}
}

func handleAuthParse(reqBytes []byte) ([]byte, bool) {
	var req struct {
		Provider string `json:"Provider"`
		Path     string `json:"Path"`
		FileName string `json:"FileName"`
		RawJSON  []byte `json:"RawJSON"`
	}
	if err := json.Unmarshal(reqBytes, &req); err != nil {
		return errorEnvelope("invalid_request", err.Error(), http.StatusBadRequest), false
	}
	var cfg factoryAuthFile
	if err := json.Unmarshal(req.RawJSON, &cfg); err != nil {
		return okEnvelope(map[string]any{"Handled": false})
	}
	if !isFactoryAuthFile(cfg, req.Provider) {
		return okEnvelope(map[string]any{"Handled": false})
	}
	fileName := strings.TrimSpace(req.FileName)
	if fileName == "" && strings.TrimSpace(req.Path) != "" {
		fileName = filepath.Base(req.Path)
	}
	if fileName == "" {
		fileName = "factory.json"
	}
	return okEnvelope(map[string]any{
		"Handled": true,
		"Auths":   buildAuthRecord(fileName, cfg, req.RawJSON),
	})
}

func handleAuthLoginStart(reqBytes []byte) ([]byte, bool) {
	var req struct {
		Provider       string         `json:"Provider"`
		BaseURL        string         `json:"BaseURL"`
		Metadata       map[string]any `json:"Metadata"`
		HostCallbackID string         `json:"host_callback_id"`
	}
	if len(bytes.TrimSpace(reqBytes)) > 0 {
		if err := json.Unmarshal(reqBytes, &req); err != nil {
			return errorEnvelope("invalid_request", err.Error(), http.StatusBadRequest), false
		}
	}
	deviceResp, err := workosStartDeviceFlow(req.HostCallbackID)
	if err != nil {
		return errorEnvelope("oauth_start_failed", err.Error(), http.StatusBadGateway), false
	}
	loginURL := firstNonEmpty(deviceResp.VerificationURIComplete, deviceResp.VerificationURI)
	if loginURL == "" {
		return errorEnvelope("oauth_start_failed", "factory: workos returned empty verification_uri", http.StatusBadGateway), false
	}
	state := "factory-" + generateRandomHex(16)
	expiresAt := time.Now().UTC().Add(time.Duration(deviceResp.ExpiresIn) * time.Second)

	meta := map[string]any{
		"device_code":               deviceResp.DeviceCode,
		"user_code":                 deviceResp.UserCode,
		"verification_uri":          deviceResp.VerificationURI,
		"verification_uri_complete": deviceResp.VerificationURIComplete,
		"interval":                  deviceResp.Interval,
	}
	if req.Metadata != nil {
		if lbl, ok := req.Metadata["label"].(string); ok && strings.TrimSpace(lbl) != "" {
			meta["label"] = strings.TrimSpace(lbl)
		}
		if base, ok := req.Metadata["base_url"].(string); ok && strings.TrimSpace(base) != "" {
			meta["base_url"] = strings.TrimSpace(base)
		}
	}
	return okEnvelope(map[string]any{
		"Provider":  "factory",
		"URL":       loginURL,
		"State":     state,
		"ExpiresAt": expiresAt,
		"Metadata":  meta,
	})
}

func handleAuthLoginPoll(reqBytes []byte) ([]byte, bool) {
	var req struct {
		Provider       string         `json:"Provider"`
		State          string         `json:"State"`
		Metadata       map[string]any `json:"Metadata"`
		HostCallbackID string         `json:"host_callback_id"`
	}
	if err := json.Unmarshal(reqBytes, &req); err != nil {
		return errorEnvelope("invalid_request", err.Error(), http.StatusBadRequest), false
	}
	deviceCode, _ := req.Metadata["device_code"].(string)
	deviceCode = strings.TrimSpace(deviceCode)
	if deviceCode == "" {
		return okEnvelope(map[string]any{
			"Status":  "error",
			"Message": "missing device_code in login session metadata",
		})
	}
	status, accessToken, refreshToken, errMsg, err := workosPollDeviceFlow(req.HostCallbackID, deviceCode)
	if err != nil {
		return okEnvelope(map[string]any{
			"Status":  "error",
			"Message": err.Error(),
		})
	}
	if status == "pending" {
		return okEnvelope(map[string]any{
			"Status":  "pending",
			"Message": "Waiting for Factory authorization...",
		})
	}
	if status != "success" {
		return okEnvelope(map[string]any{
			"Status":  "error",
			"Message": firstNonEmpty(errMsg, "Factory authorization failed"),
		})
	}

	customLabel, _ := req.Metadata["label"].(string)
	customBaseURL, _ := req.Metadata["base_url"].(string)
	fileName, cfg, _ := buildFactoryAuthFileFromTokens(req.HostCallbackID, accessToken, refreshToken, customLabel, customBaseURL, "")
	rawJSON, errMarshal := json.MarshalIndent(cfg, "", "  ")
	if errMarshal != nil {
		return errorEnvelope("marshal_error", errMarshal.Error(), http.StatusInternalServerError), false
	}

	return okEnvelope(map[string]any{
		"Status": "success",
		"Auths":  buildAuthRecord(fileName, cfg, rawJSON),
	})
}

func handleAuthRefresh(reqBytes []byte) ([]byte, bool) {
	var req struct {
		AuthID         string            `json:"AuthID"`
		AuthProvider   string            `json:"AuthProvider"`
		StorageJSON    []byte            `json:"StorageJSON"`
		Metadata       map[string]any    `json:"Metadata"`
		Attributes     map[string]string `json:"Attributes"`
		HostCallbackID string            `json:"host_callback_id"`
	}
	if err := json.Unmarshal(reqBytes, &req); err != nil {
		return errorEnvelope("invalid_request", err.Error(), http.StatusBadRequest), false
	}
	var cfg factoryAuthFile
	if len(req.StorageJSON) > 0 {
		_ = json.Unmarshal(req.StorageJSON, &cfg)
	}
	creds, updatedCfg, err := resolveCredentials(cfg, req.HostCallbackID, false)
	if err != nil {
		return errorEnvelope("authentication_error", err.Error(), http.StatusUnauthorized), false
	}
	storageOut := req.StorageJSON
	if updatedCfg != nil {
		if raw, errMarshal := json.MarshalIndent(updatedCfg, "", "  "); errMarshal == nil {
			storageOut = raw
		}
	}
	nextRefresh := time.Now().UTC().Add(30 * time.Minute)
	if creds.IsAPIKey {
		nextRefresh = time.Now().UTC().Add(365 * 24 * time.Hour)
	} else if !creds.ExpiresAt.IsZero() {
		nextRefresh = creds.ExpiresAt.Add(-tokenRefreshSkewWindow)
		if nextRefresh.Before(time.Now().UTC().Add(time.Minute)) {
			nextRefresh = time.Now().UTC().Add(5 * time.Minute)
		}
	}
	return okEnvelope(map[string]any{
		"Auth": map[string]any{
			"Provider":         req.AuthProvider,
			"ID":               req.AuthID,
			"StorageJSON":      storageOut,
			"Metadata":         req.Metadata,
			"Attributes":       req.Attributes,
			"NextRefreshAfter": nextRefresh,
		},
		"NextRefreshAfter": nextRefresh,
	})
}

func handleModels() ([]byte, bool) {
	return okEnvelope(map[string]any{
		"Provider": providerID,
		"Models":   allPluginModels(),
	})
}

type executorRPCRequest struct {
	AuthID         string         `json:"AuthID"`
	AuthProvider   string         `json:"AuthProvider"`
	Model          string         `json:"Model"`
	Format         string         `json:"Format"`
	Stream         bool           `json:"Stream"`
	Headers        http.Header    `json:"Headers"`
	Payload        []byte         `json:"Payload"`
	StorageJSON    []byte         `json:"StorageJSON"`
	AuthMetadata   map[string]any `json:"AuthMetadata"`
	StreamID       string         `json:"stream_id"`
	HostCallbackID string         `json:"host_callback_id"`
}

func parseAuthCfgFromExec(req executorRPCRequest) factoryAuthFile {
	var cfg factoryAuthFile
	if len(req.StorageJSON) > 0 {
		_ = json.Unmarshal(req.StorageJSON, &cfg)
	}
	if cfg.Type == "" && cfg.Source == "" && cfg.APIKey == "" && cfg.AccessToken == "" {
		if src, ok := req.AuthMetadata["source"].(string); ok {
			cfg.Source = src
		}
	}
	return cfg
}

func persistRotatedAuthIfNeeded(authID string, updatedCfg *factoryAuthFile) {
	if updatedCfg == nil {
		return
	}
	fileName := authID
	if idx := strings.Index(fileName, "#"); idx > 0 {
		fileName = fileName[:idx]
	}
	fileName = filepath.Base(strings.TrimSpace(fileName))
	if !strings.HasSuffix(strings.ToLower(fileName), ".json") {
		return
	}
	raw, err := json.MarshalIndent(updatedCfg, "", "  ")
	if err != nil {
		return
	}
	_, _ = hostAuthSave(fileName, raw)
}

func handleExecute(reqBytes []byte) ([]byte, bool) {
	var req executorRPCRequest
	if err := json.Unmarshal(reqBytes, &req); err != nil {
		return errorEnvelope("invalid_request", err.Error(), http.StatusBadRequest), false
	}
	authCfg := parseAuthCfgFromExec(req)
	flavor, upstreamModel, apiProvider, spec := resolveModelRoute(req.Model)
	clientFormat := normalizeClientFormat(req.Format)
	translatedPayload, needsRespTranslation, errTrans := translateInboundRequest(
		clientFormat, flavor, upstreamModel, spec, req.Payload, req.Headers, false,
	)
	if errTrans != nil {
		return errorEnvelope("request_scoped", errTrans.Error(), http.StatusBadRequest), false
	}
	sessionID := conversationSessionID(translatedPayload, req.Headers)
	toolSet := toolSetOf(translatedPayload)
	every := rememberedRenameInFull(toolSet)

	var (
		prepared      upstreamRequest
		resp          hostHTTPResponse
		credRetried   bool
		retriedFull   bool
		betaRetried   bool
		excludedBetas map[string]struct{}
		err           error
	)
	for attempt := 0; attempt < 5; attempt++ {
		prepared, err = prepareUpstreamBody(flavor, translatedPayload, upstreamModel, false, every)
		if err != nil {
			return errorEnvelope("request_scoped", err.Error(), http.StatusBadRequest), false
		}
		creds, updatedCfg, errCred := resolveCredentials(authCfg, req.HostCallbackID, credRetried)
		if errCred != nil {
			return errorEnvelope("authentication_error", errCred.Error(), http.StatusUnauthorized), false
		}
		persistRotatedAuthIfNeeded(req.AuthID, updatedCfg)
		url := creds.BaseURL + endpointPathForFlavor(flavor)
		anthropicBeta := ""
		if flavor == "anthropic" {
			anthropicBeta = filterAnthropicBetaHeader(req.Headers, excludedBetas)
		}
		headers := buildUpstreamHeaders(flavor, apiProvider, creds, sessionID, false, anthropicBeta)
		resp, err = hostHTTPDo(req.HostCallbackID, http.MethodPost, url, headers, prepared.Body)
		if err != nil {
			return errorEnvelope("transient_transport", err.Error(), http.StatusBadGateway), false
		}
		if resp.StatusCode == http.StatusUnauthorized && !credRetried && !creds.IsAPIKey {
			credRetried = true
			continue
		}
		// Factory's list of tool names it refuses grows without notice: refused
		// with tools declared, the request goes once more with each tool
		// renamed. Refused again, it is what the request says.
		if contentRefused(resp.StatusCode, resp.Body) && toolSet != "" && !every {
			every = true
			retriedFull = true
			continue
		}
		if every && retriedFull && !contentRefused(resp.StatusCode, resp.Body) && resp.StatusCode != http.StatusUnauthorized && resp.StatusCode < http.StatusInternalServerError {
			rememberRenameInFull(toolSet)
		}
		if flavor == "anthropic" && !betaRetried {
			if rejected := rejectedAnthropicBetas(resp.StatusCode, resp.Body); len(rejected) > 0 {
				if excludedBetas == nil {
					excludedBetas = make(map[string]struct{}, len(rejected))
				}
				added := false
				for _, b := range rejected {
					if _, exists := excludedBetas[b]; !exists {
						excludedBetas[b] = struct{}{}
						added = true
					}
				}
				if added {
					betaRetried = true
					continue
				}
			}
		}
		break
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		ce := classifyUpstreamError(resp.StatusCode, resp.Body)
		return classifiedErrorEnvelope(ce), false
	}
	if every {
		rememberRenameInFull(toolSet)
	}

	payloadOut := restoreResponseToolNames(prepared, resp.Body, flavor)
	if needsRespTranslation {
		payloadOut = translateNonStreamResponse(clientFormat, flavor, req.Model, req.Payload, prepared.Body, payloadOut)
	} else if flavor == "responses" && strings.EqualFold(strings.TrimSpace(req.Format), "codex") {
		// The codex output parser expects a response event, not a bare body.
		payloadOut = wrapCodexNonStreamResponse(payloadOut)
	}
	outHeaders := http.Header{"Content-Type": {"application/json"}}
	return okEnvelope(map[string]any{
		"Payload": payloadOut,
		"Headers": outHeaders,
	})
}

func handleExecuteStream(reqBytes []byte) ([]byte, bool) {
	var req executorRPCRequest
	if err := json.Unmarshal(reqBytes, &req); err != nil {
		return errorEnvelope("invalid_request", err.Error(), http.StatusBadRequest), false
	}
	authCfg := parseAuthCfgFromExec(req)
	flavor, upstreamModel, apiProvider, spec := resolveModelRoute(req.Model)
	clientFormat := normalizeClientFormat(req.Format)
	translatedPayload, needsRespTranslation, errTrans := translateInboundRequest(
		clientFormat, flavor, upstreamModel, spec, req.Payload, req.Headers, true,
	)
	if errTrans != nil {
		return errorEnvelope("request_scoped", errTrans.Error(), http.StatusBadRequest), false
	}
	sessionID := conversationSessionID(translatedPayload, req.Headers)
	toolSet := toolSetOf(translatedPayload)
	every := rememberedRenameInFull(toolSet)

	var (
		prepared      upstreamRequest
		streamResp    hostHTTPStreamResponse
		errBody       []byte
		credRetried   bool
		retriedFull   bool
		betaRetried   bool
		excludedBetas map[string]struct{}
		err           error
	)
	for attempt := 0; attempt < 5; attempt++ {
		prepared, err = prepareUpstreamBody(flavor, translatedPayload, upstreamModel, true, every)
		if err != nil {
			return errorEnvelope("request_scoped", err.Error(), http.StatusBadRequest), false
		}
		creds, updatedCfg, errCred := resolveCredentials(authCfg, req.HostCallbackID, credRetried)
		if errCred != nil {
			return errorEnvelope("authentication_error", errCred.Error(), http.StatusUnauthorized), false
		}
		persistRotatedAuthIfNeeded(req.AuthID, updatedCfg)
		url := creds.BaseURL + endpointPathForFlavor(flavor)
		anthropicBeta := ""
		if flavor == "anthropic" {
			anthropicBeta = filterAnthropicBetaHeader(req.Headers, excludedBetas)
		}
		headers := buildUpstreamHeaders(flavor, apiProvider, creds, sessionID, true, anthropicBeta)
		streamResp, err = hostHTTPDoStream(req.HostCallbackID, http.MethodPost, url, headers, prepared.Body)
		if err != nil {
			return errorEnvelope("transient_transport", err.Error(), http.StatusBadGateway), false
		}
		if streamResp.StatusCode == http.StatusUnauthorized && !credRetried && !creds.IsAPIKey {
			credRetried = true
			_ = hostHTTPStreamClose(streamResp.StreamID)
			continue
		}
		if streamResp.StatusCode >= 200 && streamResp.StatusCode < 300 {
			break
		}
		errBody = drainHostHTTPStream(streamResp.StreamID, 64*1024)
		_ = hostHTTPStreamClose(streamResp.StreamID)
		if contentRefused(streamResp.StatusCode, errBody) && toolSet != "" && !every {
			every = true
			retriedFull = true
			continue
		}
		if every && retriedFull && !contentRefused(streamResp.StatusCode, errBody) && streamResp.StatusCode != http.StatusUnauthorized && streamResp.StatusCode < http.StatusInternalServerError {
			rememberRenameInFull(toolSet)
		}
		if flavor == "anthropic" && !betaRetried {
			if rejected := rejectedAnthropicBetas(streamResp.StatusCode, errBody); len(rejected) > 0 {
				if excludedBetas == nil {
					excludedBetas = make(map[string]struct{}, len(rejected))
				}
				added := false
				for _, b := range rejected {
					if _, exists := excludedBetas[b]; !exists {
						excludedBetas[b] = struct{}{}
						added = true
					}
				}
				if added {
					betaRetried = true
					continue
				}
			}
		}
		ce := classifyUpstreamError(streamResp.StatusCode, errBody)
		return classifiedErrorEnvelope(ce), false
	}
	if streamResp.StatusCode < 200 || streamResp.StatusCode >= 300 {
		ce := classifyUpstreamError(streamResp.StatusCode, errBody)
		return classifiedErrorEnvelope(ce), false
	}
	if every {
		rememberRenameInFull(toolSet)
	}

	rewriter := (*streamRewriter)(nil)
	if len(prepared.Aliases) > 0 || len(prepared.Wrapped) > 0 {
		rewriter = newStreamRewriter(prepared.Aliases, prepared.Wrapped)
	}
	var translator *streamTranslator
	if needsRespTranslation {
		translator = newStreamTranslator(clientFormat, flavor, req.Model, req.Payload, prepared.Body)
	}
	go relayHostHTTPStream(streamResp.StreamID, req.StreamID, rewriter, translator)

	return okEnvelope(map[string]any{
		"headers": http.Header{"Content-Type": {"text/event-stream"}},
	})
}

func relayHostHTTPStream(httpStreamID, pluginStreamID string, rewriter *streamRewriter, translator *streamTranslator) {
	var streamErr string
	var pending []byte
	emitLine := func(line []byte) error {
		dumpStream(os.Getenv("FACTORY_ADAPT_DUMP_DIR"), pluginStreamID, line)
		return hostStreamEmit(pluginStreamID, line)
	}
	emitTranslated := func(line []byte) error {
		if translator == nil {
			return emitLine(line)
		}
		for _, out := range translator.line(line) {
			if errEmit := emitLine(out); errEmit != nil {
				return errEmit
			}
		}
		return nil
	}
	emit := func(line []byte) error {
		if rewriter == nil {
			return emitTranslated(line)
		}
		for _, out := range rewriter.line(line) {
			if errEmit := emitTranslated(out); errEmit != nil {
				return errEmit
			}
		}
		return nil
	}
	for {
		chunk, err := hostHTTPStreamRead(httpStreamID)
		if err != nil {
			streamErr = err.Error()
			break
		}
		if len(chunk.Payload) > 0 {
			pending = append(pending, chunk.Payload...)
			for {
				idx := bytes.IndexByte(pending, '\n')
				if idx < 0 {
					break
				}
				line := pending[:idx+1]
				// Normalize CRLF -> LF while preserving trailing '\n' for both
				// same-format SSE passthrough and cross-format line translators.
				if len(line) >= 2 && line[len(line)-2] == '\r' {
					normalized := make([]byte, len(line)-1)
					copy(normalized, line[:len(line)-2])
					normalized[len(normalized)-1] = '\n'
					line = normalized
				} else {
					line = bytes.Clone(line)
				}
				pending = pending[idx+1:]
				if errEmit := emit(line); errEmit != nil {
					_ = hostHTTPStreamClose(httpStreamID)
					_ = hostStreamClose(pluginStreamID, "")
					return
				}
			}
		}
		if chunk.Error != "" {
			streamErr = chunk.Error
			break
		}
		if chunk.Done {
			if len(pending) > 0 {
				_ = emit(bytes.Clone(pending))
				pending = nil
			}
			if translator != nil {
				for _, out := range translator.finish() {
					_ = emitLine(out)
				}
			}
			break
		}
	}
	_ = hostHTTPStreamClose(httpStreamID)
	_ = hostStreamClose(pluginStreamID, streamErr)
}

func drainHostHTTPStream(httpStreamID string, maxBytes int) []byte {
	var buf bytes.Buffer
	for buf.Len() < maxBytes {
		chunk, err := hostHTTPStreamRead(httpStreamID)
		if err != nil {
			break
		}
		if len(chunk.Payload) > 0 {
			rem := maxBytes - buf.Len()
			if len(chunk.Payload) > rem {
				buf.Write(chunk.Payload[:rem])
			} else {
				buf.Write(chunk.Payload)
			}
		}
		if chunk.Done || chunk.Error != "" {
			break
		}
	}
	return buf.Bytes()
}

// --- Host RPC bridge helpers ---

type hostHTTPResponse struct {
	StatusCode int         `json:"StatusCode"`
	Headers    http.Header `json:"Headers"`
	Body       []byte      `json:"Body"`
}

type hostHTTPStreamResponse struct {
	StatusCode int         `json:"status_code"`
	Headers    http.Header `json:"headers"`
	StreamID   string      `json:"stream_id"`
}

type hostHTTPStreamReadResponse struct {
	Payload []byte `json:"payload"`
	Error   string `json:"error"`
	Done    bool   `json:"done"`
}

type hostAuthGetResponse struct {
	AuthIndex string          `json:"auth_index"`
	Name      string          `json:"name,omitempty"`
	Path      string          `json:"path,omitempty"`
	JSON      json.RawMessage `json:"json"`
}

type hostAuthSaveResponse struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func callHostRPC(method string, reqObj any, out any) error {
	payload, err := json.Marshal(reqObj)
	if err != nil {
		return err
	}
	cMethod := C.CString(method)
	defer C.free(unsafe.Pointer(cMethod))
	var respBuf C.cliproxy_buffer
	var cReq *C.uint8_t
	if len(payload) > 0 {
		cReq = (*C.uint8_t)(C.CBytes(payload))
		defer C.free(unsafe.Pointer(cReq))
	}
	rc := C.call_host_api(cMethod, cReq, C.size_t(len(payload)), &respBuf)
	var rawResp []byte
	if respBuf.ptr != nil {
		rawResp = C.GoBytes(respBuf.ptr, C.int(respBuf.len))
		C.free_host_buffer(respBuf.ptr, respBuf.len)
	}
	if rc != 0 && len(rawResp) == 0 {
		return fmt.Errorf("host call %s failed (rc=%d)", method, int(rc))
	}
	var env rpcEnvelope
	if err := json.Unmarshal(rawResp, &env); err != nil {
		return fmt.Errorf("decode host call %s envelope: %w", method, err)
	}
	if !env.OK {
		if env.Error != nil {
			return errors.New(env.Error.Message)
		}
		return fmt.Errorf("host call %s returned error", method)
	}
	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("decode host call %s result: %w", method, err)
		}
	}
	return nil
}

func hostAuthGet(authIndex string) (hostAuthGetResponse, error) {
	var resp hostAuthGetResponse
	err := callHostRPC("host.auth.get", map[string]any{
		"auth_index": authIndex,
	}, &resp)
	return resp, err
}

func hostAuthSave(name string, rawJSON []byte) (hostAuthSaveResponse, error) {
	var resp hostAuthSaveResponse
	err := callHostRPC("host.auth.save", map[string]any{
		"name": name,
		"json": json.RawMessage(rawJSON),
	}, &resp)
	return resp, err
}

func hostHTTPDo(callbackID, method, targetURL string, headers http.Header, body []byte) (hostHTTPResponse, error) {
	var resp hostHTTPResponse
	err := callHostRPC("host.http.do", map[string]any{
		"host_callback_id": callbackID,
		"method":           method,
		"url":              targetURL,
		"headers":          headers,
		"body":             body,
	}, &resp)
	return resp, err
}

func hostHTTPDoStream(callbackID, method, targetURL string, headers http.Header, body []byte) (hostHTTPStreamResponse, error) {
	var resp hostHTTPStreamResponse
	err := callHostRPC("host.http.do_stream", map[string]any{
		"host_callback_id": callbackID,
		"method":           method,
		"url":              targetURL,
		"headers":          headers,
		"body":             body,
	}, &resp)
	return resp, err
}

func hostHTTPStreamRead(streamID string) (hostHTTPStreamReadResponse, error) {
	var resp hostHTTPStreamReadResponse
	err := callHostRPC("host.http.stream_read", map[string]any{
		"stream_id": streamID,
	}, &resp)
	return resp, err
}

func hostHTTPStreamClose(streamID string) error {
	if streamID == "" {
		return nil
	}
	return callHostRPC("host.http.stream_close", map[string]any{
		"stream_id": streamID,
	}, nil)
}

func hostStreamEmit(streamID string, payload []byte) error {
	return callHostRPC("host.stream.emit", map[string]any{
		"stream_id": streamID,
		"payload":   payload,
	}, nil)
}

func hostStreamClose(streamID, errMsg string) error {
	req := map[string]any{"stream_id": streamID}
	if errMsg != "" {
		req["error"] = errMsg
	}
	return callHostRPC("host.stream.close", req, nil)
}

func okEnvelope(v any) ([]byte, bool) {
	rawResult, err := json.Marshal(v)
	if err != nil {
		return errorEnvelope("marshal_error", err.Error(), http.StatusInternalServerError), false
	}
	raw, err := json.Marshal(rpcEnvelope{OK: true, Result: rawResult})
	if err != nil {
		return errorEnvelope("marshal_error", err.Error(), http.StatusInternalServerError), false
	}
	return raw, true
}

func errorEnvelope(code, message string, httpStatus int) []byte {
	return classifiedErrorEnvelope(classifiedError{
		Code:       code,
		Message:    message,
		HTTPStatus: httpStatus,
	})
}

func classifiedErrorEnvelope(ce classifiedError) []byte {
	raw, _ := json.Marshal(rpcEnvelope{
		OK: false,
		Error: &rpcError{
			Code:             ce.Code,
			Message:          ce.Message,
			HTTPStatus:       ce.HTTPStatus,
			CredentialScoped: ce.CredentialScoped,
		},
	})
	return raw
}

func writeResponse(response *C.cliproxy_buffer, raw []byte) {
	if response == nil || len(raw) == 0 {
		return
	}
	ptr := C.CBytes(raw)
	if ptr == nil {
		return
	}
	response.ptr = ptr
	response.len = C.size_t(len(raw))
}

// dumpStream appends the lines a request relays, when FACTORY_ADAPT_DUMP_DIR is
// set, so a stream the host or Factory drops can be read back.
func dumpStream(dir, streamID string, line []byte) {
	if dir == "" {
		return
	}
	f, err := os.OpenFile(dir+"/stream-"+streamID+".log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.Write(line)
}
