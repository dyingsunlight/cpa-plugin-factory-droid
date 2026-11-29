# cpa-plugin-factory-droid

Zero-intrusion [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) dynamic library plugin (`factory-droid`) that exposes **Factory Droid** accounts and API keys through standard OpenAI (`/v1/chat/completions`, `/v1/responses`), Anthropic (`/v1/messages`), and Gemini (`/v1beta/...`) APIs — integrating natively with CLIProxyAPI's built-in **OAuth Login** and **Quota Management** pages.

## Architecture

A single unified `.so` / `.dylib` plugin (`factory-droid`, provider `factory`) handles OAuth login, Quota tracking, client adaptation, and all 58 `factory/*` models under one credential card. Same-protocol requests pass through zero-loss, while cross-protocol requests are translated automatically via CLIProxyAPI's public `sdk/translator/builtin` registry:

| Model Family | Upstream Endpoint | Example Models (`factory/*`) |
| --- | --- | --- |
| Claude | `/api/llm/a/v1/messages` | `factory/claude-opus-5-5`, `factory/claude-sonnet-4-6`, `factory/claude-haiku-4-5-20251001` |
| OpenAI GPT & xAI Grok | `/api/llm/o/v1/responses` | `factory/gpt-6.1-sol`, `factory/gpt-5.4`, `factory/grok-4.7` |
| GLM / Kimi / Gemini / MiniMax / DeepSeek / Qwen / Mistral | `/api/llm/o/v1/chat/completions` | `factory/glm-5.3`, `factory/kimi-k3`, `factory/gemini-4-neon`, `factory/deepseek-v4.1-flash` |

## Client adaptation (Claude Code, Codex, pi, omp, dsh)

Factory only accepts its own client's requests: a request that still carries
another agent's fixed metadata — its identity line, environment paragraph,
model line, compaction summary, skills list, or a tool the policy check happens
to refuse by name — is answered `403 content_policy_rejected`, and the check
reads the whole conversation, so one such fragment keeps the session refused.
This plugin rewrites exactly that fixed metadata and leaves the caller's
instructions, history, file contents and tool arguments as they are, following
[magpie's Factory plugin](https://github.com/magpie-community/plugins/tree/main/packages/factory)
(measured against Factory's live upstream on 2026-11-29):

- **droid preamble first** — every request opens with `You are Droid, an AI
  software engineering agent built by Factory.`, as droid's own requests do.
- **Identity lines** — Claude Code's (`…Anthropic's official CLI for Claude.`,
  the Agent SDK variants), pi's, omp's, dsh's and Codex's fixed openings are
  replaced with plain text.
- **Generated context** — the `# Environment` paragraph, `You are powered by the
  model …` line (including the bullet form Claude Code uses), the skills list's
  `update-config` entry, the `(user's private global instructions …)` phrase and
  the fast-mode note are rewritten; the values in them stay.
- **Compaction and restore turns** — the summary header, restored file notes,
  Read-tool reminders, invoked-skills reminders and changed-file attachments are
  adapted block by block, so a long Claude Code session keeps working after
  `/compact` (the `content_policy_rejected`-after-compaction bug).
- **Tool names** — Factory refuses some declared tool names outright (`Bash`,
  `Write`, `Agent`, `NotebookEdit`, `EnterPlanMode`, …). A refused tool goes out
  under droid's own name for the job (`Bash` → `Execute`, `Write` → `Create`,
  `Agent` → `Task`) or a salted alias, and the reply is mapped back so the
  client sees its own names. If Factory refuses a name the alias table does not
  know yet (its list moves), the request is retried once with every tool
  renamed, and that tool set is remembered.
- **Tool schemas** — a schema with `anyOf`/`oneOf`/`allOf` at its root (which
  Factory rejects with HTTP 400) is wrapped under a single `arguments`
  property and unwrapped in the reply, streaming included.
- **Transport details** — `context_management` is removed (Factory rejects it),
  Claude Code's tool-search declarations are turned off (the tools are declared
  in full), text quoted from refused phrases is JSON-encoded losslessly rather
  than deleted, and the `x-session-id` is stable per conversation so Factory's
  prompt cache holds.
- **Thinking** — Claude 5.x and Fable models are declared adaptive-only in the
  model list, so CLIProxyAPI sends `thinking.type=adaptive` + `output_config.effort`
  instead of a `budget_tokens`/"enabled" pair Factory rejects.

Standard Anthropic clients still work unchanged: a request that already looks
like droid's goes through byte for byte.

### Wire formats

`factory-droid` accepts `claude`, `openai-response`, `openai`, `gemini`, and `interactions` directly, passing matching requests through unchanged and translating cross-protocol requests in-plugin via `sdk/translator/builtin` so every client (Claude Code, Codex CLI, OpenAI SDK, Gemini CLI) can call any `factory/*` model through one credential.

### Debugging a refusal

`FACTORY_ADAPT_DUMP_DIR=<dir>` makes the plugin write every request as it
arrives (`payload-*.json`), as it is sent (`body-*.json`), and every line it
relays to the host (`stream-<id>.log`), so a refusal or a dropped stream can be
read back. Offline, the same adaptation is one command:

```bash
FACTORY_IN=capture.json FACTORY_OUT=/tmp/adapted.json FACTORY_FLAVOR=anthropic go test -run TestAdaptFile -v .
```

### Tests

`go test ./...` runs the adaptation suites: real captured Claude Code 2.1.72
requests for all three routes (`testdata/`), the post-compaction restore turn,
and the phrase/tool-rename/schema-wrapping cases that Factory's check is known to
refuse. Every `testdata/` request is a captured client body, not a
reconstruction.

## Install via CLIProxyAPI Plugin Store

1. In CLIProxyAPI `config.yaml`, enable plugins and add this repository's `registry.json` as a custom store source:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  store-sources:
    - "https://raw.githubusercontent.com/dyingsunlight/cpa-plugin-factory-droid/main/registry.json"
```

2. Open CLIProxyAPI Management WebUI → **Plugins** → **Plugin Store** and install **`factory-droid`**.
   (If upgrading from `v0.3.x`, uninstall the legacy `factory-anthropic`, `factory-responses`, and `factory-chat` plugins first — your existing `auths/factory*.json` files are picked up automatically.)

## Login & Quota Management

- **Native OAuth Login**: Open CLIProxyAPI Management WebUI → **OAuth Login** → **Factory Droid**, click Start Login, and confirm the WorkOS device link in your browser. Credentials (`orgId`, `premBaseHostV2`, and rotating WorkOS tokens) are saved and refreshed automatically across all three model flavors.
- **Native Quota Management**: Open CLIProxyAPI Management WebUI → **Quota Management** to view live Factory Droid usage limits (**Standard** and **Droid Core** 5h / Weekly / Monthly windows, reset times, subscription status, and Extra Usage balance) fetched from `GET https://api.factory.ai/api/billing/limits`.

## Building Locally

Requires Go 1.26+ with CGO enabled:

```bash
chmod +x build.sh
./build.sh ./dist
```

Prebuilt releases for `linux/amd64`, `linux/arm64` (Debian Bookworm glibc 2.36+), `darwin/amd64`, `darwin/arm64`, `windows/amd64`, and `windows/arm64` are published automatically on `v*` git tags via GitHub Actions.
