# cpa-plugin-factory-droid
简体中文 | [English](./README_EN.md)

面向 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) 的 **Factory Droid** 插件。 
插件的请求适配与客户端兼容方式参考自 [magpie 的 Factory 插件实现](https://github.com/magpie-community/plugins/tree/main/packages/factory)。

## 介绍
个人体感 Factory Droid 提供的 Opus 额度似乎是第三方较高的，但是官方对于 IP 过滤有自己的敏感肌，如果登录或者请求失败请先检测 IP 和日志。

### 额度测算

Factory Droid $20 额度：
- 5h 限额大致为 $20
- 1w 限额大致为 $60
- 1m 限额大致为 $240

Devin $20 额度：
- 1d 限额大致为 $15
- 1w 限额大致为 $30
- 1m 限额大致为 $120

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


你也可以自定义添加别名，实现无缝的对接 Claude Code 等工具（只替换端点和 API Key）

## 风险提示

- **非官方项目**：本插件与 Factory 官方无任何关联，依赖非公开的客户端接口与协议行为。
- **稳定性与兼容性风险**：Factory 随时可能调整接口、模型列表或策略校验规则，这可能导致请求返回 `403 content_policy_rejected` 等错误，或导致插件部分/全部功能失效。
- **账号与合规风险**：通过第三方代理或非官方客户端使用 Factory 订阅额度可能违反 Factory 的服务条款（ToS），存在被限流、拒绝服务甚至封禁账号的风险。请在充分了解上述风险的前提下谨慎使用，相关后果需由使用者自行承担。

## 许可证

[MIT](./LICENSE)

## Community Links

[linux.do](https://linux.do)
