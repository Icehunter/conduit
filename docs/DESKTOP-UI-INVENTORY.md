# Conduit Code desktop feature inventory

## Current coverage and limits

For the [full TUI comparison](DESKTOP-CLI-PARITY.md), start with the runtime differences. A desktop panel can exist while the model lacks the corresponding tool. The window comparisons below describe the supplied references and earlier walkthroughs. They do not imply that another product’s features are available in the Conduit TUI.

| Surface | Present | Remaining limit |
| --- | --- | --- |
| Navigation and history | More opens workspace destinations and Scheduled. The title and chat menus include copy title, read status, fork, export, rewind, tag, rename, pin, archive and delete where eligible. | No team sharing, move-to-section or cross-project move. Local flags and shared transcript metadata have different persistence. |
| Deletion | Remove a project from recents, optionally delete eligible local chats and separately choose whether to delete uploaded copies. Chat deletion also removes unsent drafts and follow-ups. | Original folders and source files stay on disk. Running, remote and read-only sessions have restrictions. |
| Timeline and Nero | Chats with at least two prompts have one HeroUI Pro FloatingToc. Hover or focus Browse prompts and choose a numbered entry to jump to that message. Nero offers starter prompts, recent chats and a single delayed follow-up per eligible chat from 1 to 1,440 minutes. | No event-by-event replay, autonomous cross-project feed or durable recurring scheduler. |
| Space | Center pane with project files, searchable uploads, retained copies and attachment preview. | Scoped to the current project. Supports images and PDFs. No all-project asset index, page editor, slides or templates. |
| Connections and review | Settings supports multiple GitHub, GitLab and Gitea accounts, self-hosted HTTPS roots, browser authorization with a registered client ID and token fallback. Review lists open requests and previews diffs. | No bundled OAuth registration. Review drafts go to chat. Checks, published comments, approvals and merges are outside this pane. See [setup](../apps/desktop/README.md#repository-connections). |
| Context | Sliding/resizable panes, pinnable tools, expanded workspace, terminal, browser and simulator. | No independent side-chat tab or page editor. Browser and simulator integrations depend on native platform support. |

Source anchors in `apps/desktop/src` include `History.tsx:128–174,283–342`, `TurnBar.tsx:6–32`, `Nero.tsx:23–40`, `Space.tsx:82–105,251–330`, `Connections.tsx` and `CodeReview.tsx`. The review server exposes connect, disconnect, list and diff in `internal/server/review.go:71–82`.

**Verification scope.** The inventory refresh passed the desktop unit tests, TypeScript check, standard WebKit and Chromium workspace scenarios, and repository verification including race tests. The browser scenarios use a local Go sidecar and temporary projects. They simulate model responses, repository connections, review endpoints and native controls. They do not establish live account authorization, real remote review access, simulator input or native browser alignment on this build. See [earlier native checks](../production/qa/evidence/desktop-workspace.md) for the separate simulator walkthrough.

## Space and Code Review

Space replaces the conversation in the center pane. Search uploads, open retained copies or browse the project. Select a chat, press Escape from the top level or close the pane to return. The composer and current session remain mounted.

Code Review opens in the same area. Select GitHub, GitLab or Gitea and enter the HTTPS repository URL. Choose a saved [repository account](../apps/desktop/README.md#repository-connections), a project-specific token or public access. Disconnect unlinks only this project. Settings → Connections manages shared accounts across projects.

Choose an open pull or merge request to preview its diff. **Draft review in chat** appends review instructions and up to 32,000 characters of changes to the existing draft. Check the draft before sending it to the selected model. Conduit does not publish a review or change the remote repository through this pane.

## Simulator and account controls

This comparison uses the four supplied screenshots. Still images establish visible controls. The request for continuous motion comes from the reported interaction.

| Area | Visible in the reference | Conduit |
| --- | --- | --- |
| Workspace | Files and simulator tabs, close, add, panel controls and expand | Pinnable views, close, add and resize. Expand fills the current window. Restore or Escape returns to the dock. |
| Device picker | Booted and available groups, current checkmark, OS version, add, detach and shutdown | Grouped by boot state with version and selection indicator. Switching ends the old preview and requires confirmation before attaching or booting. Add simulator lists compatible runtime and model combinations. Shutdown asks for confirmation and retains device data. |
| Simulator | Edit, Device and View menus, zoom out, fit, actual size, zoom in, device bezel and bottom controls for Home, rotation, screenshot and recording | Zoom controls, direct tap and swipe, text, Home, touch feedback and detach. A scalable bezel frames the display. Toolbar actions rotate the device, save PNG screenshots and record MOV video. There is no separate menu bar. Actual size uses the received frame resolution. |
| Account | Initials, name, plan on one client, dropdown, circular indicators and secondary icon | Leading initials and name with a trailing chevron. The account response has no tier. The images do not identify the indicators or secondary action. Archived chats stays a separate destination. |
| Motion | User reports continuous interaction and sliding panes | Desktop pane widths interpolate for 200 ms. The drawer handles compact windows. Reduced motion skips desktop interpolation. Simulator preview requests 30 fps and can fall back to individual screenshots. |

## Background window walkthrough

CuaDriver had Accessibility and Screen Recording access. The driver used window-specific accessibility actions and checked the resulting controls. Off the active macOS Space, the windows sometimes exposed only menu bars. The Claude profile menu showed Settings, profile creation, usage, language, help, feedback, upgrades, apps and extensions, API keys and logout. The full settings pages for Claude and ChatGPT remain unverified. Private window captures stay out of this repository.

| Evidence | Interaction and layout | Conduit counterpart and limit |
| --- | --- | --- |
| Claude Code, live | Side panel offers Changes, Browser, Files, Terminal and iOS Simulator. Files initially offered Choose folder. With Conduit selected, a filter and directory tree sit alongside the preview. Separate splitters resize the chat and tree. | Context remembers its width and Files expands folders on demand. Editing and sandboxed HTML open in a dialog. The launcher offers a trusted interactive shell, a private HTTP(S) browser and an iOS simulator preview with optional idb controls. |
| ChatGPT in Codex mode, live | Show tabs opened an empty tab with file or URL search and Terminal, Side chat, Changes and Page shortcuts. More tools offered pin actions for Files and Slides, Customize and Reset. Closing the empty tab returned to the chat. | Summary stays visible. Pin Files, Tools, Browser, Terminal or iOS Simulator. Each native tool opens once. No page or slide editor. |
| ChatGPT, live and supplied images | Summary groups changes, side chats, subagents and sources. The images show expandable subagent history with elapsed times and a source picker. | Summary expands Git changes and groups activity. Sources provides browse and attach actions. Space retains uploads by project. No cross-project library. |
| Supplied change review images | Branch target, added and removed lines, skipped-files warning, changed-file tree and inline review. Git menu includes commit, push, branch switching, PR creation, worktrees and environment. | Search changed paths from the diff, switch layout and add review notes. No full branch comparison or Git publishing menu. |
| Supplied settings images and Conduit browser checks | Profile menu leads into settings. Distinct navigation, labels and trailing actions separate controls from information. | Settings → Tools and Runtime → Tools and MCP stay in the modal. Provider rows align counts and icon actions. Short output-style lists use a segment. Hook summaries group by visible fields only. |

## Visible surfaces

| Surface | Codex window | Claude Code window | Conduit desktop |
| --- | --- | --- | --- |
| Navigation | History toggle, back and forward, search, sort, New chat | History toggle, back and forward, Chat / Code switch, New, Search | Resizable history with saved width and visibility, new chat, search, project switcher, keyboard commands and per-project back and forward with in-memory drafts |
| Organization | Pinned threads, progress markers, project groups, recents | Projects, library, session history | Pinned and archived views, rename, recent folders, in-progress and approval indicators. Labels, pins and archives are local |
| Workspace actions | Review, plugins, additional destinations, shared spaces | Plugins, more, product updates | Review changes, Tools, file browser and model roles. No hosted collaboration space or update feed |
| Start | Project and model context | Centered draft, project or fresh start, environment, GitHub connection | Centered prompt with folder picker, contextual shortcuts, configured model and effort, plan toggle. Local folders only |
| Conversation | User and assistant turns, command summaries, subagents, compaction markers | No conversation visible in the open window | Streaming Markdown, expandable input and output, approvals, copy, reuse prompt, queue, stop, reconnect. Turn markers navigate prompts, without a separate compaction timeline |
| Composer | Add, access mode, model, effort, dictation, send or stop | Add, voice, environment, model and effort | Text files, optional memory suggestions, Plan, models and effort, send, queue and stop. No microphone |
| Inspector | Branch, changes, agents, sources, add source | Separate pane with Changes, Browser, Files, Terminal and iOS Simulator shortcuts | Resizable Context with pinned shortcuts and closable native tool tabs. Git review, file editing, terminal, attachments, tool history, session activity and parallel prompts |
| Profile | Account menu, settings, help, logout, personalization | Account and plan button | Account, provider connections, removal, appearance, routing, shortcuts and Tools. Service billing and account deletion remain provider-side |

## Settings and panel walkthrough

The visible Codex thread keeps pinned chats and projects on the left and changes, subagents and sources on the right. The open Claude Code session uses a project and library rail, a centered composer and a separate workspace launcher. Conduit keeps the conversation centered between history and Context. Drag either divider or focus it and press Left or Right. Closing a sidebar preserves its expanded width. Below 1024 px Context opens as a drawer. Below 768 px the menu opens history with search focused.

| Surface | Conduit interaction | Comparison or remaining difference |
| --- | --- | --- |
| History | Search chats and tags. Use Up or Down for results, Enter to resume, Escape to return to search. Archived chats have a separate view. | Project switching and pins are available. The sidebar has no shared project library. |
| Context | Summary for Git, terminal, attachments and activity. Files for preview and editing. Tools for built-ins, MCP and installed extensions. Connect an MCP server opens the transport form directly. | Use + to open Browser or iOS Simulator. Offline HTML previews stay separate from network browsing. |
| Account, Providers and Model roles | Inspect account state, connect or remove providers and route roles to models. | Conduit can route different roles to different providers. Service account administration remains external. |
| Appearance and Keyboard shortcuts | Switch light or dark and text scale. Browse shortcuts. Search settings with Cmd or Ctrl and F, then Enter to open the match. | [OpenAI settings](https://learn.chatgpt.com/docs/reference/settings) also documents shortcut remapping, custom colors and fonts. Conduit uses the saved design system and fixed bindings. |
| Runtime | Status shows the effective mode. Rules edits the user default and bulk tool policy. Memory browses project notes. Automation manages compaction and repetition. | [Claude Code desktop](https://code.claude.com/docs/en/desktop) documents shared CLI settings and differences between desktop and terminal commands. Conduit exposes a subset of its CLI settings. |

## Deeper feature comparison

The reference set includes the [Codex feature directory](https://developers.openai.com/codex/app/features/), [Codex review guide](https://developers.openai.com/codex/app/review/) and [Claude Code desktop guide](https://code.claude.com/docs/en/desktop). Availability varies by account and release.

| Workflow | Reference capability | Conduit coverage and remaining work |
| --- | --- | --- |
| Review | Local and pull request review, file comments, follow-up, review scopes | Staged and unstaged comparisons, new and deleted files, unified or split, previous and next file, file or line notes sent to the draft. Stage or unstage individual hunks. No persistent threads, branch comparison, PR checks or publishing |
| Files | File context, preview, edit, external editor, drag and drop | Browse and filter a folder, preview UTF-8 text, choose, drop or paste text files. Revision-checked text editor. Ordinary chat accepts images and PDFs |
| Tools | Credentials, connectors, skills, plugins, MCP, extension discovery | Per-project built-in switches and MCP connections. Add private servers, test, list tools, disable and remove. Inspect installed skills, agents and plugins. HTTPS MCP OAuth available. No marketplace or plugin installer |
| Execution | Local environments, terminals, worktrees, remote sessions, cloud runs | Local sidecar, project selection, parallel chats and turn-scoped MCP. Trusted interactive PTY and one-shot commands, Git staging and detached worktrees. No SSH or cloud runner |
| Permissions | Plan, approvals and broader access modes | Interactive questions, Plan approval with feedback, staged edit review and ordinary approvals. User permission mode, project trust and bulk Ask or Deny rules. No bypass control |
| Runtime | Background jobs, scheduled work, remote control, activity and notifications | Queue editing, steering, active jobs, subagent status, retry countdown, pending approvals and a one-time schedule per chat. No recurring schedules, push notifications, remote control or multi-device handoff |
| Context | Instructions, memory, suggestions, usage and compaction | Run usage estimates, compaction status, automation controls, scoped memory notes, explicit draft completion with optional Honcho or Hindsight. Manual /compact and /compact --local. No automatic predictions or billing dashboard |
| Preview | Embedded app previews, web and computer actions, site controls | Sandboxed HTML and text previews, private browser and local simulator preview. Input supports tap, swipe, text and Home through idb. No visual debugger, computer control or site publishing |
| Collaboration | Shared work, feedback, cloud review, handoff | Local notes and remote request diffs can be drafted into chat. No hosted project sharing, team administration or PR collaboration |
| Accessibility | Keyboard navigation, search and layout controls | Escape, focus restoration, command palette, text sizing, themes, reduced motion, compact drawer. Automated checks do not replace screen reader testing |

## Conduit-specific coverage

The [capability matrix](../STATUS.md) tracks implementation status independently of desktop exposure.

| Conduit subsystem | Desktop access |
| --- | --- |
| Provider routing | Claude subscription, GitHub Copilot device authorization, ChatGPT / Codex and Grok / xAI browser OAuth, Anthropic keys, OpenAI-compatible endpoints, model discovery, per-chat switching, supported effort values, seven role assignments and multi-member Council |
| Agent and tools | Go registry, project-level filtering, tool calls, approval gate, direct plan requests, named subagents and task activity. Tool-free Council synthesis and parallel prompts. Saved workflows, structured child outputs, persistent team rosters, journal replay with reuse counts, effort selection and Git worktree isolation for chat workflow agents |
| Sessions | Provider-aware history, resume, labeled pins and archives, parallel runs, partial reply recovery, editable in-memory queue, prompt recall. Local fork, rewind, tags, Markdown export and project transcript search. No hosted sharing or global cross-project search |
| Extensions and policy | Installed extension descriptions, MCP opt-in, existing project settings and hooks. No hook, LSP, RTK filter, verification policy, provider fallback or slash-command editor |
| Transport and storage | Authenticated loopback HTTP and SSE, bundled Go executable, CLI-backed credentials and transcripts. Terminal-specific commands and third-party integrations retain their own configuration |

See the [CLI and event inventory](DESKTOP-CLI-PARITY.md) for direct command coverage.

## Evidence

[Resized workspace](../production/qa/evidence/desktop-resized.png) · [Mobile history](../production/qa/evidence/desktop-mobile-history.png) · [Bulk permission rules](../production/qa/evidence/desktop-rules.png)

[Settings](../production/qa/evidence/desktop-settings-modal.png) · [Split diff](../production/qa/evidence/desktop-split.png) · [Project files](../production/qa/evidence/desktop-file-preview.png) · [Tools](../production/qa/evidence/desktop-tools.png) · [Quick actions](../production/qa/evidence/desktop-commands.png)

[Workspace](../production/qa/evidence/desktop-workspace.png) · [Pinned chats](../production/qa/evidence/desktop-pinned.png) · [Line note](../production/qa/evidence/desktop-review-note.png) · [Narrow diff](../production/qa/evidence/desktop-diff-narrow.png) · [Tools drawer](../production/qa/evidence/desktop-tools-drawer.png)

[Repeatable workspace checks](../production/qa/evidence/desktop-workspace.md) · [Stalled-turn checks](../production/qa/evidence/desktop-recovery.md)
