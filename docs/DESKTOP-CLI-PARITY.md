# Desktop and CLI coverage

The inventory test compares this table with literal registrations under `internal/commands`, top-level modes in `cmd/conduit/main.go` and loop events in `internal/agent/loop.go`. This measures inventory drift. Presence here does not prove identical arguments, permissions or runtime behavior. Hidden and stub registrations are included. Dynamic plugin and project commands depend on the selected workspace.

## What is still missing?

Source audit of the working tree at `cc8d0fe` plus local desktop changes. The baseline is the **Conduit TUI**. The separate [window comparison](DESKTOP-UI-INVENTORY.md) includes features seen in other products.

**75 literal names, 56 with a desktop route, 19 without a direct route.** A route can open a panel, prepare a draft or run an action. There is no defensible feature-completion percentage from that count. The last three rows of the command table contain all 19. Several would add little on desktop. Important gaps exist even for mapped names.

### Differences that change real work

Paths below are relative to the repository. TUI wiring starts in `cmd/conduit/mainrepl.go` and `internal/tui/run.go`. Desktop paths refer to `apps/desktop/src` and `internal/server`.

| Workflow | What works on desktop | Difference from the TUI and where to verify |
| --- | --- | --- |
| Code intelligence | Trusted turns try an installed server for a detected source type before advertising LSP. Others start on demand. Test from Tools → LSP. | A fresh manager belongs to each turn. The startup probe tries the first available language within a three-second handshake budget. See `desktop_lsp.go` and `internal/lsp/manager.go`. |
| Attachments | Up to ten files with 256 KiB of text and 20 MiB of images and PDFs. Queue, reload and reattach via Space. | Ordinary chat only. The provider must support the media. PDF preview is a download. See `desktop_media.go` and `attachments.ts`. |
| MCP connection | Private, user and shared config, environment or headers, project approve/deny, per-configuration enablement and HTTPS OAuth with dynamic client registration. | Sign-in is an explicit Tools action. Desktop credentials are scoped to the checkout and configuration. Removal is limited to private project definitions. See `tools.go`, `tools_credentials.go`. |
| Local routing | LocalHelper and LocalImplement wrappers from enabled connections. Private local request preview and per-chat routing switch. | Text-only requests return a separate dialog and do not append to model history. See `tools_local.go`, `LocalRouting.tsx`. |
| Extensions | Installed agents, plugins, skills and trusted saved workflow picker. | Marketplace and general plugin command administration are separate gaps. Saved workflows use the picker or Workflow tool. |
| Orchestration | Context → Summary → New workflow offers Coordinator, Agent teams and Ultracode. Structured child output, named and nested workflows, team messages, cancellation and activity are wired. | Chat modes and team rosters persist locally. SendMessage wakes a teammate with its assignment and latest answer under fresh approvals. Live processes stop at turn end. Both workflow routes support journal replay and effort overrides. Chat Workflow agents can use isolated Git worktrees with Read, Edit and Write only. The UI prompt runner remains tool-free. Arbitrary script paths are excluded. See `activity_orchestration.go`, `activity_workflow.go`, `TaskActivity.tsx`. |
| Execution state | Interactive terminal, isolated tool calls and manual detached worktree creation. | The model's Python and Node REPL lacks the TUI's persistent kernel. Manual worktrees do not give the agent EnterWorktree / ExitWorktree. The TUI also wires EnterPlanMode and SyntheticOutput. Compare `mainrepl.go:488–515`, `runner.go:582–596`, `internal/app/registry.go:187–190,228–250`, `internal/tools/repltool/repltool.go:102–111`. |
| Approvals | Allow or deny, answer questions, review pending edits and approve or discuss a plan. Bulk Ask and Deny rules are separate. | No prompt-level Always allow or child switch to auto. Plan approval returns to default instead of offering execution modes. Pending edit decisions lack the TUI's batch and revision controls. Git diff notes are separate. See `internal/tui/{permissionpanel,planapproval,diffreview}.go`, `hub.go:301–306`, `decisions.go:75–95,142–165`. |
| Lifecycle | Hook inspection, live activity, stop, reconnect, steering and queue. | The server lacks the same idle Bash completion, task lifecycle and session-end callback wiring. Completion notifications are disabled in the loop. Compare `mainrepl.go:957,1017–1024,1174`, `activity.go:48–56`, `runner.go:619–630`. Hook names in diagnostics do not establish that every event fires. |
| Credentials | Add providers, choose models and roles, connect Claude, Copilot, Codex and xAI, disconnect providers. | Provider disconnect retains credentials. TUI logout clears the active token. Editing an endpoint, rotating a key and renaming an OAuth alias in place lack the TUI editor. See `internal/tui/runcreds.go:10–30`, `internal/tui/providerspanel.go:1638–1659`, `Settings.tsx:560–654`. |
| History | Resume, search, tag, rename, fork, export Markdown and rewind into a new chat. | TUI rewind changes the existing transcript. Desktop retains the original and leaves files alone. Remote, legacy and running sessions restrict operations. See `internal/tui/commandresultshandlers.go:749–814`, `History.tsx`, `sessions.go:187`. |
| Keyboard and input | Fixed shortcuts, palette, draft recall, copy response and separate terminal. | No equivalent external editor launch, last-code shortcut, shell-as-chat-turn via `!command`, uncapped run toggle or team strip controls. Compare `internal/tui/keyhandlerbuiltins.go:368–406,429–450,568` and `MainScreen.tsx:308–342`. |

### Settings and command semantics

