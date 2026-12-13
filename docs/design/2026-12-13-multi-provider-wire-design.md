# Multiple providers, per-provider keys, native Anthropic Messages (#378)

## Why

jas speaks one wire protocol, OpenAI Chat Completions, and `jas auth`
accepts only `openrouter`, `ollama` and `custom`. Teams that run `jas run`
in CI with their own vendor keys hit two walls:

1. A named provider (`providers.<name>.base_url`) cannot store its own
   key, so every vendor shares `JAS_API_KEY`.
2. There is no native Anthropic Messages adapter. Teams with a direct
   Anthropic key must route through OpenRouter (an extra hop, separate
   billing, compliance, less control over prompt caching).

The fix borrows one idea from pi-agent, the split between a *provider*
(a name with a base URL and a key) and a *wire protocol* (how requests
are encoded), and keeps both lists tiny.

## Goals

- Any valid provider name can hold a key in `auth.json` (`jas auth
  add|rm|rotate <name>`).
- `providers.<name>.api` binds a provider to a wire protocol:
  `openai-completions` (default) or `anthropic-messages`.
- Eighteen built-in presets (below), taken from pi-agent 1.6.0's
  provider table: each is a name, base URL, protocol and the vendor's
  usual key variable, with no model list.
- A native `anthropic-messages` adapter on stdlib `net/http`: streaming,
  tools, prompt caching, thinking shown as reasoning, and the same reject
  and context-length handling the OpenAI adapter has.
- A provider's own key never loses to `JAS_API_KEY`.

## Non-goals

- A vendor catalog: no model lists, prices or per-vendor quirks beyond
  the preset table.
- `openai-responses` (deferred until a model we use needs it).
- Bedrock, Vertex AI, Azure/Foundry native auth, and OAuth subscription
  sign-ins (Codex, Copilot). Reach them through a gateway such as LiteLLM.
- Replaying signed thinking to a different protocol or model (blocks
  are kept, but only the adapter and model that made them receive them).
