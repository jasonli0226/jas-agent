# Provider setup and cross-provider model picking in the chat

Status: approved by the owner, 2027-01-01.

## Intent

jas can hold several providers at once, but the chat hides it. Adding a
provider means leaving the chat for `jas config set` and `jas auth add`, and
once the default provider is not `openrouter`, `/model` stops listing
OpenRouter's models. The owner should be able to find, add and use any
provider without leaving the chat, with earlier providers still usable.

## Goals

- `/model` lists models from every configured provider, searchable.
- Picking a model on another provider starts a new session on it.
- `/provider` searches presets and own endpoints, and sets up key and URL.

## Non-goals

- Moving a live conversation to another provider. Its history never goes to
  a different vendor; the old session stays available through `/resume`.
- Any change to `jas run`, `--json` or exit codes.
- Removing providers or keys from the chat (`jas auth rm` stays the way).

## Anti-goals

- An API key in the session log, input history, scrollback or an error.
- A key sent to a vendor it was not stored for.
- Fullscreen UI: both pickers stay inline.

## Approaches

- **A. Fix `/model` only.** Smallest, but setup still leaves the chat.
- **B. A plus `/provider`.** Chosen by the owner: covers setup, search and
  use of several providers. Costs a masked input and safe key handling.
- **C. One combined `/model` screen.** One less command, but mixes setup rows
  into a list of hundreds of models.

## Decided by the owner

- Approach B.
- A cross-provider pick applies in a new session, not the current one.
- On the key prompt, Enter with no input keeps the existing key.

## Design

### PR 1: `/model` across providers

The picker shows qualified refs for each *configured* provider: the default
provider, every `providers.<name>` entry, and any legacy preset with its own
key. The current model and `models.*` overrides stay listed.

Model ids come from the provider's `/models` endpoint, cached per base URL
for 24 hours. The picker opens at once with cached and catalog ids and adds
fetched ones as they arrive; fetching runs in a `tea.Cmd`, never in `Update`.
A failed fetch is a notice, and that provider's known ids stay listed. A
typed `/model <ref>` still accepts an id no list contains.

A list request uses only the provider's own key (its `auth.json` entry or its
preset variable). It never sends the `JAS_API_KEY` fallback, which may belong
to another vendor.

Picking a model on another provider in a chat with messages asks:

    eastrouter/z-ai/glm-5.3-flash runs on eastrouter (this chat: openrouter)
    [n] new session now   [d] default for later sessions   [Esc] cancel

- `n` does what `/new` does, on the picked model. If the session cannot open
  (for example, no key), the current one stays.
- `d` stores the global default and leaves this chat as it is.
- An empty chat skips the question and opens the new session.
- Ctrl+S stores the default, then asks the same question without `d`.
- While a turn or background task is running, `/new`'s existing rules apply.

### PR 2: `/provider`

    provider  > east
      eastrouter    https://api.eastrouter.com/v1    key stored
      + add custom endpoint

Rows are presets and `providers.<name>` entries, filtered by typing, with key
state: `key stored`, `$NAME`, `no key needed` or `no key`. `/provider <name>`
goes straight to that provider.

1. **Custom endpoint only:** ask for a name, then a base URL. The URL must be
   `https`, or `http` on a loopback or private address. The wire protocol is
   `openai-completions`; set another with
   `jas config set providers.<name>.api`.
2. **Key prompt**, masked, for every provider except `ollama`:

       API key for eastrouter (Enter keeps the stored key):

   | Existing key | Enter with no input |
   |---|---|
   | stored key or `$NAME` reference | kept unchanged |
   | preset variable set in the environment | used; nothing is stored |
   | none, preset that needs a key | stays on the prompt: `a key is required` |
   | none, custom endpoint | continues without a key |

   Typed input replaces the existing key. Esc cancels with nothing written.
3. **Save** the entry and key together, globally. A newer preset gets a
   `providers.<name>` entry so `<name>/<model>` resolves.
4. **Open `/model`** filtered to that provider. The default model does not
   change until the owner picks one.

With OpenRouter as the default, adding a preset named like an OpenRouter
vendor (`deepseek`, `openai`, …) reroutes bare refs such as `deepseek/…`.
The flow shows the existing vendor-shadow warning and asks before saving.

### Key safety

- The masked input is its own component. Its value never enters the composer,
  input history, a notice or an event.
- The key joins the redactor's exact values before it is first used. Today
  `core.Redactor` is built once at startup and read without a lock, so this
  needs a concurrency-safe add; `-race` tests cover it. A replaced key stays
  redacted until jas exits.
- It goes through `settings.AuthAdd` / `AuthRotate`: `auth.json` at mode 0600,
  and the existing plaintext refusal still applies.
- A replaced key reaches new sessions only; the notice says so when the
  current chat runs on that provider.

## Testing

- Picker lists OpenRouter and a named provider together when the default is
  `custom`, `openrouter` or the named provider.
- List requests never carry `JAS_API_KEY`.
- Cross-provider pick: `n`, `d`, Esc, empty chat, failed open.
- Each row of the Enter table, and Esc writing nothing.
- A typed key appears in no log, history entry or rendered frame.

## Docs

Each PR updates `docs/manual.md` and its embedded copy, the manual skill,
`docs/providers.md`, `CHANGELOG.md`, and the READMEs where the Chat section
changes.

## Left to the builder

Row wording, picker styling, and the cache file layout.
