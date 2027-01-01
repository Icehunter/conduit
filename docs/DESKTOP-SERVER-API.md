# Conduit desktop server API (contract)

The conduit Go binary is the single source of truth for the desktop app: agent
runs, sessions, permissions and settings all live in Go. The desktop UI (and
any other client) talks to it over HTTP + SSE. The Tauri Rust side only
manages the sidecar process lifecycle — it never reimplements agent logic.

Status: contract v1 (2026-12-30). Implements C-O4 "local server spine" v1.

## Launch

```
conduit --serve --port 0 --port-file <path> [--token <token>] [--cwd <dir>]
```

- The `serve` subcommand remains an alias. Tauri uses `--parent-stdin` with a per-launch `CONDUIT_SIDECAR_TOKEN` removed from the Go environment on startup. EOF cancels the server. Rust checks the port-file token and removes the file before returning connection details to the webview.
- Binds `127.0.0.1` only. `--port 0` = OS-assigned.
- On listen, writes `<path>` as JSON: `{"port":N,"token":"..."}` (atomically).
- `--token` (optional): when set, every API call except allowed CORS preflight must carry
  `Authorization: Bearer <token>`; 401 otherwise.
- `--cwd` (optional): default working directory for new sessions.
- Shuts down cleanly on SIGINT/SIGTERM (in-flight agent runs cancel).

## Endpoints

All bodies JSON. Errors: `{"error":{"type":"...","message":"..."}}` with 4xx/5xx.

| Method + path | Purpose | Body → response |
| --- | --- | --- |
| `GET /api/connections` | List shared repository accounts | → array of `{id, provider, server, login, method, clientId}` without credentials |
| `POST /api/connections` | Verify and save a token or remove a local account | `{action:"add", provider, server, token}` or `{action:"remove", id}` |
| `POST /api/connections/oauth/start` | Start a separate repository login | `{provider, server, clientId}` → `{id, authUrl, userCode}` |
| `GET /api/connections/oauth/status?id=…` | Check completion | → null or `{ok, error?}` |
| `POST /api/connections/oauth/cancel` | Stop an active sign-in | `{id}` |
| `GET /api/review?cwd=…` | Project review connection, excluding secrets | → `{connected, provider, repo, connectionId}` |
| `POST /api/review` | Read-only forge access and local connection setup | `{cwd, provider, repo, action, connectionId?, token?, number?}` → `{items, diff, truncated}`. Use `connect` with a saved account ID or optional project token. Include the same account ID on subsequent requests. Other actions are `list`, `diff` with a positive request number, or `disconnect`. Supported providers are `github`, `gitlab` and `gitea`. Only the first page of open requests and first 256 KiB of each diff are returned. |
| `GET /api/onboarding/gate` | Setup status | → `{usable, configured, parseError, onboardingComplete, hasAccounts, hasProviders, hasDefaultModel, displayName}` |
| `GET /api/onboarding/probes` | Local provider discovery | → endpoint results |
| `POST /api/onboarding/models` | Model discovery | `{baseUrl, apiKey?, anthropic?}` → `{models}` |
| `POST /api/onboarding/provider` | Save and activate a provider | `{name, anthropic?, apiKey?, baseUrl?, models?, defaultModel?, contextWindow?, skipValidation?}` |
| `POST /api/onboarding/oauth/start` | Start browser sign-in | `{provider?}` (claude by default, copilot, codex or grok) → `{id, authUrl, manualUrl?, userCode?}` |
| `GET /api/onboarding/oauth/status?id=…` | Poll for completion | → null or result |
| `POST /api/onboarding/oauth/manual` | Submit Claude manual callback | `{id, code}` |
| `POST /api/onboarding/oauth/cancel` | Cancel sign-in | `{id}` |
| `GET /api/models?cwd=…` | Workspace catalog | → `{cwd, models:[{provider, model, label, group, efforts}]}` |
| `GET /api/routing?cwd=…` | Read the grouped registry and role assignments | → `{cwd, models, roles:[{id,label,description,multiple,providers}]}` |
| `POST /api/routing` | Save one user-level role and return the refreshed registry | `{cwd, role, providers:[key]}` with an empty list to clear. Council accepts multiple keys. |
| `GET /api/runs` | Active sessions only | → map from session ID to `{pending}` with approval count |
| `GET /api/context?cwd=…` | Read-only Git status | → `{repository, branch, upstream?, changes:[{path,status}], total}`, up to 100 paths |
| `GET /api/context/diff?cwd=…&path=…` | Review a path in the current Git status | → `{staged,unstaged,untracked?,binary?}`. Both patches are unified diff text. |
| `GET /api/context/files?cwd=…&path=…` | Browse a project folder or preview a file | → `{entries:[{name,directory}],limited}` or `{text}`. Omit path for the project root. |
| `POST /api/lsp/test` | Probe a trusted project with LSP enabled, closing the server after the handshake | `{cwd}` → `{language}` |
| `GET /api/tools?cwd=…` | Inspect tools, MCP servers and installed extensions | → `{tools,servers,skills,agents,plugins}` |
| `POST /api/tools` | Change a project tool or manage a server | `{cwd,action,name,enabled?,type?,command?,args?,url?}` → refreshed catalog with optional `tested:{name,tools}` |
| `POST /api/providers/remove` | Remove one saved provider group from user settings | `{cwd, providers, disconnectAccount?}` with the complete group and linked account ID if applicable |
| `POST /api/suggestions` | Explicit draft completion, no agent tools or transcript | `{cwd,prompt,hindsight?,honcho?}` → `{suggestion}`. At most one memory source, 8192 UTF-8 bytes of draft, 20 seconds overall |
| `GET /api/settings` | Current config as the TUI sees it | → `{accounts, providers, model, onboardingComplete, display_name, active}` |
| `PUT /api/settings` | Partial merge-write of the config | `{...subset}` → 200 with the new full settings |
| `GET /api/sessions?cwd=…` | Sessions for the active cwd | → `[{id, title, updatedAt, cwd, model?, provider?, running?, readOnly?}]` |
| `POST /api/sessions` | New session | `{cwd, provider?, model?}` → 201 `{id}` |
| `DELETE /api/sessions/{id}` | Delete a local session | → 204 or 409 for legacy and rack sources |
| `GET /api/sessions/{id}/messages` | Transcript | → `[{id, role, content, createdAt, toolCalls?}]` |
| `POST /api/sessions/{id}/model` | Switch an idle chat to another registered provider and retain its transcript | `{provider, model}` → 204, or 409 while running |
| `POST /api/sessions/{id}/messages` | Run a prompt asynchronously | `{content,effort?,plan?}` → 202 `{messageId}` |
| `GET /api/sessions/{id}/queue` | Pending follow-ups in order | → `[{id,content,effort,plan?}]` |
| `POST /api/sessions/{id}/queue` | Enqueue or start immediately if idle | `{content,effort?,plan?}` → 202 `{id,content,effort,plan?}` |
| `POST /api/sessions/{id}/queue/{queueID}/cancel` | Remove a pending follow-up | → 204, or 404 after promotion |
| `POST /api/sessions/{id}/stop` | Cancel the turn, clear pending follow-ups and retain history | → 204 |
| `GET /api/sessions/{id}/events` | SSE stream | see events below |
| `POST /api/sessions/{id}/permissions/{requestId}` | Answer a permission request | `{behavior:"allow"\|"deny", reason?}` → 200 |