- Switching provider mid-session (a `/model` switch stays on the
  session's endpoint, as it does today).

## Anti-goals

- No new module dependency. `CGO_ENABLED=0`, the 15 MB binary cap and the
  50 ms cold-start budget (`TestVersion_ColdStart`) stay as they are.
- Nothing about `jas run`, `--json` or the exit codes changes, except the
  documented key-precedence fix below.
- No key ever appears in an error, log line or event (redaction is
  unchanged; new error paths go through the same `HTTPError` shape).

## Approaches considered

1. **Own adapter on stdlib `net/http`.** About 400–600 lines in
   `providers/anthropic*.go`, reusing the SSE reader, the tool-call
   accumulator and a retry loop pulled out of `openai.go`. No
   dependencies, and full control over cache markers, thinking display
   and reject handling. The cost: jas tracks Anthropic API drift itself.
   **Picked.**
2. **The official `anthropic-sdk-go`.** Less wire code, and the SDK
   tracks API changes. Rejected: it pulls in a large dependency tree
   (binary size and cold-start risk), duplicates jas's retries and stream
   types, and still needs a translation layer.
3. **Anthropic's OpenAI-compatible endpoint through the existing
   adapter.** Zero wire code. Rejected: Anthropic positions it for
   testing, and it gives no control over `cache_control` and less usage
   and thinking detail, which defeats the reason for the work.

## Decisions

### Presets

Taken from pi-agent's provider table (`~/.pi/agent`, release 1.6.0):
same names and key variables. Only providers jas can serve are kept:
the two protocols, API-key auth and a fixed URL. Left out: pi-only
protocols (`meta` Responses-only, Mistral's and Google's native APIs),
URLs templated per account (Cloudflare, Vertex), OAuth (Codex, Copilot),
Bedrock and Azure, regional plan variants (qwen/xiaomi token plans,
`-cn` mirrors), and gateways with their own protocols (opencode, vercel,
typesafe, radius).

| Name | Base URL | `api` | Key variable | Key required |
|---|---|---|---|---|
| `openrouter` | `https://openrouter.ai/api/v1` | openai-completions | `OPENROUTER_API_KEY` | yes |
| `ollama` | `http://localhost:11434/v1` | openai-completions | none | no |
| `custom` | the `base_url` setting | openai-completions | none | no |
| `openai` | `https://api.openai.com/v1` | openai-completions | `OPENAI_API_KEY` | yes |
| `anthropic` | `https://api.anthropic.com` | anthropic-messages | `ANTHROPIC_API_KEY` | yes |
| `deepseek` | `https://api.deepseek.com` | openai-completions | `DEEPSEEK_API_KEY` | yes |
| `groq` | `https://api.groq.com/openai/v1` | openai-completions | `GROQ_API_KEY` | yes |
| `cerebras` | `https://api.cerebras.ai/v1` | openai-completions | `CEREBRAS_API_KEY` | yes |
| `together` | `https://api.together.ai/v1` | openai-completions | `TOGETHER_API_KEY` | yes |
| `fireworks` | `https://api.fireworks.ai/inference/v1` | openai-completions | `FIREWORKS_API_KEY` | yes |
| `xai` | `https://api.x.ai/v1` | openai-completions¹ | `XAI_API_KEY` | yes |
| `mistral` | `https://api.mistral.ai/v1` | openai-completions¹ | `MISTRAL_API_KEY` | yes |
| `moonshotai` | `https://api.moonshot.ai/v1` | openai-completions | `MOONSHOT_API_KEY` | yes |
| `kimi-coding` | `https://api.kimi.com/coding/v1` | openai-completions | `KIMI_API_KEY` | yes |
| `zai` | `https://api.z.ai/api/coding/paas/v4` | openai-completions | `ZAI_API_KEY` | yes |
| `nvidia` | `https://integrate.api.nvidia.com/v1` | openai-completions | `NVIDIA_API_KEY` | yes |
| `huggingface` | `https://router.huggingface.co/v1` | openai-completions | `HF_TOKEN` | yes |
| `minimax` | `https://api.minimax.io/anthropic` | anthropic-messages | `MINIMAX_API_KEY` | yes |

¹ pi uses Responses (`xai`) or Mistral's native API. jas uses the
vendor's OpenAI Chat Completions endpoint, which both serve. `zai` is
the GLM Coding Plan endpoint, as in pi.

The presets live in one table in `settings` (name → URL, `api`, key
variable, key required). A `providers.<name>` entry overrides a preset's
`base_url` and `api`. Anything else (Gemini's OpenAI endpoint, vLLM,
LiteLLM, LM Studio, the `-cn` mirrors; Anthropic-compatible LiteLLM
pass-through) is set up with `providers.<name>.base_url` and, when it is
not OpenAI-compatible, `providers.<name>.api`. `docs/providers.md`
lists the presets and gives an example for each common non-preset setup.

The `anthropic` and `minimax` presets depend on the PR 2 adapter. In
PR 1 they exist in the table but fail with a "not built yet" usage
error when they are used.

### Addressing a provider (owner decision)

How a model ref resolves today: `SplitModelRef` treats the segment
before the first `/` as a provider when `KnownProvider` says it is one.
Many new preset names are also OpenRouter vendor segments (`openai/`,
`anthropic/`, `deepseek/`, `mistral/`, `moonshotai/`…), so making every
preset a known prefix would reroute existing OpenRouter ids such as
`anthropic/claude-sonnet-5` straight to the vendor.

Rule: the legacy presets (`openrouter`, `ollama`, `custom`) stay known
prefixes as now. A new preset becomes a known prefix only when the user
opts in, in one of two ways:
- it is the default provider (`provider` setting or `--provider`), or
- a `providers.<name>` entry exists for it (any field, including `api`
  alone).

A key in `auth.json` or a set env variable does **not** opt in, because
an `ANTHROPIC_API_KEY` that happens to be in the environment must not
change routing. `VendorShadowWarning` keeps working for opted-in presets.

Where the rule lives: one method, `File.Addressable(name,
defaultProvider string) bool`. It returns true for a legacy preset, a
`providers.<name>` entry, or `name == defaultProvider` when `name` is a
preset. It replaces `KnownProvider` at every call site, so the rule
cannot drift between them:
- `File.ResolveModel` (it already receives the resolved default,
  `cfgProvider`; `Build` passes the merged `provider`, so `--provider`
  counts);
- `File.VendorShadowWarning`;
- `chatBackend.qualified` in `cmd/jas/chat_settings.go` (otherwise, with
  default `openai`, the ref `openai/gpt-5` would come back as
  `openai/openai/gpt-5`);
- `File.ProviderNames`, used by `jas config list`, which lists the
  legacy presets, the configured entries and the default provider.

A test covers each call site with a new preset as the default and with
it not opted in.
- `Effective.providersFile()` rebuilds entries from both
  `providers.<name>.base_url` and `providers.<name>.api` keys, so an
  entry with only `api` set still counts as configured.

`provider` and `--provider` accept every preset name and every
configured `providers.<name>`. The values only grow, so existing
invocations keep their meaning. Where that is checked:
- The `provider` key's static `oneOf` (`settings/keys.go`) becomes
  `validProviderName`. This is a shape check only, so `jas config set
  provider <name>` works before or after the entry is added. `Options`
  lists the preset names, for help text.
- `Effective.Build` checks that the merged `provider` is a preset or a
  name in `providersFile()`. If not, it fails with a usage error (exit 2)
  that lists the presets and points to `providers.<name>.base_url`. Flag,
  env and config values all reach `Build`, so one check covers them.
- The manual and the jas-run skill list the new values.

### Key precedence (owner decision)

For a provider `P`, the first one found wins:

1. `P`'s `auth.json` entry: its `$ENV` reference when that variable is set,
   else its literal key (unchanged logic).
2. `P`'s preset key variable (the table above).
3. `JAS_API_KEY`.

If none of these yields a key and `P` requires one, jas fails with the
current "no API key for P" error, which names the preset variable too.

An `auth.json` `$ENV` entry whose variable is unset fails as it does
today ("refers to $X, which is not set"). It does not fall through:
configuration that is present but wrong stays loud. A preset variable
beats `JAS_API_KEY` even with no `auth.json`. For example, an
`OPENROUTER_API_KEY` left in a CI environment wins over `JAS_API_KEY`.
The docs say this plainly.

This reverses today's order, in which `JAS_API_KEY` beats everything
(`settings/auth.go` `ResolveKey`). `docs/manual.md` already describes the
new order ("its `auth.json` entry, else `JAS_API_KEY`"), so the code
moves to match the manual. What changes for users: someone who has an
`auth.json` key *and* sets `JAS_API_KEY` to override it for one run now
gets the stored key. The manual's Settings and Auth sections and the
bundled jas-run skill say so. One risk remains, and is documented rather
than fixed: a provider with no key of its own still falls back to
`JAS_API_KEY`, which may belong to another vendor.

`jas auth list` shows where each provider's key comes from, including
the preset variable.

### Settings

- `ProviderEntry` gains `API string \`json:"api,omitempty"\``. It is
  validated when settings load: an unknown value is a usage error
  (exit 2) that names the valid values.
- The `jas auth` allowlist goes. Any name that passes `validProviderName`
  is accepted.
- `KeyRequired` comes from the preset table. Non-preset providers stay
  keyless-capable.
- There is no flat `api` setting. An Anthropic-compatible endpoint needs
  a named provider (`providers.<name>.base_url` plus `.api`). A
  `providers.<name>` entry with only `api` set is a valid entry:
  `providersFile`, `Set`, `Unset` and `Stored` handle both fields, and
  profiles follow the existing `providers.*` rules.
- `session_started` and `model_changed` record `api` next to `provider`
  and `base_url`. `docs/event-log.md` documents the field (additive, so
  the log version does not change).

### Code shape (pass 1)

- `providers/http.go`: the 429/5xx retry loop, `Retry-After`, `HTTPError`
  (no headers, no key) and the idle timeout move out of `openai.go`.
  `OpenAI` behaves exactly as before; the existing tests must pass
  unchanged.
- `providers.Options{BaseURL, APIKey, IdleTimeout, PromptCache}` is shared
  by both adapters.
- `providers.Provider` stays one method (`Stream`). Two small optional
  interfaces sit next to it in `providers`:
  - `Rejecter`: `SkipEffort(model, effort string)` and
    `SetOnReject(func(RejectKind, model, effort, reason string))`. Both
    adapters implement it.
  - `ModelLister`: `Models(ctx) ([]string, error)`. Only `OpenAI`
    implements it (OpenRouter's model list).
- `cmd/jas` `newProvider` switches on `api`, builds the adapter, wires
  remembered effort skips and the reject callback through `Rejecter`
  inside the function (as it does now through the concrete type), and
  returns `providers.Provider`. The reject cache keys on base URL, as now.
- `checkModel` and `cachedModels` take `providers.Provider`. The
  reject-cache checks need no adapter methods. The OpenRouter model-list
  check type-asserts `ModelLister` and is skipped when the adapter does
  not implement it.

### Anthropic adapter (pass 2)

Wire facts below come from Anthropic's current API docs (claude-api
skill, cached 2026-09).

- **Request:** `POST {base}/v1/messages` with headers
  `x-api-key: <key>`, `anthropic-version: 2023-06-01` and
  `content-type: application/json`, and `stream: true` in the body.
- **Messages:** `Request.System` goes to the top-level `system` field as
  text blocks. Assistant `tool_use` maps to `{type: tool_use, id, name,
  input}`. `RoleTool` results map to `tool_result` blocks inside a
  `role: user` message (`is_error` carried over). Adjacent same-role
  messages are merged so roles alternate.
- **Tools:** `{name, description, input_schema}`. A `ToolChoice` of
  `"none"` maps to `{type: "none"}`. jas sends no forced choice
  (`any`/`tool` return a 400 on current models).
- **max_tokens:** required. When `Request.MaxTokens == 0`, send
  `anthropicDefaultMaxTokens` (32000; streaming, so no HTTP-timeout
  concern).
- **Effort and thinking:** `ReasoningEffort` `low|medium|high` maps to
  `output_config: {effort: ...}`, and jas then also sends
  `thinking: {type: "adaptive", display: "summarized"}` so reasoning
  streams (the default display on current models is "omitted", which
  would show nothing). `"off"` sends effort `low` and no `thinking`
  field, because current Opus and Sonnet reject a disabled thinking
  setting. `""` sends neither. A 400 that refuses the effort or
  thinking settings is treated as `RejectEffort`: dropped, remembered
  per model in the existing reject cache, and the request retried once
  without them (older models such as Haiku 4.5 reject `effort` and
  adaptive thinking). Never send `budget_tokens` or sampling parameters
  (both return a 400 on current models).
- **Streaming events:**
  - `message_start` gives usage: input, `cache_read_input_tokens`,
    `cache_creation_input_tokens`.
  - `content_block_start` with `tool_use` gives the ID and name
    (`ToolCallDelta`).
  - `content_block_delta`: `text_delta` → `Text`; `thinking_delta` →
    `Reasoning`; `input_json_delta` → `ArgsFragment`; `signature_delta`
    is ignored.
  - `message_delta` gives output tokens and `stop_reason`.
  - `ping` is ignored, and an `error` event becomes the stream error.
- **Usage:** `PromptTokens` = input + cache read + cache write (jas's
  convention: cached tokens are part of the prompt). `CachedTokens` =
  cache read. `CacheWriteTokens` = cache write.
- **Finish reasons:** `end_turn` and `stop_sequence` → `stop`;
  `tool_use` → `tool_calls`; `max_tokens` → `length`. `refusal` → `stop`,
  with the refusal surfaced as the turn's text when the model sent none,
  so the run ends cleanly rather than looping. `pause_turn` is not
  expected (no server tools).
- **Prompt caching:** with `PromptCache` on or auto (auto is on for this
  adapter), mirror `markCache` in `providers/openai_encode.go`: put
  `cache_control: {type: "ephemeral"}` on the system block and on the
  last content block of each of the last two messages. Each request
  writes the history it sent and the next one reads it back, with the
  earlier marker as a fallback read point. Anthropic renders `tools`
  before `system`, so the system marker caches the tools too. That is 3
  of the 4 breakpoints allowed. A thinking block cannot carry a marker,
  so the marker goes on the last non-thinking block of that message.
- **Thinking blocks are kept and sent back (owner decision).** Current
  models (Opus 5.5 always thinks) may reject a tool loop whose earlier
  thinking is missing. So:
  - `providers.ContentBlock` gains a `BlockThinking` type carrying the
    thinking text, the opaque `signature`, and its origin (`api` and
    model).
  - The adapter stores each thinking block (including `redacted_thinking`
    data) in the assistant message, in order, and sends it back
    unchanged on later requests to the same `api` and model.
  - Every other adapter, and this one for a different model, drops
    origin-mismatched thinking blocks on encode.
  - jas's history edits (elision, compaction) invalidate signatures on
    current models. So requests that carry thinking blocks set
    `thinking.block_binding.prefix_mismatch_behavior: "drop_block"`
    with the beta header `thinking-binding-controls-2026-08-01`, and the
    API drops stale blocks instead of returning a 400.
  - Elision and compaction never rewrite a thinking block's content; they
    may remove whole old turns as they do today.
  - The event log records thinking blocks in `assistant_message`, so
    `/resume` can replay them. They are secret-redacted like the rest,
    and the signature is stored as-is (it is not a credential).
  - `StreamEvent.Reasoning` still streams the summarized text for
    display.
- **Errors:**
  - 429, 500, 502, 503, 504 and 529 (`overloaded_error`) use the shared
    retry loop.
  - A 400 whose message says the prompt is too long → `ErrContextLength`.
  - A 404 `not_found_error` on the model → `RejectModel`.
  - The error body's `error.message` goes into `HTTPError` through the
    existing redaction path.
- **Context window:** no catalog is added. Unknown `claude-*` ids get the
  existing 128000 default and warning, and the docs show how to set
  `models.<id>.context_window` (current Claude models have 1M).

### Testing

- Pass 1: unit tests for key precedence (each row of the table, plus
  "provider key beats `JAS_API_KEY`"), `api` validation, `jas auth add`
  with an arbitrary name, and `newProvider` dispatch. The existing
  OpenAI tests stay green unchanged.
- Pass 2: there is no live Anthropic key. Tests use recorded and
  hand-written SSE fixtures against `httptest`: a text turn, a tool turn
  (parallel calls), thinking deltas, usage with cache read and write,
  each stop reason, an `error` event, 429/529 retries, the context-length
  400, an effort-reject retry, and the request encoding (role merge,
  tool results, cache-marker placement, no thinking blocks sent back).
  The manual calls `anthropic-messages` **experimental (untested
  against the live API)** until the owner runs a live check.
- Fixtures cover the thinking round trip: blocks stored with their
  origin, sent back to the same model with the `drop_block` beta, and
  dropped for another model or adapter. The live check confirms the API
  accepts this shape.

### Docs (same commits as the code)

- `docs/manual.md`: `providers.<name>.api`, the presets, the key
  precedence and the new env vars.
- `docs/providers.md`: the presets table, a config example for each
  OpenAI- and Anthropic-compatible vendor, and the experimental note.
- `README.md`, if its provider overview changes.
- `cmd/jas/manual/jas/SKILL.md`, then `make manual`.
- `cmd/jas/manual/jas-run/SKILL.md`: the key env vars and precedence
  (part of the invocation surface).
- `docs/event-log.md`: the `api` field, and thinking blocks in
  `assistant_message` (PR 2).

## Rollout

- **PR 1:** per-provider auth, the preset table with key variables, the
  opt-in addressing rule, `provider` accepting the new names, the key
  precedence fix, the `api` field (`anthropic-messages` rejected as "not
  built yet"), `providers/http.go`, and `newProvider` returning
  `providers.Provider`. This unlocks OpenAI and the 13 other
  OpenAI-compatible presets.
- **PR 2:** the `anthropic-messages` adapter (making `anthropic` and
  `minimax` usable), `BlockThinking` in core history, the fixtures, and
  the docs marked experimental.

## Left to the builder

- File split inside `providers/` (mirror `openai.go` /
  `openai_encode.go` / `openai_parse.go`).
- Exact wording of new errors, following the existing style.
- Whether `Options` replaces the `OpenAI` struct's fields or the struct
  embeds it, as long as current callers and tests keep working.
