# Onboarding Spec — conduit-code desktop first screen

This document records the original onboarding design. The shipped desktop starts
the Go sidecar before onboarding. See [the current API](../../docs/DESKTOP-SERVER-API.md)
for the implemented contract and [README.md](README.md) for launch instructions.

Every config shape below was verified against a live `~/.conduit/conduit.json`
and the Go structs in `internal/settings/`. Implementation must re-verify;
shapes drift.

---

## 1. Launch gate

The app never shows onboarding unconditionally. On launch it reads
`~/.conduit/conduit.json` (path resolution: `$CONDUIT_HOME` if set, else
`~/.conduit`; confirm against `internal/settings/conduitconfig.go`) and
evaluates:

| Condition | Result |
|---|---|
| Config missing | Onboarding (fresh install) |
| Config present, `onboardingComplete != true` | Onboarding |
| `onboardingComplete == true` but `providers` empty **and** `accounts.accounts` empty | Onboarding (config exists but nothing usable — e.g. user deleted providers) |
| `onboardingComplete == true` and at least one account or provider with a model | Main screen |
| Config present but unparseable | Error state: offer "start fresh" (backup + re-onboard), never silent |

Gate fields (all verified present in conduit.json):

- `onboardingComplete` (bool) — global, not per-project (`internal/tui/model.go:777`)
- `accounts` — `{active: string, accounts: {"<kind>:<email>": {email, kind, display_name, subscription_type, added_at}}}`
- `providers` — map, key format `"<kind>"`, `"<kind>.<name>"`, or `"<kind>.<name>.<model>"`; value = `ActiveProviderSettings`
- `model` (string) — default model name; the main screen needs a usable default, so "has a model" includes this

The TUI's equivalent gate: onboarding panel shows when `!Resumed &&
!merged.OnboardingComplete`; the no-auth modal shows when `AuthErr != nil`
(`internal/tui/model.go:790-800`, `internal/tui/onboardingpanel.go`). The
desktop app mirrors this: gate failure → onboarding; gate passes but OAuth
token is expired/revoked → inline re-auth prompt on the main screen, not
onboarding again.

## 2. Screen flow

```
launch
  └─ gate check (Tauri command get_setup_gate)
       ├─ pass ──────────────► main screen (new chat / recent sessions)
       │                        token expired? → inline re-auth card
       └─ fail ──────────────► onboarding
                                step 1: choose path (A / B / C)
                                step 2: path form
                                step 3: validate + test connection
                                step 4: write config + keychain
                                step 5: set default model, onboardingComplete=true
                                └─► main screen
```

One screen, one decision per step. No preflight wizard steps (the TUI
onboarding deliberately trimmed CC's preflight/API-key/terminal-setup steps —
mirror that restraint; `internal/tui/onboardingpanel.go` header comment).

Back button returns to step 1 without writing anything. Nothing is persisted
until step 4 succeeds.

## 3. Path A — Claude subscription (OAuth)

This is Claude Desktop's actual first screen: sign in, then you're in.

Flow (mirrors `internal/auth/flow.go`):

1. Generate PKCE verifier (`internal/auth/pkce.go`: 32 bytes → 43 base64url chars).
2. Open the browser to the auth URL with `redirect_uri=http://localhost:<port>/callback`
   on an OS-assigned port (`internal/auth/authurl.go:60`).
3. Catch the callback, exchange the code.
4. Fallback if the loopback never fires (headless, firewall): `MANUAL_REDIRECT_URL`
   mode — user pastes the code from the browser (`internal/auth/authurl.go:20-21`).
   The form must support this paste path; it is not an edge case, it is a
   first-class fallback.

Writes (verified shapes):

- Keychain: tokens under service `conduit-credentials` (`internal/secure/storage.go:33`).
  Raw tokens never go into conduit.json.
- `accounts.accounts["claude-ai:<email>"] = {email, kind: "claude-ai", display_name, subscription_type, added_at}`
  — `subscription_type` (e.g. "Claude Max") comes from the profile fetch.
