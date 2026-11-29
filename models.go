package main

import "strings"

const modelPrefix = "factory/"

type modelSpec struct {
	ID                  string
	DisplayName         string
	OwnedBy             string
	APIProvider         string
	ContextLength       int64
	MaxCompletionTokens int64
	Thinking            *thinkingSupport
}

type thinkingSupport struct {
	Min            int      `json:"Min,omitempty"`
	Max            int      `json:"Max,omitempty"`
	ZeroAllowed    bool     `json:"ZeroAllowed,omitempty"`
	DynamicAllowed bool     `json:"DynamicAllowed,omitempty"`
	Levels         []string `json:"Levels,omitempty"`
}

type pluginModelInfo struct {
	ID                  string           `json:"ID"`
	Object              string           `json:"Object"`
	Created             int64            `json:"Created"`
	OwnedBy             string           `json:"OwnedBy"`
	Type                string           `json:"Type"`
	DisplayName         string           `json:"DisplayName"`
	Name                string           `json:"Name"`
	ContextLength       int64            `json:"ContextLength,omitempty"`
	MaxCompletionTokens int64            `json:"MaxCompletionTokens,omitempty"`
	Thinking            *thinkingSupport `json:"Thinking,omitempty"`
}

var (
	// The Claude 5.x and Fable families take adaptive thinking only (a level
	// per request), and reject thinking.type="enabled" with budget_tokens, so
	// they must not be declared budget-capable: CPA's thinking pipeline reads
	// min/max as "this model takes a budget" and would otherwise send Factory
	// a body it answers with HTTP 400. claudeAdaptiveNoZeroThinking is for the
	// models that cannot be turned off at all (claude-opus-5-5, claude-fable-5).
	claudeAdaptiveThinking = &thinkingSupport{
		ZeroAllowed:    true,
		DynamicAllowed: true,
		Levels:         []string{"low", "medium", "high", "xhigh", "max"},
	}
	claudeAdaptiveNoZeroThinking = &thinkingSupport{
		ZeroAllowed:    false,
		DynamicAllowed: true,
		Levels:         []string{"low", "medium", "high", "xhigh", "max"},
	}
	// Claude 4.5 and 4.6 still take an explicit budget.
	claudeThinking = &thinkingSupport{
		Min:            1024,
		Max:            64000,
		ZeroAllowed:    true,
		DynamicAllowed: true,
		Levels:         []string{"low", "medium", "high", "max"},
	}
	openaiThinking = &thinkingSupport{
		ZeroAllowed:    true,
		DynamicAllowed: true,
		Levels:         []string{"low", "medium", "high", "xhigh"},
	}
)

var anthropicModels = []modelSpec{
	{ID: "claude-opus-5-5", DisplayName: "Factory / Claude Opus 5.5", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 1000000, MaxCompletionTokens: 64000, Thinking: claudeAdaptiveNoZeroThinking},
	{ID: "claude-opus-5-5-fast", DisplayName: "Factory / Claude Opus 5.5 Fast", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 1000000, MaxCompletionTokens: 64000, Thinking: claudeAdaptiveNoZeroThinking},
	{ID: "claude-sonnet-5-5", DisplayName: "Factory / Claude Sonnet 5.5", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 1000000, MaxCompletionTokens: 64000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-haiku-5-5", DisplayName: "Factory / Claude Haiku 5.5", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-opus-5", DisplayName: "Factory / Claude Opus 5", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 1000000, MaxCompletionTokens: 64000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-sonnet-5", DisplayName: "Factory / Claude Sonnet 5", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 1000000, MaxCompletionTokens: 64000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-opus-4-8", DisplayName: "Factory / Claude Opus 4.8", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-opus-4-7", DisplayName: "Factory / Claude Opus 4.7", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-opus-4-6", DisplayName: "Factory / Claude Opus 4.6", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeThinking},
	{ID: "claude-sonnet-4-6", DisplayName: "Factory / Claude Sonnet 4.6", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeThinking},
	{ID: "claude-opus-4-5-20251101", DisplayName: "Factory / Claude Opus 4.5", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeThinking},
	{ID: "claude-sonnet-4-5-20250929", DisplayName: "Factory / Claude Sonnet 4.5", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeThinking},
	{ID: "claude-haiku-4-5-20251001", DisplayName: "Factory / Claude Haiku 4.5", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeThinking},
	{ID: "claude-fable-5.2", DisplayName: "Factory / Claude Fable 5.2", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeAdaptiveNoZeroThinking},
	{ID: "claude-fable-5.1", DisplayName: "Factory / Claude Fable 5.1", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeAdaptiveNoZeroThinking},
	{ID: "claude-fable-5", DisplayName: "Factory / Claude Fable 5", OwnedBy: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeAdaptiveNoZeroThinking},
}

