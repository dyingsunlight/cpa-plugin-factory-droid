# cpa-plugin-factory-droid

[简体中文](./README.md) | English

A unified **Factory Droid** plugin for [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI). It exposes Factory Droid subscriptions and API keys through standard OpenAI (`/v1/chat/completions`, `/v1/responses`), Anthropic (`/v1/messages`), and Gemini (`/v1beta/...`) endpoints under a single plugin and a single credential card, with native **OAuth Login** and **Quota Management** support in the management panel.

Prebuilt binaries are published for `amd64` and `arm64` across Linux, macOS, and Windows, and work with clients such as Claude Code, Codex CLI, and standard OpenAI / Anthropic / Gemini SDKs.

## Usage

### 1. Install via Plugin Store

Enable plugins in CLIProxyAPI's `config.yaml` and add this repository's store source:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  store-sources:
    - "https://raw.githubusercontent.com/dyingsunlight/cpa-plugin-factory-droid/main/registry.json"
```

Open CLIProxyAPI Management Panel → **Plugins** → **Plugin Store**, then install **`factory-droid`**.

> If you previously installed the legacy split plugins (`factory-anthropic` / `factory-responses` / `factory-chat`), uninstall them first and install `factory-droid`. Existing auth files are reused automatically with no need to sign in again.

### 2. Sign In & View Quota

- **OAuth Login**: Open Management Panel → **OAuth Login** → **Factory Droid**, then complete authorization in your browser. Tokens are persisted and refreshed automatically.
- **Static API Key**: You can also upload or place a JSON credential file under `auths/`:
  ```json
  {
    "type": "factory",
    "api_key": "fk-your-api-key",
    "base_url": "https://api.factory.ai",
    "label": "Factory API Key"
  }
  ```
- **Quota**: View `Standard` and `Droid Core` usage limits and reset windows directly on the **Auth Files** card or the **Quota Management** page.

### 3. Call Models

All models use the `factory/` prefix to avoid colliding with native providers, for example:

- Claude: `factory/claude-opus-5-5`, `factory/claude-sonnet-5-5`, `factory/claude-opus-4-6`, `factory/claude-sonnet-4-6`
- OpenAI / xAI: `factory/gpt-6.2-sol`, `factory/gpt-6.1-sol`, `factory/gpt-5.4`, `factory/grok-4.7`
- Others: `factory/glm-5.3`, `factory/kimi-k3`, `factory/gemini-4-neon`, `factory/deepseek-v4.1-flash`, `factory/minimax-m3`, `factory/qwen3.8-max`

Query `/v1/models` or click **Models** on the credential card in the management panel for the full list.

## Reference

Client request adaptation and compatibility are modeled after [magpie's Factory plugin](https://github.com/magpie-community/plugins/tree/main/packages/factory). Cross-protocol translation reuses CLIProxyAPI's public `sdk/translator/builtin` package.

## Risks & Disclaimer

- **Unofficial project**: This plugin is not affiliated with or endorsed by Factory and relies on undocumented client endpoints and behaviors.
- **Breakage risk**: Factory may change its APIs, model lineup, or policy checks at any time, which can cause errors such as `403 content_policy_rejected` or stop the plugin from working altogether.
- **Account & ToS risk**: Accessing a Factory subscription through third-party proxies or unofficial clients may violate Factory's Terms of Service and can result in rate limiting, service denial, or account suspension. Use at your own risk.

## License

[MIT](./LICENSE)
