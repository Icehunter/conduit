# Conduit ↔ Claude Code v2.1.126 Reference Map

> **Purpose:** Behavioral reference mapping between the Claude Code TypeScript
> source, the decompiled v2.1.126 binary chunks, and the Go conduit
> implementation. Used for understanding CC behavior, tracking intentional
> divergences, and milestone planning. Conduit maintains wire compatibility
> (OAuth, API headers, plugin format) but is free to diverge in behavior and
> features — divergences are noted in the Notes column.
>
> **Status legend:**
> - ✅ Complete — implemented and tested in conduit
> - 🟡 Partial — exists but missing edge cases or sub-features
> - ❌ Missing — not yet implemented
> - ⬛ Descoped — intentionally excluded
> - 🔲 N/A — not applicable to Go binary (React/Ink UI idioms, etc.)

## Milestone completions (2026-05)

**Intentional Conduit extension (2026-10-07):** optional `definitionOfDone`, `CodingTask`, completion verification/repair, isolated episode recording/export, bounded endpoint pools, independent `review` role and offline evaluation/training. These have no v2.1.126 source counterpart. Disabled mode preserves the existing completion and draft-tool behavior; enabled mode buffers candidate final text and requires explicit staged-edit confirmation before verification. See `docs/verified-local-coding.md` and `STATUS.md` for scope and limitations.

**MCP trace extension (2026-10-08):** preserve optional MCP `structuredContent` and consume local-router version-1 normalized request traces only for enabled coding-content recording. Existing text tool output is unchanged. Strict prompt/model/answer and endpoint provenance checks gate training eligibility; any redaction, including identity-path substitution, excludes export. See `docs/mcp-request-traces.md`.

| Milestone | Status | Key deliverables |
|-----------|--------|-----------------|
| M-A CLAUDE.md loading | ✅ | Directory walk, @include, TypeUser/Project/Local, system block injection |
| M-B Agent/API gaps | ✅ | Exponential backoff (429), HTTP proxy, auto-compact, thinking budget, rate-limit display |
| M-C Missing tools | ✅ | EnterPlanMode, ExitPlanMode, AskUserQuestion, Config, StructuredOutput |
| M-D Missing slash commands | ✅ | /status, /tasks, /agents, /thinkback, /color, /copy, /search, LiveState fix |
| M-E Hook completion | ✅ | HTTP hooks, prompt hooks, agent hooks, async hooks, desktop notifications |
| M-F Session completion | ✅ | Cost persistence, session titles in /resume, /search, file access tracking |
| M-G Config completion | ✅ | env injection, XDG/Windows paths, claudeDir(), settings.ApplyEnv() |
| M-H MCP completion | ✅ | ListResources, ReadResource on stdio+HTTP clients; ListMcpResources/ReadMcpResource tools |
| M-I TUI polish | ✅ | Full GFM: headings, italic, strikethrough, task lists, tables, blockquotes, H-rules |
| M-J Worktree support | ✅ | EnterWorktree, ExitWorktree, git worktree add/remove, sanitizeSlug |
| M-K Rate limit display | ✅ | anthropic-ratelimit-* headers, warning <20%, EventRateLimit, status bar |
| M-L Token counting + fast mode | ✅ | /fast (⚡ badge), /effort (thinking budget), model.ThinkingBudgets map |
| M-N Memory completion | ✅ | ScanMemories, RelevantMemories, /memory list/show/scan, age tracking |
| M-P Bubbletea v2 upgrade | ✅ | charm.land/v2 across bubbletea/bubbles/lipgloss; native Shift+Enter via Kitty keyboard protocol; declarative tea.View; structured key.Code + key.Mod |
| M-Q Custom keybindings | ✅ | `internal/keybindings/` — parser, resolver, JSON loader, defaults. TUI hookup: `activeContexts()`, `dispatchKeybindingAction()`, `command:*` slash dispatch, chat/select/confirm action IDs. |
| M-R Image paste | ✅ | ctrl+v reads clipboard via osascript (macOS PNG/TIFF) or xclip/wl-paste (Linux). Multiple images accumulate, badge shows count. tea.PasteMsg for large text pastes. |
| M-S Bubbletea v2 polish | ✅ | Sticky-bottom scroll, overlay viewport shrink, system msg wrap, innerW lipgloss-v2 fix, ctrl+c signal handling, handleKey/handleKeyBuiltins split (prevents KB recursion), /keybindings live resolver output |
| M-T Crush-inspired TUI polish | ✅ | `internal/tui/workinganim/` gradient scramble work indicator replaces the plain footer Thinking spinner; ultraviolet compositor layers floating, size-clamped panels/pickers/modals without viewport shrink; assistant info rows show model/duration/cost; live and resumed tool rows stay one-line with tool-specific verbs and summaries while preserving error details |

**Test count:** 507 passing, race clean (2026-05-02)

---

## Wire sync notes

### 2.1.137 → 2.1.138 (2026-05-10)

| Item | Action |
|------|--------|
| `Version` | Bumped to `2.1.138` in `cmd/conduit/main.go` |
| No other changes | All other wire constants unchanged (`sdk_package_version`, `anthropic-version`, `oauth_client_id`, `token_url`, `oauth_beta_header`, `beta_registry` remain identical) |

---

### 2.1.133 → 2.1.137 (2026-05-09)

| Item | Action |
|------|--------|
| `Version` | Bumped to `2.1.137` in `cmd/conduit/main.go` |
| `SDKPackageVersion` | Bumped to `0.93.0` in `internal/api/client.go` |
| `oidc-federation-2026-04-01` | Added to `betaHeaders` in `internal/app/auth.go`; appeared in upstream beta registry |
| `web_search` tool | Detected upstream; conduit does not implement (no search endpoint exposed to external OAuth clients) |
| `mcp`, `mcp__` | Detected as upstream tool names; conduit MCP tool is `ListMcpResources`/`ReadMcpResourceTool` (already ✅) — the bare `mcp`/`mcp__` names are pass-through aliases in upstream CC, not separate tools |
| `ReadMcpResourceTool` | Already implemented in `internal/tools/mcpresourcetool/` (M-H) |
| Beta extractor divergence | Upstream 2.1.137 beta registry only shows 2 betas via extractor pattern matching; conduit sends 11. Extra betas are still valid API features — downgraded to DIVERGED in verify.mjs (not a blocking incompatibility). Verify via mitmproxy capture if needed. |
| New headers (v137) | `anthropic-admin-api-key`, `anthropic-api-key`, `anthropic-client-platform`, `anthropic-marketplace`, `anthropic-plugins`, `anthropic-workspace-id`, `x-anthropic-additional-protection` added to KNOWN_HEADERS in extract.mjs. CCR-only: `x-claude-remote-container-id`, `x-claude-remote-session-id` (bridge infra, conduit descoped). |

---

## 1. Auth & OAuth

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| OAuth 2.0 + PKCE flow | `utils/auth.ts` (2002 LOC) | `1220.js`, `0533.js` | `internal/auth/flow.go`, `pkce.go`, `authurl.go` | ✅ | |
| Token exchange (code → token) | `services/oauth/` | `1220.js` | `internal/auth/token.go` | ✅ | |
| Token refresh | `utils/auth.ts` | `1220.js` | `internal/auth/persist.go` `EnsureFresh` | ✅ | |
| Token persistence (keychain) | `utils/auth.ts` | `1220.js` | `internal/secure/`, `internal/auth/persist.go` | ✅ | Uses file-based + go-keyring |
| OAuth callback HTTP listener | `services/oauth/auth-code-listener.ts` | `0533.js` | `internal/auth/listener.go` | ✅ | |
| Browser launch for login | `utils/auth.ts` | `0533.js` | `internal/auth/browser.go` | ✅ | |
| Auth file descriptor tokens | `utils/authFileDescriptor.ts` | — | ❌ | ⬛ | CCR container only (FD pipe across tmux boundaries) |
| Portable auth | `utils/authPortable.ts` | — | ❌ | ⬛ | macOS Keychain removal utility; not needed |
| Profile fetch (name, email) | `utils/auth.ts` | `1220.js` | `internal/profile/profile.go` | ✅ | |
| Multi-account support | `utils/auth.ts` | — | `internal/auth/accounts.go` | ✅ | `~/.conduit/conduit.json` `accounts` metadata + per-email keychain keys; imports legacy `~/.claude/accounts.json`; `/login` registers account; `/login --switch <email>` activates; `/logout` removes active; `loadAuth` uses active email; backwards-compatible with legacy single-account key |
| Token revocation | `utils/auth.ts` | — | `internal/auth/persist.go` Delete | ✅ | Local keychain clear; Anthropic OAuth has no public RFC 7009 endpoint — server-side revoke is through the console |
| JWT utils (bridge auth) | `bridge/jwtUtils.ts` | — | ❌ | ⬛ | Bridge-only |
| Trusted device auth | `bridge/trustedDevice.ts` | — | ❌ | ⬛ | Bridge-only |
| Work secret | `bridge/workSecret.ts` | — | ❌ | ⬛ | Bridge-only |
| AWS auth status | `components/AwsAuthStatusBox.tsx` | — | ❌ | ⬛ | AWS-specific |
| mTLS certificate handling | `utils/mtls.ts` | — | ❌ | ⬛ | Enterprise-only |
| CA certificate management | `utils/caCerts.ts`, `caCertsConfig.ts` | — | ❌ | ⬛ | Enterprise-only |

---