| Area | Audit result |
| --- | --- |
| Shared controls | Model, effort, output style, theme and default permission mode have desktop counterparts with different choices. Desktop uses its own themes and honors system reduced motion. Standard, Plan only, Accept edits and Accept live edits are the desktop defaults offered. |
| Runtime preferences | A compaction threshold differs from an on/off switch. Separate TUI controls for thinking, checkpoints, verbosity, respecting gitignore in the picker, update channel, local and push notifications are absent from desktop settings. Some preferences can still be read from shared configuration. |
| Terminal preferences | Spinner tips, terminal progress, turn-duration display and the copy picker preference are terminal UI choices. Do not count them as missing engine capabilities. |
| Typed arguments | Most local aliases only match without arguments. Exceptions include rename, tag, rewind and side questions. Try the model picker rather than assuming the model command accepts an inline ID. Config get/set/validate, login switch, memory extraction, MCP auth and RTK discovery lack equivalent typed dispatch. RTK gain is available. |
| Information depth | Cost, usage, stats and session share a current-chat view. Doctor opens runtime status. Jobs, bashes and workflows go to Summary. Agents opens installed tools, while live children appear in activity. The desktop shows a thinking phase without a thinking-block viewer. |
| TUI baseline caveats | Add-dir validates a path without adding a working root. Vim callbacks are absent, color has a no-op setter and the agents text callback returns a fixed empty state. Feedback and release notes point upstream. Privacy settings is informational. These names inflate the apparent desktop backlog. |

Evidence in `internal/tui/settingspaneldata.go:69–169`, `internal/tui/run.go:277–489`, `internal/commands/{misc,session}.go`, `RuntimeSettings.tsx`, `preferences.go:67`, `SlashCommands.tsx:68–176` and `desktop_commands.go:54–56`. This compares controls and dispatch. It does not certify that every terminal preference persists.

## Command surfaces

| Handling | Registered names | Behavior |
| --- | --- | --- |
| Palette | `/?` `/commands` `/help` | Search available actions. Escape returns to the draft. |
| Review first | `/commit` `/fix` `/init` `/pr-comments` `/review` | Inspect the Go prompt before adding it to the composer. No automatic Git action. |
| Chat | `/btw` `/clear` `/compact` `/copy` `/council` `/council-history` `/plan` | Side question, new chat, manual summarization (including --local), copy, council and plan controls. |
| History | `/export` `/rename` `/rewind` `/tag` | Visible Markdown export, shared metadata and copying a prefix into a new local chat. Rewind leaves files alone. |
| Settings | `/account` `/accounts` `/config` `/login` `/providers` `/keybindings` `/theme` | Open the appropriate settings section. Provider removal is available there. |
| Model picker | `/model` `/models` `/effort` | Choose a model and supported effort through the picker. |
| Runtime | `/permissions` `/hooks` `/memory` `/status` `/doctor` `/output-style` | Selected policy controls, hook inspection, notes and status. No arbitrary hook editing. |
| Inspector | `/files` `/tasks` `/bashes` `/jobs` `/agents` `/diff` `/context` `/workflows` `/mcp` `/skills` `/plugin` | Opens related panels. Some inventories are inspection only. |
| Search and usage | `/search` `/resume` `/session` `/cost` `/usage` `/stats` `/rtk` | History search, chat statistics and RTK gain report. Cost is an estimate. |
| Local routing | `/local` `/local-implement` `/local-mode` | Direct commands with destination review. |
| Terminal interaction | `/exit` `/quit` `/terminalsetup` `/vim` `/color` `/toggle-usage` | No direct desktop slash handler. |
| CLI or unsupported | `/add-dir` `/coordinator` `/fast` `/logout` `/mcp-approve` `/privacy-settings` `/record` `/thinkback` `/ultracode` | No matching direct desktop command. Coordinator and Ultracode have workflow controls. MCP approvals live in Tools. |
| Miscellaneous | `/buddy` `/bug` `/feedback` `/release-notes` | No dedicated desktop surface. |

Desktop actions also include `/fork` and `/automation`. See `apps/desktop/src/SlashCommands.tsx` and `internal/server/{desktop_commands,slash}.go`. The dashboard does not execute arbitrary CLI input.

## Entrypoints and events

| CLI path | Desktop equivalent or boundary |
| --- | --- |
| Default interactive session, continue and resume | Start or reopen a project chat from History. There is no equivalent general JSONL path argument in the picker. |
| Print | One-shot stdout and scripted invocation remain CLI workflows. |
| Serve | Desktop manages a local server. |
| MCP and config | Tools and Settings implement selected operations. Use the CLI for the wider management surface. |
| Code | Desktop exposes verified coding through the server. It does not expose every invocation flag. |
| Version, update, episodes and evaluate | CLI operations without equivalent desktop workflows. |

Literal entrypoints are in `cmd/conduit/main.go:67–82` and interactive flags in `cmd/conduit/mainflags.go:19–29`. The lines below are consumed by the inventory test.


Modes: version update serve mcp config code episodes evaluate

The app starts serve with --serve. Settings, MCP management and verified coding use specific server operations. Version, updates, episode tooling, evaluation and the complete flag interface remain CLI concerns.

Events: Text ToolStart ToolUse ToolResult RateLimit APIRetry Partial Usage Cost Compacted ProviderFailover TTSR Notice Thinking SessionTitle Completion

Text and tools stream into the conversation. Partial responses survive interruption. Run details track quota, retry, usage-derived cost, compaction, failover, rule restarts and verification. Thinking shows a phase only. Notices are counted without exposing hook payloads. Session updates are reserved for turn completion in the desktop stream, so hook title changes have no immediate live banner. See `internal/server/{events,progress,sessions}.go` and `apps/desktop/src/RunStatus.tsx`.

See [desktop comparison](DESKTOP-UI-INVENTORY.md) for non-CLI gaps and [test evidence](../production/qa/evidence/desktop-workspace.md) for exercised flows.