The composer uses the selected model’s `efforts` array. An omitted value uses
the CLI default. Unsupported values are rejected before writing the prompt.
Assignment keys match the CLI registry. Go translates Council entries to the
terminal picker’s stored format. Changing models does not send anything until
the next turn, which includes the chat history. Setting `plan: true` requests
plan mode for one turn. A queued message retains this flag through promotion.
Omitting the flag preserves the project permission mode.

After Stop, a late `/queue` request returns 409 even if cancellation has
finished. A subsequent explicit `/messages` request starts a fresh run and
reopens the queue. Clients should abort in-flight queue submissions when
stopping. Send `?runId=<active message ID>` on Stop to reject a delayed request with 409 `stale_run`. Add `keep=1` to return the discarded queue for manual restoration. Unversioned Stop still targets the session.

## Desktop runtime endpoints

Paths below use the existing bearer token. Session paths start at `/api/sessions/{id}`.

| Request | Behavior |
| --- | --- |
| `POST /queue/{queueID}/move` | Send action `edit` with content, `up` or `steer`. Plan messages require their own turn. |
| `GET /activity`, `POST /activity/{item}/stop` | Inspect session tasks and stop eligible jobs. |
| `POST /activity/workflows` | Send explicit `consent` and up to four tool-free `prompts`. Trusted sessions also accept a saved `name` with `args`, or `modes` with coordinator, teams and ultracode flags plus `isolation` (empty or worktree) and `effort` (empty, low, normal, high or max). GET activity with `discover=1` lists saved names. Activity includes `teammates` and workflow rows with `cached`, `replayable` or `modelReplay`. Send only `consent:true` and `resume` with a replayable run ID to resume a UI run. Model workflows accept `resumeFromRunId` through the Workflow tool. Replay checks a digest of the parent provider kind, endpoint ID and URL, account, credential alias and server. Runs without this binding are read-only. The digest cannot detect changed credentials behind the same alias or separate subagent routing changes. |
| `GET /schedule`, `POST /schedule`, `POST /schedule/{item}/cancel` | Inspect, create or cancel one in-memory follow-up. Creation takes content, delayMinutes and optional plan and effort. |
| `POST /permissions/{requestId}` | Structured decisions include the supplied runId with behavior and optional answers or reason. |

Outside the session prefix, use `GET /api/diagnostics` for runtime configuration, `POST /api/diagnostics` to save cap and guard, `GET /api/memory/note` for a scoped note and `POST /api/usage/plan` for a selected Claude subscription. Confirmed actions at `POST /api/context/action` take cwd and action with path, expected revision or text where needed. Actions include save, stage, unstage, worktree, terminal and shell.

## Workspace boundaries

