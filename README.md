# cpa-plugin-factory-droid

Zero-intrusion [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) dynamic library plugins that expose **Factory Droid** accounts and API keys through standard OpenAI (`/v1/chat/completions`, `/v1/responses`), Anthropic (`/v1/messages`), and Gemini (`/v1beta/...`) APIs — complete with a built-in **WebUI credential manager** and **WorkOS browser OAuth login**.

## Architecture

One Go codebase builds three lightweight `.so` / `.dylib` plugin flavors so CLIProxyAPI's built-in protocol translators handle cross-protocol translation automatically:

| Plugin ID | Role | Upstream Endpoint | Example Models (`factory/*`) |
| --- | --- | --- | --- |
| `factory-anthropic` | **Core** (Auth Provider + WorkOS OAuth + WebUI + Claude Executor) | `/api/llm/a/v1/messages` | `factory/claude-opus-5-5`, `factory/claude-sonnet-4-6`, `factory/claude-haiku-4-5` |
| `factory-responses` | OpenAI / xAI Responses Executor | `/api/llm/o/v1/responses` | `factory/gpt-6.1-sol`, `factory/gpt-5.4`, `factory/grok-4.7` |
| `factory-chat` | Chat Completions Executor | `/api/llm/o/v1/chat/completions` | `factory/glm-5.3`, `factory/kimi-k3`, `factory/gemini-3.8-flash`, `factory/minimax-m2.7` |

## Install via CLIProxyAPI Plugin Store

1. In CLIProxyAPI `config.yaml` (or via the Management WebUI **Config** editor), enable plugins and add this repository's `registry.json` as a custom store source:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  store-sources:
    - "https://raw.githubusercontent.com/dyingsunlight/cpa-plugin-factory-droid/main/registry.json"
```

2. Open CLIProxyAPI Management WebUI → **Plugins** → **Plugin Store**.
3. Install and enable all three plugins:
   - `factory-anthropic` (required)
   - `factory-responses` (optional, for GPT / Grok models)
   - `factory-chat` (optional, for GLM / Kimi / Gemini / MiniMax / DeepSeek models)

## Managing Credentials in the WebUI

No manual JSON file editing required:

- **Option 1 — Native OAuth Login**: Go to CLIProxyAPI Management WebUI → **OAuth Login** → **Factory Droid**, click Start Login, open the WorkOS verification link in your browser, and authorize. Tokens and `orgId` / `premBaseHostV2` are fetched and saved automatically.
- **Option 2 — Dedicated Factory Droid WebUI**: Open **Factory Droid** in the Management WebUI sidebar (`/v0/resource/plugins/factory-anthropic/ui`). From here you can:
  - Run one-click **WorkOS Browser Login** (Device Flow)
  - Add or edit **Factory API Keys (`fk-...`)** with one-click connectivity testing
  - Import or rotate standalone **OAuth tokens** (`refresh_token` / `access_token`)
  - Enable, disable, test (`/api/cli/whoami`), or delete credentials

> All credential mutation endpoints are served under CPA's authenticated Management API (`/v0/management/plugins/factory-droid/*`) and never expose raw secrets back to the browser.

## Building Locally

Requires Go 1.26+ with CGO enabled:

```bash
chmod +x build.sh
./build.sh ./dist
```

Prebuilt releases for `linux/amd64` (Debian Bookworm glibc 2.36+), `linux/arm64`, `darwin/arm64`, and `darwin/amd64` are published automatically on `v*` git tags via GitHub Actions.
