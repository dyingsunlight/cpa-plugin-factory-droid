# cpa-plugin-factory-droid

Zero-intrusion [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) dynamic library plugins that expose **Factory Droid** accounts and API keys through standard OpenAI (`/v1/chat/completions`, `/v1/responses`), Anthropic (`/v1/messages`), and Gemini (`/v1beta/...`) APIs — integrating natively with CLIProxyAPI's built-in **OAuth Login** and **Quota Management** pages.

## Architecture

One Go codebase builds three lightweight `.so` / `.dylib` plugin flavors so CLIProxyAPI's built-in protocol translators handle cross-protocol translation automatically:

| Plugin ID | Role | Upstream Endpoint | Example Models (`factory/*`) |
| --- | --- | --- | --- |
| `factory-anthropic` | **Core** (Auth Provider + WorkOS OAuth + Quota Provider + Claude Executor) | `/api/llm/a/v1/messages` | `factory/claude-opus-5-5`, `factory/claude-sonnet-4-6`, `factory/claude-haiku-4-5-20251001` |
| `factory-responses` | OpenAI / xAI Responses Executor | `/api/llm/o/v1/responses` | `factory/gpt-6.1-sol`, `factory/gpt-5.4`, `factory/grok-4.7` |
| `factory-chat` | Chat Completions Executor | `/api/llm/o/v1/chat/completions` | `factory/glm-5.3`, `factory/kimi-k3`, `factory/gemini-3.8-flash`, `factory/deepseek-v4.1-flash` |

## Install via CLIProxyAPI Plugin Store

1. In CLIProxyAPI `config.yaml`, enable plugins and add this repository's `registry.json` as a custom store source:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  store-sources:
    - "https://raw.githubusercontent.com/dyingsunlight/cpa-plugin-factory-droid/main/registry.json"
```

2. Open CLIProxyAPI Management WebUI → **Plugins** → **Plugin Store** and install:
   - `factory-anthropic` (required)
   - `factory-responses` (optional, for GPT / Grok models)
   - `factory-chat` (optional, for GLM / Kimi / Gemini / MiniMax / DeepSeek models)

## Login & Quota Management

- **Native OAuth Login**: Open CLIProxyAPI Management WebUI → **OAuth Login** → **Factory Droid**, click Start Login, and confirm the WorkOS device link in your browser. Credentials (`orgId`, `premBaseHostV2`, and rotating WorkOS tokens) are saved and refreshed automatically across all three model flavors.
- **Native Quota Management**: Open CLIProxyAPI Management WebUI → **Quota Management** to view live Factory Droid usage limits (**Standard** and **Droid Core** 5h / Weekly / Monthly windows, reset times, subscription status, and Extra Usage balance) fetched from `GET https://api.factory.ai/api/billing/limits`.

## Building Locally

Requires Go 1.26+ with CGO enabled:

```bash
chmod +x build.sh
./build.sh ./dist
```

Prebuilt releases for `linux/amd64` (Debian Bookworm glibc 2.36+), `linux/arm64`, `darwin/arm64`, and `darwin/amd64` are published automatically on `v*` git tags via GitHub Actions.