Use project-relative paths with forward slashes. The diff handler rechecks Git
status and returns 404 for a missing or stale change. Git output is capped at
2 MiB per command. Untracked previews accept regular files up to 1 MiB. The UI
renders up to 3,000 patch lines. The file browser excludes symlinks, special
files and `.git`, examines up to 2,000 entries per folder and returns 422 for
binary, invalid UTF-8 or oversized text previews (maximum 256 KiB).

Built-in tool rows contain `{name,description,enabled}`. Extensions use
`{name,description}`. Server rows contain
`{name,scope,type,enabled,removable,endpoint,blocked?}`. Listing the catalog
does not start a server.

| Action | Fields and effect |
| --- | --- |
| `tool` | Set `enabled` for a named built-in on subsequent project turns. |
| `add` | Set scope to local (default), user or project. Pass options as string pairs for environment or headers. Use `type: "stdio"` with `command` and optional `args` array, or `http` / `sse` with `url`. |
| `server` | Set `enabled` for an MCP server. Desktop opt-in applies to that server configuration. Project trust and CLI restrictions still apply. |
| `approve`, `deny` | Confirm a pending trusted project definition using name and identity. Enabling is separate. |
| `login` | Start OAuth for the enabled HTTPS server matching name and identity. |
| `local` | Preview a local command. Confirm by repeating it with identity, name and tool type. The result is separate from the transcript. |
| `test` | Connect to an enabled server and return discovered tool names in `tested.tools`. |
| `remove` | Remove a private server definition for this checkout. Other scopes are read-only here. |

## Media

Ordinary message and queue requests accept `media`, an array of objects with `name`, `mediaType` and base64 `data`. The server checks the decoded bytes and computes sizes. PNG, JPEG, GIF, WebP and PDF are supported up to 20 MiB combined. The composer limits all attachments to ten per message. Text and binary attachments are saved in the transcript.

## SSE events

`Content-Type: text/event-stream`; each event is one JSON object with `type`:

| type | payload | emitted when |
| --- | --- | --- |
| `run.progress` | `{progress}` | Latest phase, runId, timing, tool activity, usage, context and retry information. Replayed on reconnect during the run. |
| `queue.updated` | `{queue, messageId?, content?, promoted?}` | A promoted prompt starts a new run. A delivered steer keeps the existing run. |
| `session.updated` | `{id, title?, updatedAt}` | Run ends after queue drain or cancellation. |
| `message.start` | `{messageId, role}` | assistant message begins |
| `message.delta` | `{messageId, text}` | streaming text chunk |
| `message.complete` | `{messageId, content}` | message finalized |
| `usage.updated` | `{usage:{input_tokens,output_tokens,cache_read_input_tokens?,cache_creation_input_tokens?}}` | A provider reports usage for a model call. These are not cumulative session totals. |
| `tool.start` | `{toolCallId, name, input}` | tool invocation begins |
| `tool.complete` | `{toolCallId, name, output?, isError}` | tool invocation ends |
| `permission.request` | `{requestId, toolName, input, description, decision?}` | the permission gate asks |
| `permission.resolved` | `{requestId, behavior}` | answered or timed out |
| `error` | `{message}` | run failed |

Wait for SSE response headers before posting a turn. Pending approvals are sent on subscription. Fetch the transcript after the terminal event to reconcile streamed text and tool calls. A client subscribes to the session it is viewing. The
server fans `LoopEvent` callbacks from `internal/agent` into these shapes; it
does not invent a second event vocabulary.

## Non-goals (v1)

- No auth beyond the bearer token; no TLS (loopback only).
- No file-read tracker endpoint (C-O4 follow-up).
- No multi-user or remote bind.

## Command and history additions

| Route | Behavior |
| --- | --- |
| GET and POST /api/commands | List or preview desktop-safe commands. Project extensions require trust. |
| POST /api/history/search | Search transcript text using cwd and query. |
| POST /api/sessions/{id}/fork, rewind, rename, tag, export | Supply cwd, turns for rewind or value for title and tag. Fork and rewind create local chats. Export returns the private Markdown file path. |
| POST /api/sessions/{id}/btw | Supply cwd and question. Uses completed turns without tools or a transcript append. |
| GET /api/council/history | Project council journal. |
| POST /api/memory/note | Save a scoped note with revision checking. |
| POST /api/diagnostics/preference | Confirm mode, style or project trust changes. |
| POST /api/diagnostics/rule | Bulk body includes tools (distinct built-in names), kind (ask, deny or remove), confirmed true and revision from diagnostics. One write replaces exact user Ask and Deny entries for selected names. A stale revision requires reloading. Single-tool requests remain supported. |
| POST /api/context/action | stage-hunk and unstage-hunk use a one-based hunk number and the reviewed revision. |

Session summaries can include remote, tag, desktopUsage and desktopCalls. Run progress includes a notices count. The count excludes notice contents. Usage totals represent recorded desktop calls only.

## Native workspace commands

The interactive terminal, browser and simulator use Tauri commands scoped to the main webview. They add no HTTP endpoints. The terminal asks the authenticated sidecar for project trust using the canonical directory before spawning a PTY. The existing one-shot command path still requires its own approvals. Browser content is isolated from Conduit commands. Simulator frames travel as binary JPEG responses and never enter the conversation.
