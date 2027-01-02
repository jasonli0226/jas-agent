# Providers

jas talks to models through two wire protocols (`providers.<name>.api`):
`openai-completions` (the default — any endpoint speaking OpenAI **Chat
Completions** with streaming: `POST <base_url>/chat/completions`, SSE, and
OpenAI-style `tools`) and `anthropic-messages` (native Anthropic Messages,
`POST <base_url>/v1/messages`; experimental, see
[Anthropic Messages](#anthropic-messages-experimental)). Anything that serves
either API works, whether it is listed here or not.

## Set one up in the chat

Run `/provider`, search for a preset or choose **+ add custom endpoint**, and
enter the key at the masked prompt (Enter alone keeps an existing key). jas
then opens `/model` on that provider. Providers you already use keep working.
Details: [manual → Adding a provider in the
chat](manual.md#adding-a-provider-in-the-chat). The rest of this page sets the
same things from the command line.

## How a provider is chosen

Three settings decide where requests go. Each one takes a flag, a `JAS_*`
env var or a `jas config set` value (see [manual → Settings](manual.md#settings)).
`providers.<name>.base_url` (and `.api`) adds a named endpoint addressed as
`<name>/<model>` (below).

| Setting | What it does |
|---|---|
| `provider` | A preset (table in [manual → Providers and models](manual.md#providers-and-models)) or a `providers.<name>` entry; `custom` when unset. Picks the base URL, the protocol and the name the API key is stored under. |
| `base_url` | The API root; jas appends `/chat/completions`. Overrides the preset. |
| `model` | Sent as-is in the request's `model` field. |

The key comes from, in order: `jas auth add <provider>` (stored in
`~/.jas/auth.json`, or as a `$ENV_NAME` reference with `--env`), the
preset's key variable (`OPENROUTER_API_KEY`, `OPENAI_API_KEY`, …), then
`JAS_API_KEY`. jas sends it as `Authorization: Bearer <key>`. Every preset
except `ollama` and `custom` requires a key; named endpoints run without one
when none is set.

A preset other than `openrouter`, `ollama` and `custom` takes `<name>/<model>`
refs only while it is the default provider or has a `providers.<name>` entry.
Its name is also an OpenRouter vendor segment, so with OpenRouter as the
default, `openai/gpt-5` and `anthropic/claude-…` stay OpenRouter ids.

jas sizes its context from a built-in catalog of model ids. A model it does
not know gets 128000 tokens and a warning; set the real window with
`jas config set models.<model>.context_window <tokens>`.

## Support at a glance

**Tested** means the repo has recorded streaming fixtures or live tests for
it. **Should work** means the endpoint is OpenAI-compatible but nothing in the
repo checks it yet.

| Provider | Set up as | `base_url` | Key | Status |
|---|---|---|---|---|
| OpenRouter | `provider openrouter` | preset `https://openrouter.ai/api/v1` | required | Tested (GLM and DeepSeek fixtures, live tests) |
| ollama | `provider ollama` | preset `http://localhost:11434/v1` | none | Tested (qwen2.5:0.5b fixture) |
| vLLM | `providers.<name>` or `custom` | `http://localhost:8000/v1` | optional | Should work |
| LM Studio | `providers.<name>` or `custom` | `http://localhost:1234/v1` | none | Should work |
| llama.cpp server | `providers.<name>` or `custom` | `http://localhost:8080/v1` | optional | Should work |
| OpenAI | `provider openai` | preset `https://api.openai.com/v1` | required | Should work |
| DeepSeek, Groq, Cerebras, Together, Fireworks, xAI, Mistral, Moonshot, Kimi Coding, Z.ai, NVIDIA, Hugging Face | their preset (manual) | preset | required | Should work |
| Microsoft Foundry / Azure OpenAI | `custom` | `https://<resource>.openai.azure.com/openai/v1` | required | Should work, with known gaps (below) |
| Anthropic API (native), MiniMax | `provider anthropic` / `minimax` | preset | required | Experimental (`anthropic-messages`): tested only against recorded streams |

The local servers' URLs are their usual defaults; use whatever host and port
yours listens on.

jas sends `max_tokens` on every request (`max_output_tokens`, default 16000),
lowered to the room left in the model's context window when the window is
known. Endpoints that reject `max_tokens` (OpenAI o-series and gpt-5 on Chat
Completions) need `jas config set max_output_tokens 0`, which omits it.

Recorded streaming fixtures live in `providers/testdata/`.

## Recipes

### OpenRouter

```sh
jas config set provider openrouter
jas auth add openrouter                 # or: --env OPENROUTER_API_KEY
jas config set model z-ai/glm-5.3
```

Claude, GPT, Gemini and other hosted models are reachable here by their
OpenRouter ids.

### ollama

```sh
jas config set provider ollama
jas config set model qwen2.5-coder
```

The model must support tool calling. Set its context window if jas warns
that it is unknown; ollama's own default context is often smaller than the
model's maximum.

### vLLM, LM Studio, llama.cpp and other local servers

Give each endpoint a name of its own. Set a base URL under `providers.<name>.base_url`, store a key
under the same name, and address its models as `<name>/<model>`:

```sh
jas config set providers.vllm.base_url http://localhost:8000/v1
jas config set model vllm/<model id the server reports>
jas config set models.<model id>.context_window 32768
```

If the server wants a key, store it with `jas auth add vllm`. Tool calling
must be enabled on the server (vLLM, for example, needs its tool-call parser
flags).

With several providers configured, `--model openrouter/z-ai/glm-5.3` and
`--model vllm/qwen3-coder` mix freely, and `/model` lists them qualified;
**Ctrl+S** in the picker also stores the choice as the config default.
Picking a model on *another* provider starts a new session on it
([manual → Switching providers](manual.md#switching-providers)).

The text before the first `/` picks the provider when it names one, so
avoid naming a provider after an OpenRouter vendor (`qwen`, `deepseek`, …):
with OpenRouter as the default, `qwen/qwen3-coder` would then go to
`providers.qwen`, not OpenRouter. jas warns on stderr when that happens;
write `openrouter/qwen/qwen3-coder` to stay on OpenRouter.

### Anthropic Messages (experimental)

```sh
jas config set provider anthropic
jas auth add anthropic                  # or just export ANTHROPIC_API_KEY
jas config set model claude-opus-5-5
jas config set models.claude-opus-5-5.context_window 1000000
```

`minimax` works the same way. Other Anthropic-compatible endpoints are named
entries (take the URL from the vendor's docs; Moonshot's is shown):

```sh
jas config set providers.kimi.base_url https://api.moonshot.ai/anthropic
jas config set providers.kimi.api anthropic-messages
jas auth add kimi --env MOONSHOT_API_KEY
jas config set model kimi/<model id>
```

The adapter sends `x-api-key` and `anthropic-version: 2023-06-01`, and
`max_tokens` 32000 when `max_output_tokens` is 0. `reasoning_effort`
`low`/`medium`/`high` becomes `output_config.effort` with adaptive thinking
shown as reasoning. For `kimi-*` models on `api.moonshot.ai` or `api.moonshot.cn`,
`off` sends `thinking.type: disabled` without an effort or beta header, even
when history includes thinking blocks. Other models and endpoints use effort
`low` for `off`, with adaptive thinking and display `omitted` if history carries
thinking blocks. jas sends thinking blocks back to the model that made them.
Adaptive requests use the `thinking-binding-controls-2026-08-01` beta to drop
blocks when elision or compaction has changed the conversation. With `prompt_cache` `auto` or `on`, the system prompt
and the last two messages carry `cache_control` markers.

Experimental: the repo has no live Anthropic key, so the adapter is checked
only against hand-written streams shaped on Anthropic's documented format.
Live behaviour still to confirm: the exact event stream, the thinking-block
round trip, and cache hits.

### OpenAI

```sh
jas config set provider openai
jas auth add openai                     # or just export OPENAI_API_KEY
jas config set model <model id>
```

To keep OpenRouter as the default and still reach OpenAI as `openai/<model>`,
opt the preset in with an entry instead:

```sh
jas config set providers.openai.api openai-completions
jas config set model openai/<model id>
```

The other OpenAI-compatible presets work the same way (`provider deepseek`,
`provider groq`, …). Endpoints without a preset (a `-cn` mirror, Gemini's
OpenAI endpoint, LiteLLM) are named entries:

```sh
jas config set providers.gemini.base_url https://generativelanguage.googleapis.com/v1beta/openai
jas auth add gemini --env GEMINI_API_KEY
jas config set model gemini/<model id>
```

The older flat form still works and stays the default provider (reserved
name `default`; `custom` remains an ordinary alias for it):

```sh
jas config set provider custom
jas config set base_url https://api.openai.com/v1
jas config set model <model id>
```

### Microsoft Foundry / Azure OpenAI

Use the Azure OpenAI **v1** endpoint. It needs no `api-version`, and it
accepts the resource key as a Bearer token, which is what jas sends.

```sh
jas config set provider custom
jas config set base_url https://<resource>.openai.azure.com/openai/v1
jas auth add custom                     # the resource's key
jas config set model <deployment name>
jas config set models.<deployment name>.context_window <tokens>
```

- `model` is your **deployment name**, not the model's name. Deployment
  names are your own, so jas cannot look up the window; set it.
- `https://<resource>.services.ai.azure.com/openai/v1` is the same route.
  OpenAI models and the other models Azure sells on this route (DeepSeek,
  Grok, MAI) all work the same way.
- The older `/openai/deployments/<name>/chat/completions?api-version=...`
  URLs do not work: jas cannot add a query string, and those URLs want an
  `api-key` header.
- Claude in Foundry uses Anthropic's Messages API (`/anthropic`), so it does
  not work.

Known gaps, until jas has a dedicated `foundry` provider:

- **Reasoning effort with tools.** jas always sends tools, and on Chat
  Completions Azure limits which `reasoning_effort` values go with them.
  gpt-5.6 works with `reasoning_effort` unset (the model still reasons) or
  `off` (it does not); `low`, `medium` and `high` fail. gpt-6-sol,
  gpt-6-luna and gpt-6.1-terra work only with `off`. gpt-6-astra,
  gpt-6.1-sol and the gpt-6.2 models take tools only on the Responses API,
  so they do not work with jas. Not yet tried live.
- **Reasoning models reject `max_tokens`.** Set `max_output_tokens` to 0
  (see above).
- **Filtered answers look finished.** When Azure's content filter cuts a
  reply short, jas treats the partial reply as complete.
- **Rate-limit waits.** Azure sends its wait hint in `retry-after-ms`; jas
  reads only `Retry-After` and falls back to its own 1/2/4 s backoff.
- **Untested.** No fixture or live test covers Foundry yet.

The full findings, with sources and open questions, are in
[research/microsoft-foundry-provider.md](research/microsoft-foundry-provider.md).

## Reasoning effort

`reasoning_effort` (`off`, `low`, `medium`, `high`; unset sends nothing) goes
to OpenRouter as `reasoning: {effort}` and to every other endpoint as the
standard `reasoning_effort` field; `off` is sent as `none` on both. Which
values a model accepts is up to the model. A value it refuses gets HTTP 400;
jas then warns, retries without an effort and remembers the refusal (manual,
Provider refusals):

| Endpoint | What to know |
|---|---|
| OpenRouter | Accepts `none` to `max`, but some models refuse to stop thinking: z-ai/glm-5.3 rejects `off` (`Reasoning is mandatory for this endpoint`), so use `low`. DeepSeek models take `off`. Tried live. |
| OpenAI, Microsoft Foundry | Per model: gpt-5.1 and later take `none`; o-series take only `low` to `high`; some newer models reject `none`. With tools on Chat Completions, see the Foundry gaps above. |
| ollama | Takes `reasoning_effort` for thinking models; `none` turns thinking off. |
| vLLM, llama.cpp, LM Studio | Passed to the model's chat template; support depends on the model, and some templates reject it. Leave it unset if requests fail. |

Sources: [OpenRouter reasoning tokens](https://openrouter.ai/docs/use-cases/reasoning-tokens),
[Azure OpenAI reasoning models](https://learn.microsoft.com/azure/foundry/openai/how-to/reasoning),
[OpenAI reasoning guide](https://developers.openai.com/api/docs/guides/reasoning),
[ollama OpenAI compatibility](https://docs.ollama.com/api/openai-compatibility),
[vLLM reasoning outputs](https://docs.vllm.ai/en/latest/features/reasoning_outputs/).

## Prompt caching

jas keeps the prompt prefix (tools, system prompt, skill catalog,
`AGENTS.md`, earlier history) byte-stable between requests so providers can
cache it. Providers with automatic caching, such as OpenAI and DeepSeek,
need nothing from jas. Anthropic models cache nothing unless the
request marks where the cached prefix ends, so the `prompt_cache` setting
adds `cache_control: {"type": "ephemeral"}` markers on the system prompt and
the last two messages (3 of Anthropic's 4 allowed):

| Value | Marks |
|---|---|
| `auto` (default) | Claude models (`anthropic/` or `claude` in the id) on any endpoint; Gemini models only on OpenRouter, since Google's own endpoint may refuse the field |
| `on` | every model; for a proxy such as LiteLLM serving Claude under another name |
| `off` | none |

A marked message's `content` is sent as a list of text parts instead of a
string; every other request is unchanged. Cache hits show as `cached_tokens`
in `usage` events and count as 0.1 of a token against `--max-tokens`.

Source: [OpenRouter prompt caching](https://openrouter.ai/docs/features/prompt-caching).

## What makes an endpoint work

An endpoint works with jas if it:

- serves `POST /chat/completions` under `base_url`, with no required query
  parameters;
- accepts `Authorization: Bearer <key>`, or no key at all;
- streams with `stream: true` as OpenAI-style server-sent events, ending in
  `data: [DONE]`;
- supports `tools` and returns tool calls as streamed `tool_calls` deltas.

If any of these is missing, the provider needs its own adapter.
