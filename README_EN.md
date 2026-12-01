# cpa-plugin-factory-droid
[简体中文](./README.md) | English

A **Factory Droid** plugin for [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI).
Client request adaptation and compatibility are modeled after [magpie's Factory plugin](https://github.com/magpie-community/plugins/tree/main/packages/factory).

## Overview

From personal experience, Factory Droid seems to offer a relatively generous Opus quota compared to other third-party providers. However, Factory is quite strict with IP filtering—if sign-in or requests fail, check your IP and logs first.

### Quota Estimates

Factory Droid $20 plan:
- 5h limit: ~$20
- 1w limit: ~$60
- 1m limit: ~$240

Devin $20 plan:
- 1d limit: ~$15
- 1w limit: ~$30
- 1m limit: ~$120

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

You can also add custom model aliases for seamless integration with tools like Claude Code (replacing only the endpoint and API key).

## Risks & Disclaimer

- **Unofficial project**: This plugin is not affiliated with or endorsed by Factory and relies on undocumented client endpoints and behaviors.
- **Breakage risk**: Factory may change its APIs, model lineup, or policy checks at any time, which can cause errors such as `403 content_policy_rejected` or stop the plugin from working altogether.
- **Account & ToS risk**: Accessing a Factory subscription through third-party proxies or unofficial clients may violate Factory's Terms of Service and can result in rate limiting, service denial, or account suspension. Use at your own risk.

## License

[MIT](./LICENSE)

## Community Links

[linux.do](https://linux.do)