## 2. API Client & SSE Streaming

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| HTTP POST /v1/messages | `utils/api.ts` | `0158.js`, `4500.js` | `internal/api/client.go` | ✅ | |
| Streaming SSE parsing | `services/api/` | `0137.js`, `0156.js` | `internal/sse/parser.go`, `internal/api/stream.go` | ✅ | |
| Required headers (User-Agent, x-app, beta) | `utils/api.ts` | `4500.js` | `internal/api/client.go` | ✅ | Exact headers matched |
| Cache-control on system blocks | `services/api/` | `2831.js` | `internal/api/client.go` | ✅ | ephemeral + scope=global |
| 401 refresh + retry | `utils/api.ts` | `4500.js` | `internal/api/client.go` | ✅ | |
| 429 retry-after handling | `utils/api.ts` | `4500.js` | `internal/api/retry.go` | ✅ | Exp backoff: base 1s, 2×, max 32s, jitter, 5 retries |
| Request timeout (600s) | `utils/api.ts` | `4500.js` | `internal/api/client.go` | ✅ | X-Stainless-Timeout: 600 |
| Stainless headers | `utils/api.ts` | `4500.js` | `internal/api/client.go` | ✅ | |
| HTTP proxy support | `utils/proxy.ts` | — | `internal/api/retry.go` | ✅ | HTTPS_PROXY/HTTP_PROXY via NewClientWithProxy |
| VCR request recording/playback | `services/vcr.ts` | — | ❌ | ⬛ | Debug/testing only |
| API pre-connect optimization | `utils/apiPreconnect.ts` | — | `cmd/conduit/main.go` | ✅ | Background HEAD to api.anthropic.com during startup |
| Rate limit quota tracking | `services/claudeAiLimits.ts` | — | `internal/ratelimit/ratelimit.go` | ✅ | Parse anthropic-ratelimit-* headers, <20% warning in status bar |
| Rate limit messages | `services/rateLimitMessages.ts` | — | `internal/ratelimit/ratelimit.go` | ✅ | WarningMessage() in status bar |
| Claude plan usage footer | `statusLine` user command + oauth usage endpoint | — | `internal/planusage/`, `/toggle-usage` | ✅ | conduit-only native footer: 5h/7d usage windows, reset times, cached 60s fetch loop; API 429 reset metadata is reflected immediately in the current-session row |
| Token estimation | `services/tokenEstimation.ts` | — | `internal/tokens/tokens.go` | ✅ | cl100k_base via tiktoken-go; falls back to chars/4 if encoder init fails |
| Cost tracking | `cost-tracker.ts` (323 LOC) | — | `internal/session/extras.go` | ✅ | AppendCost per turn, LoadCost on resume |

---

## 3. Agent Loop & Query Engine

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Main agentic loop (query → tool → response) | `QueryEngine.ts` (1295 LOC), `query.ts` (1729 LOC) | `3585.js`, `3918.js`, `4091.js` | `internal/agent/loop.go` | ✅ | |
| Multi-turn tool dispatch | `QueryEngine.ts` | `3585.js` | `internal/agent/loop.go` `executeTools` | ✅ | |
| Parallel tool execution (bounded pool) | `coordinator/coordinatorMode.ts` | — | `internal/agent/loop.go` | ✅ | maxConcurrentTools=4 |
| System prompt assembly | `constants/prompts.ts` | `2831.js` | `internal/agent/systemprompt.go` | 🔶 | Content complete (tool-usage policy, search, skills, error-recovery, blast-radius sections added) but not byte-identical to TS — conduit-authored to avoid IP reproduction. |
| Billing header injection | — | `2831.js` | `internal/agent/systemprompt.go` | ✅ | |
| Sub-agent spawning | `tools/AgentTool/` | — | `internal/agent/loop.go` `RunSubAgent` | ✅ | |
| Max turns limit | `query.ts` | — | `internal/agent/loop.go` | ✅ | |
| Context compaction (auto) | `services/compact/autoCompact.ts` | — | `internal/agent/loop.go` | ✅ | Fires near model/provider context limit using input + cache read/write prompt tokens |
| Micro-compaction | `services/compact/microCompact.ts` | — | `internal/microcompact/microcompact.go` | ✅ | Time-based path: when last assistant >60min old, replace older tool_results with `[Old tool result content cleared]`, keep last 5. Cache-editing path is Anthropic-internal. |
| Session memory compaction | `services/compact/sessionMemoryCompact.ts` | — | ❌ | ⬛ | GrowthBook-gated (`tengu_sm_compact`+`tengu_session_memory`); see FEATURE_FLAGS.md |
| Token budget tracking | `query/tokenBudget.ts` | — | `internal/tui/model.go` (tallyTokens/syncLive), `internal/tui/livestate.go`, `internal/agent/loop.go` | ✅ | Shows context-window usage separately from billing totals; provider `contextWindow` overrides model-name fallback; auto-compact counts input + cache read/write prompt tokens against the model context window |
| Extended thinking / effort modes | `utils/effort.ts` | — | `internal/model/model.go`, `internal/agent/loop.go` | ✅ | ThinkingBudgets map; /effort low\|medium\|high\|max; CLAUDE_THINKING_BUDGET env |
| Interleaved thinking | `constants/betas.ts` | — | `internal/agent/systemprompt.go` | ✅ | Beta header included |
| Stop hooks (clean shutdown) | `query/stopHooks.ts` | — | `internal/hooks/hooks.go` `RunStop` | ✅ | |
| Query profiler | `utils/queryProfiler.ts` | — | ❌ | ⬛ | Debug only |
| Conversation recovery on error | `utils/conversationRecovery.ts` | — | `internal/agent/loop.go` + `internal/session/session.go` | ✅ | drainStream returns partial blocks; EventPartial persists to JSONL; LoadMessages applies FilterUnresolvedToolUses on /resume |

---

## 4. Tools

### 4a. Core Tool Framework

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Tool interface & registry | `Tool.ts` (792 LOC), `tools.ts` (389 LOC) | — | `internal/tool/tool.go` | ✅ | |
| Permission gate per tool | `hooks/toolPermission/` | — | `internal/permissions/permissions.go` | ✅ | |
| Tool result envelope | `Tool.ts` | — | `internal/tool/tool.go` `Result` | ✅ | |
| ReadOnly + ConcurrencySafe flags | `Tool.ts` | — | `internal/tool/tool.go` | ✅ | |
| Tool schema (JSON Schema) | `Tool.ts` | — | `internal/tool/*.go` | ✅ | |
| Tool search / deferred loading | `tools/ToolSearchTool/` | — | `internal/tools/toolsearchtool/` | ✅ | |
| Synthetic output tool | `tools/SyntheticOutputTool/` | — | `internal/tools/syntheticoutputtool/` | ✅ | |

### 4b. Individual Tools