- `accounts.active` = the new account key (first account only; v1 does not
  build account switching).
- `providers` entries: `kind: "claude-subscription"`, per-model entries
  following the existing key format (`claude-subscription.<email-slug>.<model>`).
- `model` = the default tier model.

Model shortlist: the TUI picker uses a curated 4-tier list — default /
most capable / balanced / fastest-cheapest (`accountModelPickerItems`,
`internal/commands/builtin.go:325-340`; real IDs in `internal/catalog/builtin.go`).
Onboarding offers the default tier only; tier switching is a main-screen
concern, not onboarding.

## 4. Path B — Anthropic API key

1. Form: API key (single field, password input).
2. Validate: one minimal authenticated request against the Anthropic API
   (`internal/settings/providervalidate.go` owns validation rules — reuse its
   checks, don't reinvent; `looksLikeProviderSecret` exists precisely to catch
   raw secrets in config).
3. Write: key to keychain (`conduit-credentials` service); provider entry
   `kind: "anthropic-api"` with `credential` as a keychain reference, not the
   raw key; `model` = a current API model ID.

## 5. Path C — OpenAI-compatible endpoint

The "any open model" path: Ollama, LM Studio, vLLM, OpenRouter, or any
`/v1`-compatible server.

Form fields:

| Field | Required | Notes |
|---|---|---|
| Display name | yes | becomes part of the provider key: `openai-compatible.<name>` |
| Base URL | yes | must end at the `/v1` root or be corrected with a visible notice |
| API key | no | many local servers need none; store empty as keychain "none" reference |
| Context window | no | `contextWindow` field on the provider entry |
| Extra body params | no | `extraBody` — JSON merge patch merged into every request (e.g. llama.cpp/LM Studio `chat_template_kwargs`; struct comment at `internal/settings/settings.go:311-314`) |

Local server detection: on form focus, probe `http://localhost:11434/v1`
(Ollama) and `http://localhost:1234/v1` (LM Studio); a live probe offers a
one-click prefill. Probes are GET `{baseURL}/models` with a 2s timeout; a
failed probe is silent (no error toast on the onboarding screen).

Model discovery: `GET {baseURL}/models` → select one or more models. Storage
follows the existing convention (`internal/commands/builtin.go:307-308`):
stored provider key `openai-compatible.<name>`, discovered-model keys
`openai-compatible.<name>.<model>` resolve by stripping the model suffix.
Discovery failure (offline server, auth error) must not block saving the
provider — save with a manual model-name field instead, and say so in the UI.

Validation: same request the TUI uses before trusting a provider
(`internal/api/openaicompat.go` + `internal/settings/providervalidate.go`).
A provider that fails validation is saved but marked, never silently dropped.

## 6. Config write contract

- Load-modify-write `~/.conduit/conduit.json`; preserve every key the desktop
  app does not own (hooks, permissions, projects, roles, plugins, council…).
  Unknown keys survive.
