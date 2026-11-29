# cpa-plugin-factory-droid

简体中文 | [English](./README_EN.md)

面向 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) 的 **Factory Droid** 插件，单个插件即可接入 Factory Droid 订阅账号或 API Key，通过标准的 OpenAI（`/v1/chat/completions`、`/v1/responses`）、Anthropic（`/v1/messages`）和 Gemini（`/v1beta/...`）接口调用全部 `factory/*` 模型，并原生支持管理面板的 **OAuth 登录**与**额度查询**。

提供 Linux / macOS / Windows 的 `amd64` 与 `arm64` 预编译产物，支持 Claude Code、Codex CLI、OpenAI / Anthropic / Gemini 等常见客户端。

## 如何使用

### 1. 通过插件商店安装

在 CLIProxyAPI 的 `config.yaml` 中启用插件并添加本仓库的商店源：

```yaml
plugins:
  enabled: true
  dir: "plugins"
  store-sources:
    - "https://raw.githubusercontent.com/dyingsunlight/cpa-plugin-factory-droid/main/registry.json"
```

打开 CLIProxyAPI 管理面板 → **插件** → **插件商店**，安装 **`factory-droid`** 即可。

> 如果此前安装过旧版拆分的 `factory-anthropic` / `factory-responses` / `factory-chat`，卸载旧插件后直接安装 `factory-droid` 即可，已有认证文件会自动沿用，无需重新登录。

### 2. 登录与查看额度

- **OAuth 登录**：管理面板 → **OAuth 登录** → 选择 **Factory Droid**，打开授权链接完成登录。Token 会自动保存与续期。
- **静态 API Key**：也可在 `auths/` 下手动添加凭据文件（或通过管理面板上传）：
  ```json
  {
    "type": "factory",
    "api_key": "fk-your-api-key",
    "base_url": "https://api.factory.ai",
    "label": "Factory API Key"
  }
  ```
- **额度查看**：在管理面板的 **认证文件** 卡片或 **额度管理** 页面可直接查看 `Standard` 与 `Droid Core` 额度及重置时间。

### 3. 调用模型

所有模型统一带 `factory/` 前缀，避免与原生提供商冲突，常见示例：

- Claude：`factory/claude-opus-5-5`、`factory/claude-sonnet-5-5`、`factory/claude-opus-4-6`、`factory/claude-sonnet-4-6`
- OpenAI / xAI：`factory/gpt-6.2-sol`、`factory/gpt-6.1-sol`、`factory/gpt-5.4`、`factory/grok-4.7`
- 其他模型：`factory/glm-5.3`、`factory/kimi-k3`、`factory/gemini-4-neon`、`factory/deepseek-v4.1-flash`、`factory/minimax-m3`、`factory/qwen3.8-max`

完整模型列表可在客户端请求 `/v1/models` 或在管理面板点击卡片的「模型」查看。

## 实现参考

本插件的请求适配与客户端兼容方式参考自 [magpie 的 Factory 插件实现](https://github.com/magpie-community/plugins/tree/main/packages/factory)，跨协议转换直接复用 CLIProxyAPI 官方公开的 `sdk/translator/builtin`。

## 风险提示

- **非官方项目**：本插件与 Factory 官方无任何关联，依赖非公开的客户端接口与协议行为。
- **稳定性与兼容性风险**：Factory 随时可能调整接口、模型列表或策略校验规则，这可能导致请求返回 `403 content_policy_rejected` 等错误，或导致插件部分/全部功能失效。
- **账号与合规风险**：通过第三方代理或非官方客户端使用 Factory 订阅额度可能违反 Factory 的服务条款（ToS），存在被限流、拒绝服务甚至封禁账号的风险。请在充分了解上述风险的前提下谨慎使用，相关后果需由使用者自行承担。

## 许可证

[MIT](./LICENSE)