| Tool | TS Source | Decoded Chunk | Go (conduit) | Status | Notes |
|------|-----------|--------------|--------------|--------|-------|
| AgentTool (Task) | `tools/AgentTool/` | — | `internal/tools/agenttool/` | ✅ | Wire name "Task" |
| AskUserQuestion | `tools/AskUserQuestionTool/` | — | `internal/tools/askusertool/` | ✅ | Blocks on TUI permissionAskMsg |
| BashTool | `tools/BashTool/` (18 files) | — | `internal/tools/bashtool/` | ✅ | RTK filtering wired. **Divergence**: on Windows, BashTool is NOT registered; instead `internal/tools/winshelltool/` (Shell/PowerShell) is registered under the name "Shell". |
| BriefTool | `tools/BriefTool/` | — | ❌ | ⬛ | KAIROS-gated (GrowthBook build flag) |
| ConfigTool | `tools/ConfigTool/` | — | `internal/tools/configtool/` | ✅ | get/set model, modes, allow/deny, env |
| EnterPlanMode | `tools/EnterPlanModeTool/` | — | `internal/tools/planmodetool/` | ✅ | AskEnter callback, sets plan mode |
| EnterWorktree | `tools/EnterWorktreeTool/` | — | `internal/tools/worktreetool/` | ✅ | git worktree add, switches cwd |
| ExitPlanMode | `tools/ExitPlanModeTool/` | — | `internal/tools/planmodetool/` | ✅ | **Divergence**: AskApprove returns `PlanApprovalDecision` (struct) instead of bool; user can choose auto/accept-edits/default mode; rejection can include textual feedback returned to model. Plan is shown in a scrollable inset take-over modal (not CC's sticky-footer inline widget). "Chat about this" option collapses CC's inline feedback input — user types in the main chat input after dismissing. Council chat path now also opens the plan-approval picker (CC has no equivalent; council is conduit-original). |
| ExitWorktree | `tools/ExitWorktreeTool/` | — | `internal/tools/worktreetool/` | ✅ | keep/remove action, branch cleanup |
| FileEditTool | `tools/FileEditTool/` | — | `internal/tools/fileedittool/` | ✅ | |
| FileReadTool | `tools/FileReadTool/` | — | `internal/tools/filereadtool/` | ✅ | |
| FileWriteTool | `tools/FileWriteTool/` | — | `internal/tools/filewritetool/` | ✅ | |
| GlobTool | `tools/GlobTool/` | — | `internal/tools/globtool/` | ✅ | |
| GrepTool | `tools/GrepTool/` | — | `internal/tools/greptool/` | ✅ | rg backend |
| ListMcpResources | `tools/ListMcpResourcesTool/` | — | `internal/tools/mcpresourcetool/` | ✅ | Lists from all connected servers |
| LocalImplement | — | — | `internal/tools/localimplementtool/` | ✅ | conduit-only wrapper; exposes configured MCP `local_implement` as a bounded implementation offload tool |
| LSPTool | `tools/LSPTool/` | — | `internal/tools/lsp/`, `internal/lsp/` | ✅ | Canonical ops (goToDefinition, findReferences, hover, documentSymbol, workspaceSymbol, goToImplementation, prepareCallHierarchy, incomingCalls, outgoingCalls); `filePath` + 1-based `line`/`character` (subtracted internally); structured `{operation,result,filePath,resultCount,fileCount}` result; `output_schema` declared client-side only (CC never serialises tool output schemas into the request `tools` array — a strict Anthropic-wire server 400s on `tools.<i>.custom.output_schema`); Deferrable; gated on a server having connected (`Manager.HasEverConnected`), warmed up at session start; JSON-RPC/stdio; auto-detects gopls/typescript-language-server/pylsp/rust-analyzer |
| McpAuthTool | `tools/McpAuthTool/` | — | `internal/tools/mcpauthtool/` + `internal/commands/mcp.go` | ✅ | Per-server pseudo-tool registered for needs-auth servers (mcp__<name>__authenticate) + manual /mcp auth <name> |
| MCPTool | `tools/MCPTool/` | — | `internal/tools/mcptool/` | ✅ | MCP tool proxy |
| NotebookEditTool | `tools/NotebookEditTool/` | — | `internal/tools/notebookedittool/` | ✅ | |
| PowerShellTool | `tools/PowerShellTool/` | — | `internal/tools/winshelltool/` | ✅ | Windows-only; registered as "Shell" (not "PowerShell" as in CC). Registered instead of BashTool on Windows. |
| EnterAutoMode | — (conduit extension) | — | `internal/tools/automodetool/` | ✅ | No CC counterpart. Lets model request auto (bypassPermissions) mode with user consent via permission prompt. |
| ExitAutoMode | — (conduit extension) | — | `internal/tools/automodetool/` | ✅ | No CC counterpart. Lets model return to default mode without prompting. |
| ReadMcpResource | `tools/ReadMcpResourceTool/` | — | `internal/tools/mcpresourcetool/` | ✅ | Reads one resource by URI |
| RemoteTriggerTool | `tools/RemoteTriggerTool/` | — | ❌ | ⬛ | Remote-only (M10) |
| REPLTool | `tools/REPLTool/` | — | `internal/tools/repltool/` | 🟡 | Functional but no tool-level tests |
| ScheduleCronTool | `tools/ScheduleCronTool/` | — | ❌ | ⬛ | KAIROS-gated (isKairosCronEnabled) |
| SendMessageTool | `tools/SendMessageTool/` | — | ❌ | ⬛ | Team messaging (descoped) |
| SkillTool | `tools/SkillTool/` | — | `internal/tools/skilltool/` | ✅ | |
| SleepTool | `tools/SleepTool/` | — | `internal/tools/sleeptool/` | ✅ | |
| SyntheticOutputTool | `tools/SyntheticOutputTool/` | — | `internal/tools/syntheticoutputtool/` | ✅ | In-band coordinator signaling |
| TaskCreateTool | `tools/TaskCreateTool/` | — | `internal/tools/tasktool/` | ✅ | |
| TaskGetTool | `tools/TaskGetTool/` | — | `internal/tools/tasktool/` | ✅ | |
| TaskListTool | `tools/TaskListTool/` | — | `internal/tools/tasktool/` | ✅ | |
| TaskOutputTool | `tools/TaskOutputTool/` | — | `internal/tools/tasktool/` | ✅ | |
| TaskStopTool | `tools/TaskStopTool/` | — | `internal/tools/tasktool/` | ✅ | |
| TaskUpdateTool | `tools/TaskUpdateTool/` | — | `internal/tools/tasktool/` | ✅ | |
| TeamCreateTool | `tools/TeamCreateTool/` | — | ❌ | ⬛ | Requires teammate mailbox; descoped |
| TeamDeleteTool | `tools/TeamDeleteTool/` | — | ❌ | ⬛ | Same |
| TodoWriteTool | `tools/TodoWriteTool/` | — | `internal/tools/todowritetool/` | ✅ | |
| ToolSearchTool | `tools/ToolSearchTool/` | — | `internal/tools/toolsearchtool/` | ✅ | |
| WebFetchTool | `tools/WebFetchTool/` | — | `internal/tools/webfetchtool/` | ✅ | HTML→markdown |
| WebSearchTool | `tools/WebSearchTool/` | — | `internal/tools/websearchtool/` | ✅ | |

---

## 5. Permissions & Hooks

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Permission modes (default/acceptEdits/plan/bypass) | `utils/permissions/` | — | `internal/permissions/permissions.go` | ✅ | |
| Allow/deny/ask rule matching | `utils/permissions/` | — | `internal/permissions/permissions.go` | ✅ | Glob + exact match |
| Session-scoped allow | `utils/permissions/` | — | `internal/permissions/permissions.go` | ✅ | |
| Shift+Tab mode cycling | `keybindings/defaultBindings.ts` | — | `internal/tui/model.go` | ✅ | |
| Classifier approvals | `utils/classifierApprovals.ts` | — | ❌ | ⬛ | ML model required; Anthropic-internal inference endpoint |
| PreToolUse hooks | `utils/hooks/` | — | `internal/hooks/hooks.go` | ✅ | |
| PostToolUse hooks | `utils/hooks/` | — | `internal/hooks/hooks.go` | ✅ | |
| SessionStart hooks | `utils/hooks/` | — | `internal/hooks/hooks.go` | ✅ | |
| Stop hooks | `utils/hooks/` | — | `internal/hooks/hooks.go` | ✅ | |
| Hook approve directive | `utils/hooks/` | — | `internal/hooks/hooks.go` | ✅ | Bypasses AskPermission; sticky across all matchers (block still short-circuits) |
| Hook block directive | `utils/hooks/` | — | `internal/hooks/hooks.go` | ✅ | |
| HTTP hooks | `utils/hooks/execHttpHook.ts` | — | `internal/hooks/http.go` | ✅ | POST JSON, parse decision |
| Prompt hooks | `utils/hooks/execPromptHook.ts` | — | `internal/hooks/llm.go` | ✅ | Sub-agent prompt, inject result |
| Agent hooks | `utils/hooks/execAgentHook.ts` | — | `internal/hooks/llm.go` | ✅ | Spawns full agent loop |
| Async hook registry | `utils/hooks/AsyncHookRegistry.ts` | — | `internal/hooks/hooks.go` | ✅ | Non-blocking goroutine for async=true |
| Notification hooks | `hooks/notifs/` (16 files) | — | `internal/hooks/notify.go` | ✅ | macOS osascript / Linux notify-send |
| Bridge permission callbacks | `bridge/bridgePermissionCallbacks.ts` | — | ❌ | ⬛ | Bridge-only |
| Interactive permission prompt (TUI) | `screens/REPL.tsx` | — | `internal/tui/model.go` | ✅ | |

---

## 6. TUI & Rendering

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Main REPL screen | `screens/REPL.tsx` (5005 LOC) | `0219.js`+ | `internal/tui/model.go`, `internal/tui/update.go`, `internal/tui/keyhandler.go`, `internal/tui/layoutview.go` | ✅ | Bubble Tea vs React/Ink |
| Message display (streaming) | `components/Messages.tsx` | — | `internal/tui/render.go` | ✅ | |
| Markdown rendering | `components/Markdown.tsx` | — | `internal/tui/render.go` | ✅ | Full GFM: tables, headings, task lists, strikethrough, blockquotes, italic |
| Syntax highlighting | `components/HighlightedCode.tsx` | — | `internal/tui/syntaxhighlight.go` | ✅ | hand-rolled syntax highlighting (no Chroma dependency); functionally equivalent to Prism.js |
| Spinner / thinking indicator | `components/Spinner.tsx` | — | `internal/tui/model.go` | ✅ | |
| Status bar | `components/StatusLine.tsx` | — | `internal/tui/layoutview.go`, `internal/tui/usagefooter.go` | ✅ | |
| Permission mode badge | `components/StatusLine.tsx` | — | `internal/tui/model.go` | ✅ | |
| Input box (textarea) | `components/PromptInput/` | — | `internal/tui/model.go` | ✅ | |
| Input history (up/down) | `screens/REPL.tsx` | — | `internal/tui/keyhandler.go` | ✅ | |
| Slash command picker | `screens/REPL.tsx` | — | `internal/tui/attachmentspicker.go` | ✅ | |
| Tab completion | `screens/REPL.tsx` | — | `internal/tui/keyhandler.go`, `internal/tui/attachmentspicker.go` | ✅ | |
| Session resume picker | `screens/ResumeConversation.tsx` | — | `internal/tui/model.go` | ✅ | |
| MCP panel | — | — | `internal/tui/model.go` (panel) | ✅ | conduit-only |
| Plugin panel (full) | `commands/plugin/` | — | `internal/tui/pluginpanel.go`, `internal/tui/pluginpaneldata.go`, `internal/tui/pluginpanelkeys.go`, `internal/tui/pluginpanelrender.go` | ✅ | conduit-only |
| Login flow UI | `components/ConsoleOAuthFlow.tsx` | — | `internal/tui/login.go` | ✅ | Browser-launch OAuth flow with URL fallback and code-paste option; no CSS animations (N/A in terminal) |
| Cost display | `components/Stats.tsx` | — | `internal/tui/summaries.go`, `internal/tui/model.go` (tallyTokens/syncLive) + `/cost` | ✅ | Status bar (cumulative $X.XX) + /cost shows input/output tokens, total cost, per-turn breakdown |
| Context visualization | `components/ContextVisualization.tsx` | — | `/context` command | ✅ | Bar chart of tokens: system/history/tools/remaining |
| Virtual message list / scroll | `components/VirtualMessageList.tsx` | — | `internal/tui/model.go` (viewport) | ✅ | Bubble Tea viewport with sticky-bottom; no DOM virtualization needed for terminal rendering |
| Code copy (Ctrl+Y) | `screens/REPL.tsx` | — | `internal/tui/keyhandler.go` | ✅ | |
| Ctrl+C interrupt | `screens/REPL.tsx` | — | `internal/tui/keyhandler.go`, `internal/tui/update.go` | ✅ | |
| Flash messages | — | — | `internal/tui/model.go` | ✅ | conduit-only |
| Doctor screen | `screens/Doctor.tsx` | — | `/doctor` → doctor-panel overlay | ✅ | Full-screen checklist panel with ✅/❌ icons, binary path, OS/arch; q/Esc closes |
| Stats screen | `components/Stats.tsx` | — | `internal/tui/settingspanel.go`, `internal/tui/settingsstats.go`, `internal/sessionstats/` | ✅ | /stats opens Settings panel → Stats tab; Overview + Models + asciigraph chart |
| Log selector | `components/LogSelector.tsx` | — | `internal/tui/model.go` (resumePrompt) | ✅ | Session picker with live fuzzy filter, j/k navigation, Esc-to-clear, count badge, message count, preview panel showing age+count+title of selected session. Tag tabs descoped (no tag-based grouping in CC external build). |
| Global search dialog | `components/GlobalSearchDialog.tsx` | — | `/search` command → search-panel overlay | ✅ | Navigable search results panel; j/k navigation; Enter loads matching session; grouped by session title+age; ripgrep code-search panel descoped |
| Model picker dialog | `components/ModelPicker.tsx` | — | `internal/tui/model.go` (pickerState) | ✅ | /model with no args opens picker; ↑/↓/jk Enter; current marked ● |
| Theme picker | `components/ThemePicker.tsx` | — | `internal/tui/model.go` (pickerState) | ✅ | /theme with no args opens picker; lists built-ins + user themes |
| Output style picker | `components/OutputStylePicker.tsx` | — | `internal/tui/model.go` (pickerState) | ✅ | /output-style with no args opens picker |
| Feedback dialog | `components/Feedback.tsx` | — | ❌ | ⬛ | Anthropic-internal |
| Onboarding flow | `components/Onboarding.tsx` | — | `internal/tui/model.go` (onboardingState) | ✅ | First-run welcome overlay shows once: auth status, key commands, Enter to dismiss; persisted via settings.onboardingComplete |
| Coordinator agent status | `components/CoordinatorAgentStatus.tsx` | — | `internal/tui/coordinatorfooter.go` | ✅ | Footer panel below input shows in-progress tasks + elapsed time; 1s tick refreshes only while active |
| Vim mode | `vim/` (5 files, 1513 LOC) | — | ❌ | ⬛ | Large effort (1513 LOC); niche use case; deferred |
| Custom keybindings | `keybindings/` (14 files) | — | `internal/keybindings/` | ✅ | Full MVP: parser, resolver, JSON loader, defaults, TUI hookup. `command:*` actions execute slash commands; chat/select/confirm actions wired. Single-keystroke only; chords deferred. |
| Image paste | `utils/imagePaste.ts` | — | `internal/attach/clipboard.go` + resize | ✅ | Image paste ✅; PDF paste ✅ via `internal/attach/pdf.go` (clipboard PDF type + Finder file URI fallback) |
| Drag-drop attachments | `utils/attachments.ts` | — | ✅ | ✅ | file:// URIs + shell-escaped paths → @mention / pendingImages / pendingPDFs |
| Ink rendering engine | `ink/` (96 files, 13306 LOC) | — | Bubble Tea | 🔲 | Different framework |

---

## 7. Slash Commands

| Command | TS Source | Go (conduit) | Status | Notes |
|---------|-----------|--------------|--------|-------|
| /help | `commands/help/` | `internal/commands/builtin.go` | ✅ | |
| /clear | `commands/clear/` | `internal/commands/builtin.go` | ✅ | |
| /exit | `commands/exit/` | `internal/commands/misc.go` | ✅ | |
| /model | `commands/model/` | `internal/commands/builtin.go` | ✅ | grouped provider picker; emits provider-switch for Claude subscription and MCP providers; persists conduit `activeProvider` and mirrors to `providers` + `roles.default`; Ctrl+M assigns Default/Main/Background/Planning/Implement roles |
| /compact | `commands/compact/` | `internal/commands/builtin.go` | ✅ | |
| /permissions | `commands/permissions/` | `internal/commands/builtin.go` | ✅ | |
| /hooks | `commands/hooks/` | `internal/commands/builtin.go` | ✅ | |
| /login | `commands/login/` | `internal/commands/misc.go` | ✅ | |
| /logout | `commands/logout/` | `internal/commands/session.go` | ✅ | |
| /resume | `commands/resume/` | `internal/commands/session.go` | ✅ | |
| /rewind | `commands/rewind/` | `internal/commands/session.go` | ✅ | |
| /cost | `commands/cost/` | `internal/commands/session.go` | ✅ | |
| /export | `commands/export/` | `internal/commands/session.go` | ✅ | |
| /add-dir | `commands/add-dir/` | `internal/commands/misc.go` | ✅ | |
| /privacy-settings | `commands/privacy-settings/` | `internal/commands/misc.go` | ✅ | |
| /mcp | `commands/mcp/` | `internal/commands/mcp.go` | ✅ | |
| /plugin | `commands/plugin/` (17 files) | `internal/commands/plugins.go` | ✅ | |
| /reload-plugins | `commands/reload-plugins/` | `internal/commands/plugins.go` | ✅ | |
| /skills | `commands/skills/` | `internal/commands/skills.go` | ✅ | |
| /output-style | `commands/output-style/` | `internal/commands/outputstyle.go` | ✅ | |
| /rtk gain | — | `internal/commands/rtk.go` | ✅ | conduit-only |
| /buddy | — | `internal/commands/buddy.go` | ✅ | conduit-only |
| /keybindings | `commands/keybindings/` | `internal/commands/session.go` | ✅ | Live resolver bindings grouped by context; fixed bindings listed; edit `~/.conduit/keybindings.json`; legacy Claude keybindings are fallback only |
| /plan | `commands/plan/` | `internal/commands/misc.go` | ✅ | Sets plan mode; EnterPlanMode tool wired |
| /memory | `commands/memory/` | `internal/commands/session.go` | ✅ | list\|show\|scan subcommands; memdir.ScanMemories |
| /config | `commands/config/` | `internal/commands/session.go` | ✅ | list / get <key> / set <key> <value> / validate; writes `~/.conduit/conduit.json` |
| /context | `commands/context/` | `internal/commands/session.go` | ✅ | Bar chart + token breakdown + remaining |
| /diff | `commands/diff/` | `internal/commands/session.go` | ✅ | git diff of files edited this session |
| /doctor | `commands/doctor/` | `internal/commands/session.go` | ✅ | auth, MCP, settings health check |
| /effort | `commands/effort/` | `internal/commands/session.go` | ✅ | low\|medium\|high\|max thinking budget |
| /fast | `commands/fast/` | `internal/commands/session.go` | ✅ | Toggles model; ⚡ in status bar |
| /feedback | `commands/feedback/` | ❌ | ⬛ | Anthropic-internal |
| /files | `commands/files/` | `internal/commands/session.go` | ✅ | Files read/written this session |
| /ide | `commands/ide/` | ❌ | ⬛ | Bridge-only |
| /review | `commands/review/` | `internal/commands/session.go` | ✅ | /compact + summary |
| /session | `commands/session/` | `internal/commands/session.go` | ✅ | ID, path, message count, duration |
| /stats | `commands/stats/` | `internal/commands/session.go` + settings panel | ✅ | Opens Stats panel (Overview + Models tabs) |
| /status | `commands/status/` | `internal/commands/session.go` | ✅ | Model, mode, session ID, cost, context% |
| /tag | `commands/tag/` | `internal/commands/session.go` | ✅ | Tag/clear current session; tag shown in /session and /resume picker |
| /tasks | `commands/tasks/` | `internal/commands/session.go` | ✅ | Lists active TaskTool tasks |
| /theme | `commands/theme/` | `internal/commands/misc.go` + `internal/theme/` | ✅ | Switch palette: dark/light/dark-accessible/light-accessible; hot-swap via OnChange listeners; persisted to `~/.conduit/conduit.json` |
| /usage | `commands/usage/` | `internal/commands/session.go` | ✅ | Token/cost breakdown by turn |
| /vim | `commands/vim/` | ❌ | ⬛ | Descoped with vim mode (1513 LOC; deferred) |
| /branch | `commands/branch/` | ❌ | 🚫 REMOVED | Conversation branching deferred; command not registered |
| /voice | `commands/voice/` | ❌ | ⬛ | Requires cgo audio |
| /rename | `commands/rename/` | `internal/commands/session.go` | ✅ | Renames current session |
| /sandbox-toggle | `commands/sandbox-toggle/` | ❌ | ⬛ | Anthropic-internal |
| /install-github-app | `commands/install-github-app/` | ❌ | ⬛ | Anthropic-internal |
| /install-slack-app | `commands/install-slack-app/` | ❌ | ⬛ | Anthropic-internal |
| /bridge | `commands/bridge/` | ❌ | ⬛ | Bridge-only |
| /remote-env | `commands/remote-env/` | ❌ | ⬛ | Remote-only |
| /remote-setup | `commands/remote-setup/` | ❌ | ⬛ | Remote-only |
| /agents | `commands/agents/` | `internal/commands/session.go` | ✅ | Lists active sub-agents |
| /stickers | `commands/stickers/` | ❌ | ⬛ | Cosmetic |
| /thinkback | `commands/thinkback/` | `internal/commands/session.go` | ✅ | Shows last thinking blocks |
| /thinkback-play | `commands/thinkback-play/` | ❌ | ⬛ | Cosmetic animation replay; terminal rendering doesn't support smooth animation |
| /upgrade | `commands/upgrade/` | ❌ | ⬛ | Auto-update |
| /color | `commands/color/` | `internal/commands/session.go` | ✅ | Toggle ANSI color output |
| /copy | `commands/copy/` | `internal/commands/session.go` | ✅ | Copies last response to clipboard |
| /search | — | `internal/commands/session.go` | ✅ | conduit-only; scans JSONL transcripts |
| /pr-comments | `commands/pr_comments/` | `internal/commands/session.go` | ✅ | conduit-only; PR review workflow |
| /local | — | `internal/commands/local.go` | ✅ | hidden conduit-only debug command; direct active MCP provider call |
| /local-implement | — | `internal/commands/local.go` | ✅ | hidden conduit-only debug command; bounded private/local implementation draft with diff output |
| /local-mode | — | `internal/commands/local.go` | ✅ | hidden conduit-only compatibility command; toggles `activeProvider` between Claude and MCP |
| /accounts | — | `internal/commands/accounts.go` | ✅ | conduit-only alias for `/account` settings panel |
| /passes | `commands/passes/` | ❌ | ⬛ | Anthropic referral/rewards system; not in OAuth Max scope |
| /rate-limit-options | `commands/rate-limit-options/` | ❌ | ⬛ | Billing dialog (upgrade/extra-usage); Anthropic billing API required |
| /release-notes | `commands/release-notes/` | ❌ | ⬛ | Anthropic-internal |
| /extra-usage | `commands/extra-usage/` | ❌ | ⬛ | Anthropic overage credit provisioning; not in OAuth Max scope |
| /terminalSetup | `commands/terminalSetup/` | `internal/commands/terminalsetup.go` + `terminalsetupapply.go` | ✅ | Detects TERM_PROGRAM; shows manual recipe by default; `/terminalSetup --apply` writes config automatically: Apple Terminal (PlistBuddy), VSCode/Cursor/Windsurf (keybindings.json merge), Alacritty (alacritty.toml append), Zed (keymap.json merge); backup-before-write, idempotent |

---

## 8. MCP Host

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| stdio transport | `services/mcp/` | `0154.js` | `internal/mcp/client.go` | ✅ | |
| HTTP/SSE transport | `services/mcp/` | `0154.js` | `internal/mcp/client.go` | ✅ | |
| Tool discovery & proxy | `services/mcp/`, `tools/MCPTool/` | `0402.js` | `internal/tools/mcptool/` | ✅ | |
| Config loading (claude.json) | `services/mcp/` | — | `internal/mcp/config.go` | ✅ | |
| Config loading (.mcp.json) | `services/mcp/` | — | `internal/mcp/config.go` | ✅ | Includes conduit `~/.conduit/mcp.json` overlay after Claude/project/plugin sources |
| `claude mcp add/list/get/remove/add-json` CLI | `commands/mcp/` | — | `cmd/conduit/mcp_cli.go` + `internal/mcp/writer.go` | ✅ | Claude-parity CLI; default scope `project`; conduit also exposes the same surface as `/mcp add ...` slash commands |
| Plugin MCP server registration | `services/mcp/` | — | `internal/mcp/manager.go` `SyncPluginServers` | ✅ | |
| Server lifecycle (connect/disconnect) | `services/mcp/` | — | `internal/mcp/manager.go` | ✅ | |
| MCP server approval dialog | `components/MCPServerApprovalDialog.tsx` | — | `internal/mcp/manager.go`, `internal/tui/model.go`, `internal/commands/mcp.go` | ✅ | Project-scope (.mcp.json) servers gated on user approval; startup picker offers Yes/Yes-All/No; persisted to `~/.conduit/conduit.json` project state |
| OAuth for MCP servers | `services/mcp/` | — | `internal/mcp/oauth.go` + `oauthpersist.go` | ✅ | RFC 8414 metadata discovery (+OIDC fallback), RFC 7591 dynamic client registration, PKCE S256, localhost callback, token exchange + refresh, per-server bundle in secure storage |
| MCP resource listing | `tools/ListMcpResourcesTool/` | — | `internal/mcp/manager.go`, `internal/tools/mcpresourcetool/` | ✅ | resources/list JSON-RPC |
| MCP resource reading | `tools/ReadMcpResourceTool/` | — | `internal/mcp/manager.go`, `internal/tools/mcpresourcetool/` | ✅ | resources/read JSON-RPC |
| MCP WebSocket transport | `utils/mcpWebSocketTransport.ts` | — | `internal/mcp/clientws.go` | ✅ | nhooyr.io/websocket; type="ws"\|"websocket" in server config |
| MCP instructions delta | `utils/mcpInstructionsDelta.ts` | — | `internal/mcp/manager.go` + `cmd/conduit/main.go` | ✅ | Server instructions from initialize response injected into system prompt |
| LSP integration | `services/lsp/` (7 files) | — | `internal/lsp/` | 🟡 | Client, Manager, language→server auto-detect; `Manager` latches `HasEverConnected()` on first connect (backs the LSP tool `isEnabled`), and `WarmUp(cwd)` starts servers for workspace file-types at session start to break the tool-disabled-before-first-connect cycle; tests in `internal/tools/lsp/lsp_test.go` (tool wrapper) cover all canonical ops; `internal/lsp/` package itself has zero unit tests |

---

## 9. Plugins & Skills

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Plugin manifest loading | `types/plugin.ts`, `services/plugins/` | `2484.js` | `internal/plugins/loader.go` | ✅ | Conduit-owned `~/.conduit/plugins`; imports legacy Claude plugin storage if Conduit storage is absent |
| Plugin installation (git clone) | `commands/plugin/` | — | `internal/plugins/install.go` | ✅ | Writes install registry/cache under `~/.conduit/plugins` |
| Plugin uninstallation | `commands/plugin/` | — | `internal/plugins/install.go` | ✅ | Writes install registry/cache under `~/.conduit/plugins` |
| Marketplace discovery | `commands/plugin/` | — | `internal/plugins/discover.go` | ✅ | `known_marketplaces.json` lives under `~/.conduit/plugins` |
| Install counts (GitHub stats) | `commands/plugin/` | — | `internal/plugins/discover.go` | ✅ | Cache lives under `~/.conduit/plugins` |
| Plugin enable/disable | `services/plugins/` | — | `internal/settings/settings.go` | ✅ | |
| Plugin MCP server sync | `services/mcp/` | — | `internal/mcp/manager.go` | ✅ | |
| Plugin output styles | `utils/plugins/loadPluginOutputStyles.ts` | — | `internal/outputstyles/outputstyles.go` | ✅ | LoadFromPluginDirs; merged at startup, plugin < user/project priority |
| Plugin slash commands | `services/plugins/` | — | `internal/plugins/loader.go` | ✅ | |
| Plugin skills (SKILL.md) | `skills/loadSkillsDir.ts` | — | `internal/plugins/loader.go` `loadSkills` + `internal/plugins/skills.go` | ✅ | skills/*/SKILL.md per-plugin; frontmatter description + tools enforced via Registry.Subset |
| Plugin hooks (hooks.json) | `utils/plugins/pluginLoader.ts` | — | `internal/plugins/loader.go` `loadHooks` + `internal/plugins/hooks.go` | ✅ | CLAUDE_PLUGIN_ROOT injected into command subprocesses; plugin hooks trusted (not project-local) |
| Plugin agents (agents/*.md) | `services/plugins/` | — | `internal/plugins/loader.go` `loadAgents` + `internal/plugins/agents.go` + `internal/tools/agenttool/` | ✅ | Task(subagent_type=…) dispatches to named agents; per-agent system prompt, model, tool allowlist |
| Skill discovery from plugins | `skills/loadSkillsDir.ts` | — | `internal/tools/skilltool/` | ✅ | |
| Bundled/built-in skills | `skills/bundledSkills.ts` | — | `internal/skills/bundled.go` | ✅ | /simplify (3-agent code review) and /remember (memory promotion review) |
| Skill listing in system prompt | `skills/` | — | `internal/agent/systemprompt.go` | ✅ | |
| SkillTool invocation | `tools/SkillTool/` | — | `internal/tools/skilltool/` | ✅ | |
| Plugin marketplace management | `commands/plugin/` | — | `internal/plugins/marketplace.go` | ✅ | |
| Plugin signature verification | — | — | ❌ | ⬛ | Not in CC either; aspirational |
| Plugin version management | — | — | ❌ | ⬛ | No version conflict resolution in CC; just git pull |
| Built-in plugins list | `plugins/builtinPlugins.ts` | — | ❌ | ⬛ | Empty in CC external build (scaffolding only) |
| MagicDocs | `services/MagicDocs/` | — | ❌ | ⬛ | |

---

## 10. Memory System

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Memory directory path | `memdir/paths.ts` | `2829.js` | `internal/memdir/memdir.go` `Path` | ✅ | |
| MEMORY.md loading + truncation | `memdir/memdir.ts` | `2830.js` | `internal/memdir/memdir.go` | ✅ | 200-line / 25KB caps |
| Memory type taxonomy (4 types) | `memdir/memoryTypes.ts` | — | `internal/memdir/memdir.go` | ✅ | user/feedback/project/reference |
| Full behavioral instructions in prompt | `memdir/memdir.ts` | — | `internal/memdir/memdir.go` | ✅ | |
| Auto-dream gate (24h + 5 sessions) | `services/autoDream/` | `3899.js` | `internal/memdir/dream.go` | ✅ | |
| Auto-dream consolidation prompt | `services/autoDream/consolidationPrompt.ts` | — | `internal/memdir/dream.go` | ✅ | 4-phase prompt |
| Dream lock file | `services/autoDream/` | — | `internal/memdir/dream.go` | ✅ | |
| Memory scanning utilities | `memdir/memoryScan.ts` | — | `internal/memdir/scan.go` | ✅ | ScanMemories, FormatMemoryList, formatAge |
| Memory age tracking | `memdir/memoryAge.ts` | — | `internal/memdir/scan.go` | ✅ | ModTime tracking, human-readable age |
| Relevant memory search | `memdir/findRelevantMemories.ts` | — | `internal/memdir/scan.go` | ✅ | Keyword matching (no embeddings) |
| Memory extraction from conversations | `services/extractMemories/` | — | `internal/memdir/extract.go` | ✅ | RunExtract spawns sub-agent w/ buildExtractPrompt; auto-fires on every Loop end_turn (single-flighted); /memory extract triggers manually |
| Session memory management | `services/SessionMemory/` | `3901.js` | `internal/sessionmem/sessionmem.go` | ✅ | summary.md per session, throttled sub-agent updates (every 3 end_turns), loaded as system block on --continue/resume |
| Team memory paths | `memdir/teamMemPaths.ts` | — | ❌ | ⬛ | Team feature |
| Team memory prompts | `memdir/teamMemPrompts.ts` | — | ❌ | ⬛ | Team feature |
| Team memory sync | `services/teamMemorySync/` | — | ❌ | ⬛ | Team feature |

---

## 11. RTK (Token Compression)

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Command classification (75 rules) | RTK Rust source | — | `internal/rtk/registry.go` | ✅ | |
| Git filters | RTK Rust source | — | `internal/rtk/filters.go` | ✅ | |
| Go test filters | RTK Rust source | — | `internal/rtk/filters.go` | ✅ | |
| Cargo/Rust filters | RTK Rust source | — | `internal/rtk/filters.go` | ✅ | |
| npm/pnpm/yarn filters | RTK Rust source | — | `internal/rtk/filters.go` | ✅ | |
| Python/pytest filters | RTK Rust source | — | `internal/rtk/filters.go` | ✅ | |
| JS/TS (eslint, tsc, vitest) filters | RTK Rust source | — | `internal/rtk/filters.go` | ✅ | |
| AWS filters + secret redaction | RTK Rust source | — | `internal/rtk/filters.go` | ✅ | |
| Docker/kubectl/terraform filters | RTK Rust source | — | `internal/rtk/filters.go` | ✅ | |
| ANSI stripping | RTK Rust source | — | `internal/rtk/ansi.go` | ✅ | |
| SQLite tracking (history.db) | RTK Rust source | — | `internal/rtk/track/track.go` | ✅ | modernc.org/sqlite |
| /rtk gain command | RTK Rust binary | — | `internal/commands/rtk.go` | ✅ | |
| rtk discover (transcript scan) | RTK Rust binary | — | `internal/commands/rtk.go` | ✅ | Scans JSONL sessions for unclassified Bash commands; ranks by frequency |
| BashTool integration | — | — | `internal/tools/bashtool/` | ✅ | Filter on every exec |
| Env var stripping in classify | RTK Rust source | — | `internal/rtk/registry.go` | ✅ | |

---

## 12. Session & History

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| JSONL session transcript | `utils/sessionStorage.ts` | `3096.js` | `internal/session/session.go` | ✅ | |
| Session path sanitization | `utils/sessionStoragePortable.ts` | — | `internal/session/session.go` | ✅ | djb2 hash fallback |
| Session list (newest first) | `utils/sessionStorage.ts` | — | `internal/session/session.go` | ✅ | |
| Session resume (--continue) | `utils/sessionRestore.ts` | — | `cmd/claude/main.go` | ✅ | |
| Session title | `utils/sessionTitle.ts` | — | `internal/session/session.go`, `internal/tui/model.go` | ✅ | Shown in status bar; /rename persists; auto-title from first message |
| Session summary (compact) | `utils/sessionStorage.ts` | — | `internal/session/session.go` | ✅ | SetSummary() persisted on every auto-compact via OnCompact callback |
| Message compaction | `services/compact/compact.ts` | — | `internal/compact/compact.go` | ✅ | |
| Auto-compaction | `services/compact/autoCompact.ts` | — | `internal/agent/loop.go` | ✅ | Fires near the model context limit using total prompt tokens, including cache_read/cache_creation |
| Conversation recovery | `utils/conversationRecovery.ts` | — | `internal/agent/loop.go` + `internal/session/session.go` | ✅ | Partial assistant message persisted on stream error; orphan tool_use filtered on /resume |
| File access history | `utils/fileHistory.ts` | — | `internal/session/extras.go` | ✅ | AppendFileAccess / LoadFileAccess |
| Session activity tracking | `utils/sessionActivity.ts` | — | `internal/session/extras.go` | ✅ | LoadActivity returns first/last/idle from JSONL timestamps; remote keepalive heartbeat descoped (bridge-only) |
| Session environment setup | `utils/sessionEnvironment.ts` | — | `internal/settings/env.go` | ✅ | ApplyEnv + cleanup restore |
| Session URL handling | `utils/sessionUrl.ts` | — | `cmd/conduit/main.go` `--resume` flag | ✅ | `--resume <uuid>` and `--resume <file.jsonl>` supported; URL-based remote resume descoped (M10/bridge) |
| Cost tracking persistence | `cost-tracker.ts` | — | `internal/session/extras.go` | ✅ | AppendCost per turn, LoadCost on resume |
| Transcript search | `utils/transcriptSearch.ts` | — | `internal/session/extras.go` | ✅ | Case-insensitive JSONL search |

---

## 13. Config & Settings

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Settings load (global + project) | `utils/config.ts` (1817 LOC) | `0628.js` | `internal/settings/settings.go` | ✅ | Loads Claude-compatible settings plus conduit-only `~/.conduit/conduit.json` overlay for provider roles and active permission mode |
| Settings merge (global → project) | `utils/config.ts` | — | `internal/settings/settings.go` | ✅ | |
| Hook settings parsing | `schemas/hooks.ts` | — | `internal/settings/settings.go` | ✅ | |
| Plugin enable/disable | `utils/config.ts` | — | `internal/settings/settings.go` | ✅ | |
| Settings file preservation on update | `utils/config.ts` | — | `internal/settings/settings.go` | ✅ | Raw JSON map |
| CLAUDE.md loading | `utils/claudemd.ts` (1479 LOC) | — | `internal/claudemd/claudemd.go` | ✅ | Dir walk, @include, .claudeignore, per-session cache |
| Output style setting | `utils/config.ts` | — | `internal/settings/settings.go`, `internal/tui/run.go` | ✅ | Persisted to `~/.conduit/conduit.json`; user styles load from `~/.conduit/output-styles` with Claude fallback |
| Environment variable management | `utils/env.ts`, `envDynamic.ts` | — | `internal/settings/env.go` | ✅ | ApplyEnv; session.Env injected into BashTool subprocess |
| Managed env constants | `utils/managedEnvConstants.ts` | — | `internal/settings/env.go` `dangerousEnvKeys` | ✅ | DANGEROUS_SHELL_SETTINGS filtered from ApplyEnv |
| Remote managed settings | `services/remoteManagedSettings/` | — | ❌ | ⬛ | Anthropic-internal |
| Settings sync service | `services/settingsSync/` | — | ❌ | ⬛ | Anthropic-internal |
| Platform-specific settings | `utils/platformSettings.ts` | — | ❌ | ⬛ | File does not exist in TS source; probably removed |
| GrowthBook feature flags | `utils/featureFlags.ts` | — | ❌ | ⬛ | Anthropic-internal |
| Migrations | `migrations/` (11 files) | — | `internal/migrations/migrations.go` | ✅ | modelNormalize migration; completedMigrations in settings.json; 5 tests |
| XDG base directory | `utils/xdg.ts` | — | `internal/settings/env.go` `claudeDir()` | ✅ | XDG_CONFIG_HOME/claude on Linux |
| Windows paths | `utils/windowsPaths.ts` | — | `internal/settings/env.go` `claudeDir()` | ✅ | %APPDATA%/claude on Windows |

---

## 14. Bridge (IDE Integration) — M10

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| VS Code bridge (JSON-RPC) | `bridge/bridgeMain.ts` (2999 LOC) | `4910.js` | ❌ | ⬛ | conduit is a standalone terminal tool; IDE users use real CC extension |
| JetBrains bridge | `utils/jetbrains.ts` | — | ❌ | ⬛ | Same |
| REPL bridge | `bridge/replBridge.ts` (2406 LOC) | `5155.js` | ❌ | ⬛ | Same |
| Remote bridge core | `bridge/remoteBridgeCore.ts` (1008 LOC) | — | ❌ | ⬛ | Same |
| Bridge messaging | `bridge/bridgeMessaging.ts` | — | ❌ | ⬛ | Same |
| Session runner | `bridge/sessionRunner.ts` | — | ❌ | ⬛ | Same |
| Bridge session creation | `bridge/createSession.ts` | — | ❌ | ⬛ | Same |
| Bridge API | `bridge/bridgeApi.ts` | — | ❌ | ⬛ | Same |
| Inbound attachments (IDE) | `bridge/inboundAttachments.ts` | — | ❌ | ⬛ | Same |
| IDE path conversion | `utils/idePathConversion.ts` | — | ❌ | ⬛ | Same |
| Bridge UI dialogs | `components/BridgeDialog.tsx` etc. | — | ❌ | ⬛ | Same |
| All 31 bridge/* files | `bridge/` (31 files, 12613 LOC) | — | ❌ | ⬛ | Same |

---

## 15. Remote & ULTRAPLAN — M10

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Remote session manager | `remote/RemoteSessionManager.ts` | — | ❌ | ⬛ | Requires bridge; descoped |
| Remote WebSocket sessions | `remote/SessionsWebSocket.ts` | — | ❌ | ⬛ | Same |
| Remote permission bridge | `remote/remotePermissionBridge.ts` | — | ❌ | ⬛ | Same |
| Upstream proxy relay | `upstreamproxy/relay.ts` | — | ❌ | ⬛ | Same |
| Teleport (session migration) | `utils/teleport.tsx` (1225 LOC) | — | ❌ | ⬛ | Same |
| RemoteTriggerTool | `tools/RemoteTriggerTool/` | — | ❌ | ⬛ | Same |
| Direct connect server | `server/directConnectManager.ts` | — | ❌ | ⬛ | Same |

---

## 16. Coordinator / Agent Swarms

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Coordinator mode | `coordinator/coordinatorMode.ts` (369 LOC) | — | `internal/coordinator/coordinator.go` + `internal/agent/loop.go` | ✅ | `/coordinator` toggle, system prompt injection, task-notification XML, session mode persistence, status bar badge, MCP context |
| TeamCreateTool | `tools/TeamCreateTool/` | — | ❌ | ⬛ | Requires teammate mailbox (swarm) |
| TeamDeleteTool | `tools/TeamDeleteTool/` | — | ❌ | ⬛ | Same |
| SendMessageTool | `tools/SendMessageTool/` | — | ❌ | ⬛ | Same |
| Teammate mailbox | `utils/teammateMailbox.ts` (1183 LOC) | — | ❌ | ⬛ | Full swarm feature |
| Team memory ops | `utils/teamMemoryOps.ts` | — | ❌ | ⬛ | Team feature |
| Team discovery | `utils/teamDiscovery.ts` | — | ❌ | ⬛ | Team feature |
| ULTRAPLAN | `services/ultraplan/` | — | ❌ | ⬛ | Depends on bridge + remote |
| Agent listing delta | `utils/agentContext.ts` | — | ❌ | ⬛ | AsyncLocalStorage analytics context; Anthropic-internal |
| Coordinator agent status UI | `components/CoordinatorAgentStatus.tsx` | — | `internal/tui/coordinatorfooter.go` | ✅ | Footer panel below input shows in-progress tasks with elapsed time; 1s tick refreshes only while active tasks exist |

---

## 17. Attachments & File Paste — M13

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Image paste from clipboard | `utils/imagePaste.ts` (416 LOC) | — | `internal/attach/clipboard.go` | ✅ | ctrl+v; macOS osascript PNG+TIFF; Linux xclip/wl-paste |
| Image resize | `utils/imageResizer.ts` (880 LOC) | — | `internal/attach/resize.go` | ✅ | Resize if >2000px or >3.75MB; CatmullRom downsampling; re-encode JPEG; TIFF decode via x/image/tiff |
| Image storage | `utils/imageStore.ts` | — | `internal/tui/model.go` (pendingImages) | ✅ | Multiple images accumulated per turn |
| PDF handling | `utils/pdf.ts` (300 LOC) | — | `internal/attach/atmention.go` + `pdf.go` | ✅ | @file.pdf → type=document base64 block; clipboard PDF paste (ctrl+v) → type=document block |
| File drag-drop | `utils/attachments.ts` (3997 LOC) | — | `internal/attach/dragdrop.go` | ✅ | Detects file:// URIs in bracketed-paste; converts to @mention tokens; handles space-separated multi-file drops; verifies path exists |
| ANSI to PNG | `utils/ansiToPng.ts` (334 LOC) | — | `internal/attach/ansipng.go` | ✅ | `ANSIToPNG(text) string` → base64 PNG; parses SGR (8-color, 256-color, truecolor); basicfont rendering; dark terminal theme |
| ANSI to SVG | `utils/ansiToSvg.ts` | — | ❌ | ⬛ | No current use case; PNG covers screenshot sharing |
| Screenshot clipboard | `utils/screenshotClipboard.ts` | — | `internal/attach/clipboard.go` | ✅ | Covered by image paste (TIFF fallback handles macOS screenshots) |
| Asciinema recording | `utils/asciicast.ts` | — | `internal/recorder/` | ✅ | /record start/stop; asciicast v2 header + "o"/"r" events; os.Pipe() tee; SIGWINCH resize; writes to `${CLAUDE_CONFIG_DIR:-~/.claude}/recordings/<ts>.cast` |
| @file mention parsing | `utils/attachments.ts` | — | `internal/attach/atmention.go` | ✅ | @path @"path" #L10-20 line ranges; dirs listed; injected as file_content blocks; 7 tests |
| IDE inbound attachments | `bridge/inboundAttachments.ts` | — | ❌ | ❌ | M13+bridge |

---

## 18. Buddy / Voice / KAIROS

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Companion generation (Mulberry32) | `buddy/companion.ts` | — | `internal/buddy/buddy.go` | ✅ | |
| 18 species + 5 rarities | `buddy/types.ts` | — | `internal/buddy/buddy.go` | ✅ | |
| ASCII sprite renderer | `buddy/sprites.ts` (514 LOC) | — | `internal/buddy/buddy.go` | ✅ | Full 5-line sprites matching TS source; 3 frames per species; hat slot on line 0; {E} eye substitution |
| Companion soul persistence | `buddy/companion.ts` | — | `internal/buddy/store.go` | ✅ | |
| /buddy command | `buddy/useBuddyNotification.tsx` | — | `internal/commands/buddy.go` | ✅ | |
| Companion speech bubble / animation | `buddy/CompanionSprite.tsx` (370 LOC) | — | `internal/tui/model.go` (companionBubble) | ✅ | Animated sprite (500ms frame cycle via buddyTick) + speech bubble; [Name: text] marker detection; auto-clears after 10s. Pet hearts descoped. |
| Companion intro injection | `buddy/prompt.ts` | — | `internal/buddy/buddy.go` (IntroPrompt) | ✅ | When a companion is configured, system prompt gains a "# Companion" block telling the model to defer to the buddy by name |
| Buddy notification (rainbow teaser) | `buddy/useBuddyNotification.tsx` | — | ❌ | ⬛ | One-time CC launch promo (rainbow /buddy notification, April 1-7 2026 only). Window has passed; permanent /buddy command already exists. |
| Voice recording (CoreAudio/ALSA) | `services/voice.ts` (525 LOC) | — | ❌ | ⬛ | Deferred — local whisper.cpp required; large standalone project |
| Voice STT (WebSocket) | `services/voiceStreamSTT.ts` (544 LOC) | — | ❌ | ⬛ | CC uses Anthropic private endpoint; conduit requires local STT |
| Voice keyterms | `services/voiceKeyterms.ts` | — | ❌ | ⬛ | Deferred with voice |
| KAIROS (assistant mode) | `assistant/` | — | ❌ | ⬛ | GrowthBook-gated |

---

## 19. Output Styles & Undercover

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| Output style loader | `outputStyles/loadOutputStylesDir.ts` | — | `internal/outputstyles/outputstyles.go` | ✅ | Built-in default/Explanatory/Learning + user/project/plugin merge |
| YAML frontmatter parsing | `utils/frontmatterParser.ts` | — | `internal/outputstyles/outputstyles.go` | ✅ | |
| Project + user dir merge | `outputStyles/loadOutputStylesDir.ts` | — | `internal/outputstyles/outputstyles.go` | ✅ | |
| Plugin output styles | `utils/plugins/loadPluginOutputStyles.ts` | — | `internal/outputstyles/outputstyles.go` | ✅ | LoadFromPluginDirs; merged at startup (same as section 9) |
| /output-style command | `commands/output-style/` | — | `internal/commands/outputstyle.go` | ✅ | |
| Undercover mode | `utils/undercover.ts` | — | `internal/undercover/undercover.go` | ✅ | |
| Undercover auto-detection | `utils/undercover.ts` | — | ❌ | ⬛ | Gated on `USER_TYPE===ant`; dead code in external build |
| Undercover auto-notice | `utils/undercover.ts` | — | ❌ | ⬛ | Same gate |

---

## 20. Analytics & Telemetry

| Feature | TS Source | Decoded Chunk(s) | Go (conduit) | Status | Notes |
|---------|-----------|-----------------|--------------|--------|-------|
| tengu_* event names | `services/analytics/` | — | ❌ | ⬛ | No-op intentional |
| Diagnostic tracking | `services/diagnosticTracking.ts` | — | ❌ | ⬛ | |
| Query profiler | `utils/queryProfiler.ts` | — | ❌ | ⬛ | |
| Heap dump service | `utils/heapDumpService.ts` | — | ❌ | ⬛ | |
| Startup profiler | `utils/startupProfiler.ts` | — | ❌ | ⬛ | |
| FPS tracker | `utils/fpsTracker.ts` | — | ❌ | ⬛ | |
| Stats collection | `utils/stats.ts` (1061 LOC) | — | ❌ | ⬛ | |

---

## 21. Utilities (Shared)

| Feature | TS Source | Go (conduit) | Status | Notes |
|---------|-----------|--------------|--------|-------|
| Git utilities | `utils/git.ts` (926 LOC) | ❌ | ⬛ | Used by commit attribution (Anthropic-internal, undercover gate) |
| Git diff parsing | `utils/gitDiff.ts` | ❌ | ⬛ | Used by commit attribution only |
| Commit attribution | `utils/commitAttribution.ts` | ❌ | ⬛ | Anthropic-internal (classifies repos as internal/external for undercover) |
| Ripgrep integration | `utils/ripgrep.ts` (679 LOC) | `internal/ripgrep/ripgrep.go` | ✅ | Shared package; GrepTool uses it; /search rg:<pattern> does file-content search in cwd |
| File I/O utilities | `utils/file.ts`, `fsOperations.ts` | ❌ | ⬛ | Functionality scattered in tools; no standalone port needed |
| File read cache | `utils/fileReadCache.ts` | ❌ | ⬛ | Optimization used by attachment system; not needed standalone |
| Shell command wrapper | `utils/ShellCommand.ts` | ❌ | ⬛ | Wrapped in bashtool; no standalone port needed |
| Shell config | `utils/shellConfig.ts` | ❌ | ⬛ | Shell detection already in bashtool |
| HTTP proxy | `utils/proxy.ts` | `internal/api/retry.go` `NewClientWithProxy` | ✅ | HTTPS_PROXY / HTTP_PROXY env vars |
| Markdown utilities | `utils/markdown.ts` | ❌ | ⬛ | Inline in render.go; no standalone port needed |
| Memoization | `utils/memoize.ts` | ❌ | ⬛ | sync.Once used ad-hoc throughout |
| Cron scheduler | `utils/cronScheduler.ts` (565 LOC) | ❌ | ⬛ | Used by ScheduleCronTool (KAIROS-gated) |
| Token counting | `utils/tokens.ts` | `internal/tokens/tokens.go` | ✅ | cl100k_base estimate; chars/4 fallback |
| Theme management | `utils/theme.ts` | `internal/theme/` | ✅ | 4 built-in themes + user themes; hot-swap |
| String utilities | `utils/stringUtils.ts` | ❌ | ⬛ | Inline; no standalone port needed |
| Word utilities | `utils/words.ts` | ❌ | ⬛ | Used by tab-wrap in CC Ink; not needed in Bubble Tea |
| Context analysis | `utils/analyzeContext.ts` | ❌ | ⬛ | Analytics/GrowthBook context classification |
| CLAUDE.md loading | `utils/claudemd.ts` (1479 LOC) | `internal/claudemd/claudemd.go` | ✅ | Done in M-A |
| Auto-updater | `utils/autoUpdater.ts` | `internal/updater/` | ✅ | Divergence: CC self-replaces via npm. Conduit ships as a single binary via Homebrew/Scoop/winget; updater is a passive notifier that queries GitHub Releases (24h cache) and prints an install-method-aware hint. Skipped when AppVersion=="dev". |
| Platform detection | `utils/platform.ts` | `cmd/claude/util.go` | ✅ | OS/arch; full GOOS/GOARCH available; no browser/node checks needed |
| Glob utilities | `utils/glob.ts` | `internal/tools/globtool/` | ✅ | Embedded in globtool; no standalone port needed (Go stdlib covers it) |

---

## 22. State Management

| Feature | TS Source | Go (conduit) | Status | Notes |
|---------|-----------|--------------|--------|-------|
| Redux-like app state | `state/` (6 files, 2380 LOC) | ❌ | 🔲 | Bubble Tea model replaces this |
| Bootstrap state | `bootstrap/state.ts` (1758 LOC) | ❌ | 🔲 | Handled in main.go |
| React contexts | `context/` (9 files) | ❌ | 🔲 | Bubble Tea model handles |

---

## Summary Scorecard

| Area | ✅ Complete | 🟡 Partial | ❌ Missing | ⬛ Descoped | Total |
|------|------------|-----------|-----------|------------|-------|
| Auth & OAuth | 9 | 0 | 1 | 8 | 18 |
| API Client & SSE | 10 | 0 | 0 | 2 | 12 |
| Agent Loop | 12 | 0 | 0 | 3 | 15 |
| Tools (framework) | 6 | 0 | 1 | 0 | 7 |
| Tools (individual, 40) | 33 | 0 | 1 | 6 | 40 |
| Permissions & Hooks | 16 | 0 | 0 | 3 | 19 |
| TUI & Rendering | 23 | 0 | 3 | 5 | 31 |
| Slash Commands | 41 | 0 | 2 | 17 | 60 |
| MCP Host | 13 | 0 | 1 | 0 | 14 |
| Plugins & Skills | 12 | 0 | 0 | 5 | 17 |
| Memory System | 10 | 0 | 0 | 6 | 16 |
| RTK | 15 | 0 | 0 | 0 | 15 |
| Session & History | 12 | 0 | 0 | 2 | 14 |
| Config & Settings | 9 | 0 | 0 | 9 | 18 |
| Bridge (IDE) | 0 | 0 | 0 | 14 | 14 |
| Remote & ULTRAPLAN | 0 | 0 | 0 | 7 | 7 |
| Coordinator / Swarms | 2 | 0 | 0 | 8 | 10 |
| Attachments (M13) | 5 | 0 | 5 | 1 | 11 |
| Buddy / Voice / KAIROS | 7 | 0 | 0 | 6 | 13 |
| Output Styles & Undercover | 7 | 0 | 0 | 2 | 9 |
| Analytics & Telemetry | 0 | 0 | 0 | 7 | 7 |
| Utilities (shared) | 3 | 0 | 0 | 16 | 19 |
| State Management | 0 | 0 | 0 | 3 | 3 |
| **TOTAL** | **249** | **0** | **10** | **130** | **394** |

**Overall parity: 249/264 scoped features (94% complete)**
**Descoped: 130 features (intentionally excluded — bridge, remote, voice, team swarm, Anthropic-internal)**

### Remaining actionable ❌ items

| Feature | Area | Effort | Plan |
|---------|------|--------|------|
| Release versioning + CI | Infra | Medium | goreleaser, GitHub Actions cross-platform builds |
| `/vim` command | Commands | Large | Deferred with vim mode |
| `/voice` command | Commands | Large | Deferred with local STT |
| ScheduleCronTool | Tools | Medium | In-process cron for KAIROS-style scheduling (deferred) |
| IDE inbound attachments | Bridge | — | ⬛ Descoped with bridge |

---

## Milestone Map (Updated)

| Milestone | Features | Status |
|-----------|----------|--------|
| M1 — Auth + bare API call | Auth (9), API basics (5) | ✅ Done |
| M2 — Streaming + 5 core tools | SSE, BashTool, FileRead/Write/Edit, Grep, Glob | ✅ Done |
| M3 — TUI | Bubble Tea REPL, status bar, input, viewport | ✅ Done |
| M4 — All core tools | 24 tools implemented | ✅ Done |
| M5 — Permissions + hooks + commands | Permissions, all 4 hook types, 22 commands | ✅ Done |
| M6 — RTK in-process | 75 rules, SQLite tracking, /rtk gain | ✅ Done |
| M7 — MCP host | stdio/HTTP transports, tool proxy, config | ✅ Done |
| M8 — Plugins + Skills + memdir | Plugin ecosystem, skill tool, memory/dream | ✅ Done |
| M9 — Multi-agent | AgentTool, RunSubAgent, parallel tools | ✅ Done |
| Council mode | **conduit-original** — no CC mapping; internal/tui/council.go. Parallel multi-model debate with synthesis, convergence detection, roles, voting, transcript persistence, and /council command. | ✅ Done |
| M11 — Cosmetic parity | Buddy, output styles, undercover | ✅ Done |
| M-A — CLAUDE.md loading | Dir walk, @include, .claudeignore, session cache | ✅ Done |
| M-B — Agent/API gaps | Backoff, proxy, auto-compact, thinking budget, rate limits | ✅ Done |
| M-C — Missing tools | EnterPlanMode, ExitPlanMode, AskUser, Config, SyntheticOutput, worktree, MCP resources | ✅ Done |
| M-D — Missing slash commands | /status /tasks /agents /thinkback /color /copy /search /session /memory /context /effort /fast | ✅ Done |
| M-E — Hook completion | HTTP, prompt, agent hooks; async; desktop notifications | ✅ Done |
| M-F — Session completion | Cost persistence, file access, transcript search, title extraction | ✅ Done |
| M-G — Config completion | Env injection, XDG/Windows claudeDir(), ApplyEnv | ✅ Done |
| M-H — MCP completion | ListResources, ReadResource on all transports | ✅ Done |
| M-I — TUI polish | Full GFM: tables, headings, italic, strikethrough, task lists, blockquotes | ✅ Done |
| M-J — Worktree support | EnterWorktree, ExitWorktree, sanitizeSlug, IsInsideWorktree | ✅ Done |
| M-K — Rate limit display | anthropic-ratelimit-* parse, <20% warning, status bar badge | ✅ Done |
| M-L — Fast mode + effort | /fast ⚡, /effort low\|medium\|high\|max, ThinkingBudgets | ✅ Done |
| M-N — Memory completion | ScanMemories, RelevantMemories, /memory list\|show\|scan, age tracking | ✅ Done |
| **M10 — Bridge (IDE)** | 21 bridge features | ❌ Not started |
| **M12 — Hardening** | Conformance tests, benchmarks | ❌ Not started |
| **M13 — Attachments** | Image/PDF paste, drag-drop, @file mentions, ANSI PNG, recording | ✅ Done except bridge-only IDE inbound attachments |

---

## Key Missing Features (Not in Any Milestone Yet)

These are implemented in Claude Code but not yet in conduit and not in M10/M13 (as of 2026-05-08):

1. **Vim mode** — vi keybindings in input box (`vim/`, 5 files). Medium value; large effort.
2. **Voice/STT** — deferred pending a local STT design; Claude's private endpoint is not available to Conduit.
3. **Plugin signature verification** — git commit sig check on install (note: not in CC either; aspirational).
4. **IDE inbound attachments** — bridge-dependent and descoped with M10.

**Newly descoped (KAIROS/GrowthBook-gated — not in external builds):** BriefTool, ScheduleCronTool, RemoteTriggerTool (remote-only).

Previously listed as missing but now ✅ implemented (2026-05): CLAUDE.md loading, auto-compact, HTTP proxy, rate limit tracking, AskUserQuestion, EnterPlanMode/ExitPlanMode, MCP resources, effort/fast modes, /memory /context /status /tasks /session /agents /thinkback /color /copy /search /diff /doctor /files /review /usage /stats /theme /rename /pr-comments /tag, worktree tools, HTTP/prompt/agent hooks, XDG paths, cost persistence, transcript search, SyntheticOutputTool, Stats panel (asciigraph chart, per-model series, Overview heatmap), session activity tracking (idle reporting in /session), visual pickers for /theme /model /output-style, conversation recovery (partial assistant message persisted on stream error + orphan tool_use filter on /resume), MCP server approval dialog (project-scope security gate with startup picker + persisted Yes/Yes-All/No), memory extraction (RunExtract sub-agent fired on each end_turn, single-flighted; manual /memory extract), session memory service (per-session summary.md updated by sub-agent every 3 end_turns; loaded as system block on --continue/resume), accurate token counting (cl100k_base via tiktoken-go), API preconnect now honors HTTP(S)_PROXY skips and ANTHROPIC_BASE_URL, time-based micro-compaction (clears older tool_results after 60min idle, keeps last 5), first-run onboarding overlay (auth status + key commands; persisted via onboardingComplete), MCP OAuth (RFC 8414 discovery + RFC 7591 DCR + PKCE + token refresh; McpAuthTool pseudo-tool + /mcp auth manual command; 401 on connect → StatusNeedsAuth).

---

## LSP Tool Divergences from CC 2.1.309

### InputSchema wording
CC's `gi` schema includes a longer description for `query`: *"The symbol name or partial name to search for (workspaceSymbol only). Most language servers return no results for an empty query, so always provide it when using workspaceSymbol."* — conduit now matches this. Other CC description fields that differ from older conduit wording (filePath "absolute or relative" vs "absolute path to the file to query"; line "1-based, as shown in editors") are aligned.

### CC validateInput fast paths
CC's `validateInput` has two stat-skip fast paths:
- `Ae(r.filePath, p)` — true when the raw input or absolute path matches "special" path forms (minified `zs` checks: `qn(t) && !Dl(t)`, `iy` checks: `Ya(t)||xM(t)||Uw(t)||OS(t)`, likely UNC/network paths). Skips validation entirely.
- `JJo(vm(s, p))` — a synchronous vetting pass using `lstatSync`/`readlinkSync`/`openDirNoFollowSync`; if it returns a non-sentinel value, the async `stat` is skipped.

Conduit always does a single `os.Stat(absFile)`. Behavior is identical for normal local files; for those special path forms conduit may stat (and error) where CC skips. Porting these would require decoding the minified `zs`/`iy`/`vm` functions — low value for the local-first target platform.

### Error codes unencoded
CC's `validateInput` returns `errorCode` integers (1=File does not exist, 2=Path is not a file, 3=Invalid input, 4=Cannot access file) which CC's framework maps to tool_result `is_error:true`. Conduit's `tool.ErrorResult` does not carry error codes. The error messages themselves are faithful.

### `mapToolResultToToolResultBlockParam`
CC's mapping function sends `content: _(e.result)` — only the formatted `result` string. Conduit's `tool.TextResult(formatted)` matches this faithfully; no JSON envelope is emitted.

---

## Conduit-Only Features (No CC Counterpart)

| Feature | Package | Notes |
|---------|---------|-------|
| Decision Journal | `internal/decisionlog/`, `internal/tools/decisiontool/` | Append-only JSONL per-project; `RecordDecision` tool; system prompt block 9; council auto-records verdicts |
| Diff-First Review Gate | `internal/pendingedits/`, `internal/tui/diffreview.go` | Conduit-original; no CC precedent. **Phase 1**: hunk-level diff (`hunks.go` + `apply.go`); per-hunk cursor in overlay (a/r/x); partial Apply writes only approved hunks. **Phase 2**: `n` note minibuffer; rejected hunks → `<diff_feedback>` XML injected as next user turn via `diffReviewFollowupMsg` + `pendingMessages`. **Phase 3**: `ModeAcceptEditsLive` (identical permissions to `acceptEdits`); `OnToolBatchComplete` in `LoopConfig` pauses the foreground loop mid-turn when `pendingTable.Len() ≥ threshold`; zeroed in all sub-agent child configs; threshold default 3, env `CONDUIT_DIFF_REVIEW_THRESHOLD`; plan-approval picker adds "live review" as option 3 |

## Optional rack sessions

[Direct rack storage](scripts/rack/README.md) departs from file-backed session persistence. Native message loading, compaction boundaries and project IDs remain in use.

## Conduit desktop extension

Desktop orchestration in `internal/server/activity_*.go` uses local per-project,
per-chat rosters and journals. Teammates resume from text checkpoints under
fresh turn permissions. The chat Workflow tool runs synchronously and limits
worktree agents to scoped file tools. UI prompt workflows stay tool-free.
See [desktop parity](docs/DESKTOP-CLI-PARITY.md) for the runtime boundaries.

The Tauri app in `apps/desktop` uses `cmd/conduit/mainserve.go` and
`internal/server` for authenticated local HTTP and streaming agent events.
Both `--serve` and `serve` select this Conduit-specific entry point. The
desktop reuses CLI authentication, providers, permission gates and transcripts.

Desktop-only additions include the Git context panel, explicit draft completion,
in-memory FIFO follow-ups, resubscription snapshots and a 90-second model
stream inactivity limit. The interactive terminal keeps its existing behavior.

The desktop workspace adds read-only working-tree and index review, project
text previews and local chat labels, pins and archives. A file or line review note
goes into the draft. The terminal's pending-edits gate still owns selective
hunk application. Desktop Plan requests carry their own mode through the
queue and return a plan in chat. They preserve the selected session model.

Desktop tool switches filter the Go registry per project. MCP definitions
use CLI config scopes. Desktop activation requires separate approval for the
current server configuration. See the [desktop inventory](docs/DESKTOP-UI-INVENTORY.md)
for the remaining differences.

### Desktop command and event coverage

[Desktop CLI inventory](docs/DESKTOP-CLI-PARITY.md) maps literal Go commands and loop events to desktop surfaces. The desktop reuses prompt handlers and trusted project skills for review, keeps terminal operations separate and forks a transcript for rewind. The Rules grid edits only exact user Ask and Deny entries. It never rewrites project scope or conditional patterns.