- Atomic write: temp file + rename. On failure keep the old file; the app
  already accumulates `conduit.json.bak*` siblings — mirror that backup habit
  (rotate, don't pile unbounded).
- Set `onboardingComplete: true` only after step 4 succeeds.
- Do not touch `numStartups` (owned by the conduit binary — open question Q2).
- Schema version stays `1`; if a future field needs `2`, the gate's
  unparseable/migration branch handles it.

## 7. Tauri command surface (v1)

All commands live in `src-tauri/src/lib.rs`; the frontend never touches the
filesystem directly.

| Command | Input | Output |
|---|---|---|
| `get_setup_gate` | — | `{configured, hasAccounts, hasProviders, onboardingComplete, displayName?, gateError?}` |
| `probe_local_endpoints` | — | `[{url, kind: "ollama"\|"lmstudio", modelsFound}]` |
| `fetch_models` | `baseUrl, credentialRef?` | `[modelId]` + error discriminant |
| `validate_provider` | `ActiveProviderSettings` | ok/error discriminant (mirrors providervalidate rules) |
| `save_setup` | `{path: A\|B\|C, payload}` | writes config + keychain atomically |
| `open_browser` | `url` | — |
| `reauth_claude` | — | token refresh result (main-screen inline prompt) |

Keychain access from Rust must read/write the same `conduit-credentials`
service entries the Go binary uses — the desktop app and the TUI share one
credential store. Verify the storage backend choice in `internal/secure/`
before implementing (macOS Keychain; Linux/Windows differ).

## 8. Error cases

| Case | Behavior |
|---|---|
| OAuth loopback never fires | Auto-offer manual-paste mode after ~60s; paste field always available |
| OAuth code exchange fails | Show the provider's error verbatim + retry; no silent reload of the auth URL |
| Base URL unreachable | Inline field error; "save anyway" allowed (marked unvalidated) |
| 401/403 on validate | Inline error naming the credential; retry or switch path |
| Empty model list | Manual model-name entry; never a dead end |
| Duplicate provider name | Suffix `-2`, visible notice |
| Keychain denied | Block completion (credentials cannot persist); explain, offer retry |
| Config unparseable at gate | "Start fresh" with backup; never overwrite without backup |
| Partial write failure | Old file intact; surface retry |

## 9. UX constraints

- HeroUI 3 components only (`@heroui/react`; v3, Tailwind 4, no Provider,
  `onPress` not `onClick` — see the heroui MCP server instructions).
- Respect the existing theme toggle (`App.tsx` dark/light via `data-theme`).
- Keyboard-complete: every step reachable and submittable without a mouse.
- No telemetry, no analytics, no device-check module of any kind — the
  umber-finch precedent is explicitly out ("I sure as shit don't want umber
  in my app").
- Copy tone: plain, no emoji in UI strings, errors state cause + fix.

## 10. Out of scope (v1)

- Multi-account switching UI (`accounts.active` is single-select here)
- Role→provider assignment (`roles` key)
- Rack/PostgreSQL session storage, session search
- Plugin, MCP, hooks configuration
- The agent runtime itself (chat, tools, TUI-parity) — later phase

## 11. Open questions

- **Q1** — Config access: v1 assumes the Rust side reads/writes
  `conduit.json` + keychain directly. Alternative: shell out to a conduit
  sidecar binary for every config op. Direct access is smaller and matches
  the current no-agent state; revisit when the agent runtime lands.
- **Q2** — `numStartups`: who increments it for desktop launches? If the
  conduit binary owns it exclusively, desktop launches should not touch it.
- **Q3** — `credential` field semantics: existing entries carry a short
  (~6-char) value. Confirm at implementation whether it is a keychain key
  name or a reference token; the spec assumes reference, never raw secret
  (`looksLikeProviderSecret` enforces the spirit of this).
- **Q4** — OAuth in Tauri: implement the PKCE loopback listener in Rust
  (mirror `internal/auth`) vs. reuse conduit's auth via sidecar. Spec
  describes the behavior, not the implementation choice; decide at build time.

---

### Evidence base

- `~/.conduit/conduit.json` (live, redacted inspection) — accounts/providers/model/gate flags
- `internal/settings/settings.go:300-314` — `ActiveProviderSettings`
- `internal/settings/settingsprovider.go:104-132` — account store shapes
- `internal/settings/conduitconfig.go:73` — accounts in conduit config
- `internal/secure/storage.go:31-33` — `conduit-credentials` keychain service
- `internal/auth/{flow,pkce,authurl,token}.go` — PKCE + loopback + manual paste
- `internal/tui/model.go:770-800`, `internal/tui/onboardingpanel.go` — TUI gate precedent
- `internal/commands/builtin.go:290-340` — provider keys, model-suffix resolution, 4-tier picker
- `internal/settings/providervalidate.go` — validation + secret-looking-credential check
- `internal/api/openaicompat.go` — openai-compatible request path