var responsesModels = []modelSpec{
	{ID: "gpt-6.2-sol", DisplayName: "Factory / GPT-6.2 Sol", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-6.2-astra", DisplayName: "Factory / GPT-6.2 Astra", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-6.1-sol", DisplayName: "Factory / GPT-6.1 Sol", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-6.1-terra", DisplayName: "Factory / GPT-6.1 Terra", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-6-sol", DisplayName: "Factory / GPT-6 Sol", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-6-astra", DisplayName: "Factory / GPT-6 Astra", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-6-luna", DisplayName: "Factory / GPT-6 Luna", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-5.6-sol", DisplayName: "Factory / GPT-5.6 Sol", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-5.6-terra", DisplayName: "Factory / GPT-5.6 Terra", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-5.6-luna", DisplayName: "Factory / GPT-5.6 Luna", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-5.5", DisplayName: "Factory / GPT-5.5", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-5.4", DisplayName: "Factory / GPT-5.4", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-5.4-mini", DisplayName: "Factory / GPT-5.4 Mini", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-5.3-codex", DisplayName: "Factory / GPT-5.3 Codex", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-5.2-codex", DisplayName: "Factory / GPT-5.2 Codex", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-5.2", DisplayName: "Factory / GPT-5.2", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "gpt-5.1-codex-max", DisplayName: "Factory / GPT-5.1 Codex Max", OwnedBy: "openai", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking},
	{ID: "grok-4.7", DisplayName: "Factory / Grok 4.7", OwnedBy: "xai", APIProvider: "xai", ContextLength: 256000, MaxCompletionTokens: 64000, Thinking: openaiThinking},
	{ID: "grok-4.6", DisplayName: "Factory / Grok 4.6", OwnedBy: "xai", APIProvider: "xai", ContextLength: 256000, MaxCompletionTokens: 64000, Thinking: openaiThinking},
	{ID: "grok-4.5", DisplayName: "Factory / Grok 4.5", OwnedBy: "xai", APIProvider: "xai", ContextLength: 256000, MaxCompletionTokens: 64000, Thinking: openaiThinking},
}

var chatModels = []modelSpec{
	{ID: "glm-5.3", DisplayName: "Factory / GLM-5.3", OwnedBy: "factory", APIProvider: "fireworks", ContextLength: 200000, MaxCompletionTokens: 32768},
	{ID: "glm-5.3-flash", DisplayName: "Factory / GLM-5.3 Flash", OwnedBy: "factory", APIProvider: "fireworks", ContextLength: 200000, MaxCompletionTokens: 32768},
	{ID: "glm-5.2", DisplayName: "Factory / GLM-5.2", OwnedBy: "factory", APIProvider: "baseten", ContextLength: 200000, MaxCompletionTokens: 32768},
	{ID: "glm-5.1", DisplayName: "Factory / GLM-5.1", OwnedBy: "factory", APIProvider: "fireworks", ContextLength: 200000, MaxCompletionTokens: 32768},
	{ID: "kimi-k3", DisplayName: "Factory / Kimi K3", OwnedBy: "factory", APIProvider: "fireworks", ContextLength: 256000, MaxCompletionTokens: 32768},
	{ID: "kimi-k3.1-pro", DisplayName: "Factory / Kimi K3.1 Pro", OwnedBy: "factory", APIProvider: "fireworks", ContextLength: 256000, MaxCompletionTokens: 32768},
	{ID: "kimi-k2.7-code", DisplayName: "Factory / Kimi K2.7 Code", OwnedBy: "factory", APIProvider: "fireworks", ContextLength: 256000, MaxCompletionTokens: 32768},
	{ID: "deepseek-v4.1-flash", DisplayName: "Factory / DeepSeek V4.1 Flash", OwnedBy: "factory", APIProvider: "fireworks", ContextLength: 200000, MaxCompletionTokens: 32768},
	{ID: "deepseek-v4-pro", DisplayName: "Factory / DeepSeek V4 Pro", OwnedBy: "factory", APIProvider: "fireworks", ContextLength: 200000, MaxCompletionTokens: 32768},
	{ID: "minimax-m3", DisplayName: "Factory / MiniMax M3", OwnedBy: "factory", APIProvider: "fireworks", ContextLength: 200000, MaxCompletionTokens: 32768},
	{ID: "minimax-m3.1-flash", DisplayName: "Factory / MiniMax M3.1 Flash", OwnedBy: "factory", APIProvider: "fireworks", ContextLength: 200000, MaxCompletionTokens: 32768},
	{ID: "qwen3.8-max", DisplayName: "Factory / Qwen 3.8 Max", OwnedBy: "factory", APIProvider: "fireworks", ContextLength: 200000, MaxCompletionTokens: 32768},
	{ID: "mistral-large-4", DisplayName: "Factory / Mistral Large 4", OwnedBy: "factory", APIProvider: "mistral", ContextLength: 200000, MaxCompletionTokens: 32768},
	{ID: "gemini-4-neon", DisplayName: "Factory / Gemini 4 Neon", OwnedBy: "google", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536},
	{ID: "gemini-4-argon", DisplayName: "Factory / Gemini 4 Argon", OwnedBy: "google", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536},
	{ID: "gemini-4-carbon", DisplayName: "Factory / Gemini 4 Carbon", OwnedBy: "google", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536},
	{ID: "gemini-4-hydrogen", DisplayName: "Factory / Gemini 4 Hydrogen", OwnedBy: "google", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536},
	{ID: "gemini-3.8-flash", DisplayName: "Factory / Gemini 3.8 Flash", OwnedBy: "google", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536},
	{ID: "gemini-3.1-pro-preview", DisplayName: "Factory / Gemini 3.1 Pro Preview", OwnedBy: "google", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536},
	{ID: "gemini-3-pro-preview", DisplayName: "Factory / Gemini 3 Pro Preview", OwnedBy: "google", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536},
	{ID: "gemini-2.5-pro", DisplayName: "Factory / Gemini 2.5 Pro", OwnedBy: "google", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536},
	{ID: "gemini-2.5-flash", DisplayName: "Factory / Gemini 2.5 Flash", OwnedBy: "google", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536},
}

func allPluginModels() []pluginModelInfo {
	total := len(anthropicModels) + len(responsesModels) + len(chatModels)
	out := make([]pluginModelInfo, 0, total)
	for _, specs := range [][]modelSpec{anthropicModels, responsesModels, chatModels} {
		for _, s := range specs {
			out = append(out, pluginModelInfo{
				ID:                  modelPrefix + s.ID,
				Object:              "model",
				Created:             1764400000,
				OwnedBy:             s.OwnedBy,
				Type:                providerID,
				DisplayName:         s.DisplayName,
				Name:                s.ID,
				ContextLength:       s.ContextLength,
				MaxCompletionTokens: s.MaxCompletionTokens,
				Thinking:            s.Thinking,
			})
		}
	}
	return out
}

// resolveModelRoute maps a requested model ID (with or without the "factory/"
// prefix) to the upstream Factory flavor ("anthropic", "responses", or "chat"),
// bare upstream model name, Factory x-api-provider header value, and catalog
// spec (nil for unknown future models).
func resolveModelRoute(rawModel string) (flavor string, upstreamModel string, apiProvider string, spec *modelSpec) {
	upstreamModel = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rawModel), modelPrefix))
	for i := range anthropicModels {
		if strings.EqualFold(anthropicModels[i].ID, upstreamModel) {
			return "anthropic", anthropicModels[i].ID, anthropicModels[i].APIProvider, &anthropicModels[i]
		}
	}
	for i := range responsesModels {
		if strings.EqualFold(responsesModels[i].ID, upstreamModel) {
			return "responses", responsesModels[i].ID, responsesModels[i].APIProvider, &responsesModels[i]
		}
	}
	for i := range chatModels {
		if strings.EqualFold(chatModels[i].ID, upstreamModel) {
			return "chat", chatModels[i].ID, chatModels[i].APIProvider, &chatModels[i]
		}
	}

	lower := strings.ToLower(upstreamModel)
	switch {
	case strings.HasPrefix(lower, "claude"):
		return "anthropic", upstreamModel, "anthropic", nil
	case strings.HasPrefix(lower, "gpt"), strings.HasPrefix(lower, "o1"), strings.HasPrefix(lower, "o3"), strings.HasPrefix(lower, "o4"):
		return "responses", upstreamModel, "openai", nil
	case strings.HasPrefix(lower, "grok"):
		return "responses", upstreamModel, "xai", nil
	case strings.HasPrefix(lower, "gemini"):
		return "chat", upstreamModel, "google", nil
	case strings.HasPrefix(lower, "mistral"):
		return "chat", upstreamModel, "mistral", nil
	default:
		return "chat", upstreamModel, "fireworks", nil
	}
}
