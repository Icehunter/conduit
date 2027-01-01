# Conduit Code

Run from this directory with the Go version pinned in [go.mod](../../go.mod), Node, pnpm, Rust, access to the HeroUI Pro package and the [Tauri platform prerequisites](https://v2.tauri.app/start/prerequisites/).

```sh
pnpm install --frozen-lockfile
pnpm tauri dev
```

The dev and release hooks compile the Go CLI for Tauri's target. Tauri packages the executable beside the app and launches it with `--serve`. Run `pnpm build` for a standalone TypeScript and frontend build.

For a noninteractive install, provide `HEROUI_AUTH_TOKEN` from the [HeroUI dashboard](https://heroui.pro/dashboard) to the trusted `pnpm install --frozen-lockfile` step. The local browser fixtures use disposable providers. They need no personal model or repository credentials.

For a macOS release, run `bash scripts/release-macos.sh`. It requires Ryan Wilson's Developer ID Application identity (team `HVY78N7EUW`) and the `bedrock-notary` Keychain profile. It verifies the app and sidecar signatures, submits the app to Apple, staples and validates the ticket, and checks Gatekeeper. The output is `src-tauri/target/release/bundle/macos/Conduit Code.app`.

1. Sign in with Claude, enter an Anthropic key, or configure an OpenAI-compatible endpoint. Existing Conduit settings are shared with the CLI.
2. Choose the project folder in the header. Search its chats in the sidebar or select a model for a new chat.
3. Review tool inputs before approving or denying each prompt. Stop cancels a turn without deleting its history.

## Unified releases

The root `VERSION` determines the CLI, desktop app and bundled sidecar versions. Use Python 3.9 or newer and Git on `main`, synced with `origin/main`. Keep the index empty and the five managed version files clean.

1. Run `make version-check` to verify the manifests. `make version` only prints the current version.
2. Run **Actions → Release → Run workflow** on `main` for a rehearsal. It runs the Go CI suite, dependency audits, six native desktop jobs, signing, notarization, CLI packaging and checksum verification. Manual runs skip tag validation in GoReleaser, GitHub changelog generation and publishing.
3. When ready, run exactly one of `make version-patch`, `make version-minor` or `make version-major`. Confirm the proposed tag. This updates `VERSION`, the desktop package manifest, Tauri config and Rust manifest and lockfile. Git commits only those files and pushes main and the tag atomically.
4. Watch the [Release workflow](../../.github/workflows/release.yml). The tag must match the manifests and point to a commit on main. After all jobs pass, GoReleaser uploads the CLI archives, SBOMs, source, six desktop packages and one `checksums.txt` to a draft and publishes it. Homebrew, Scoop and WinGet updates follow using `HOMEBREW_TAP_TOKEN`, `SCOOP_TOKEN` and `WINGET_TOKEN`.

If a push fails, inspect the local commit, tag and remote refs before retrying. If an upload fails, inspect the draft first. The workflow refuses to overwrite an existing release or draft. If a package manager fails after publication, repair that channel separately.

## GitHub Actions packages

Run **Actions → Conduit Code desktop → Run workflow** on `main`. The [workflow](../../.github/workflows/desktop.yml) runs the audit first and builds on six native runners. Each successful job uploads one package and `SHA256SUMS` for 14 days. The workflow does not create tags or publish releases.

| Platform | x64 and ARM64 output | Verification |
| --- | --- | --- |
| macOS | ZIP containing the stapled app | Developer ID signatures, notarization and Gatekeeper after extraction |
| Linux | Debian package | Package architecture and Trivy scan of an ephemeral image of the extracted payload |
| Windows | NSIS installer, unsigned | Silent installation and checks against the installed executables |

Every job checks the architecture of both executables and starts the packaged sidecar to test authentication and shutdown. The Linux image contains only the package payload. Its scan excludes system libraries supplied by the end user's OS.

Set the Actions secret `HEROUI_AUTH_TOKEN` for the locked install. macOS also needs `MACOS_CERT_P12` and `NOTARY_KEY_P8` as base64, plus `MACOS_CERT_PASSWORD`, `NOTARY_KEY_ID` and `NOTARY_ISSUER_ID` as plain values. The signing step imports them into a temporary keychain after compilation.

Pull requests, pushes to main and weekly checks run the dependency audit without the signing or HeroUI secrets. To verify a download, extract the Actions artifact and run `shasum -a 256 -c SHA256SUMS` in that directory. On Windows compare `Get-FileHash *.exe` with `Get-Content SHA256SUMS`.

## Workspace tabs

Open Context with Cmd or Ctrl + Shift + B. Press **+** to open a tool or pin it to the tab strip. Pins persist locally. Reset pinned tabs restores Files and Tools. Switch tabs to keep an active tool running. Closing a native tab ends its session. Closing Context or moving between compact and desktop layouts can also unmount the tools.

- **Terminal** opens with Ctrl + backtick. Start shell checks project trust in the native host. Commands run as your local user without further approval. Stop shell ends the session. Switching project folders starts a fresh terminal view.
- **Browser** opens HTTP and HTTPS addresses in a private child webview. Use the address field or Back, Forward and Reload. Pop-ups, permission prompts and downloads are blocked. The child cannot invoke Conduit commands.
- **iOS Simulator** requires macOS, Xcode and an installed iOS runtime. Choose a booted or available device and confirm attach or boot. Use the zoom toolbar to fit the screen or inspect it at the received frame size. With idb, the preview requests a 30 fps half-resolution MJPEG stream and skips stale frames. If streaming fails, Conduit falls back to individual screenshots. The preview shows the entire screen locally and pauses when hidden. Detach stops capture and leaves the device running. For direct input install Homebrew idb-cli and idb-companion in /opt/homebrew/bin or /usr/local/bin and reattach. Click to tap or drag to swipe. Focus a field on the device before using Send text (1–128 printable ASCII characters). Avoid passwords because idb receives text as a process argument. Home returns to the device home screen. Without idb the preview remains available.
  - **Add simulator** lists compatible models for installed runtimes. Creating a device selects it for a separate boot confirmation. The power button shuts down the attached device after confirmation and keeps its data.
  - **Rotate left** and **Rotate right** use idb. Apps that lock their orientation can appear sideways. The bezel and zoom controls affect only the preview.
  - **Take screenshot** saves a PNG in `~/Pictures/Conduit`. **Record** saves simulator video in `~/Movies/Conduit`. Stop recording before changing devices. Switching workspace tabs also ends recording.
  - **Expand workspace** fills the current window while keeping the tab mounted. **Restore workspace** or Escape returns to the dock. A focused terminal or open popup handles Escape first.
- **Files** opens with Cmd or Ctrl + Shift + E. **Tools** also opens inside Settings.

## Working with a running chat

1. Open Run details above the composer for context, cost estimates and retry timing. Reopening a running chat restores its current status.
2. Edit queued messages or steer the next tool boundary. The header clock schedules one follow-up per chat. Stopping the run, deleting the chat or quitting cancels its timer.
3. Open Context → Summary to inspect activity, launch up to four parallel prompts without tools, review changes or run a command. Shell commands run locally with your permissions after confirmation in a trusted project.
4. Use Context → Files to edit text and preview static HTML offline. Changes on disk invalidate an older editor snapshot.
5. Open Settings for runtime diagnostics, project memory and automation. Use `/council <question>` in chat to request a tool-free discussion with configured members.

## Repository connections

1. Open **Settings → Connections** and choose GitHub, GitLab or Gitea. Enter the HTTPS server root, including any port and installation prefix. Do not include a repository name.
2. Choose **Browser sign-in** with a registered public client ID or **Access token** with a read-only credential issued by that server. Never paste a client secret into the client ID field.
3. In **Code Review**, choose the service and account and enter the full repository URL. The public or project token option remains available.

| Service | Browser setup | Access token |
| --- | --- | --- |
| GitHub and GitHub Enterprise Server | Install a [GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app) on the selected repositories. Enable device flow and grant pull request read access. Use its client ID. | Select the repositories and grant pull request read access. |
| GitLab | Register a [public OAuth application](https://docs.gitlab.com/api/oauth2/) with PKCE and `read_api`. | Use `read_api`. |
| Gitea | Register a [public OAuth application](https://docs.gitea.com/development/oauth2-provider/) with PKCE and `read:repository read:user`. | Use `read:repository` and `read:user`. |

GitLab and Gitea need the exact callback URI `http://127.0.0.1:17879/callback`. The listener runs locally during sign-in. There is no bundled app registration. For servers without compatible OAuth support, use a token.

Conduit verifies account identity on the selected server. Repository access is checked separately when connecting a project. Credentials use Conduit's platform credential store with its existing file fallback when the keychain is unavailable. Reconnecting the same service, server and account updates its credential for all linked projects. Removing the account in Settings removes local access across projects. Revoke grants separately at the issuer.

## Design system

[Conduit Code](https://heroui.pro/ds/bf69a0b0-96a5-43a6-8a84-4a4342088118) uses **Glass with Mauve colors**. The saved HeroUI Pro draft includes both palettes, opacity, blur and small radii. The last verified sync used revision `1798714901320`.

1. Fetch `get_design_system_manifest` with HeroUI Pro MCP. Check the desktop packages and local integration before fetching `css`, `design` and `product` with `get_design_system_export`. If the two `updatedAt` values differ, fetch both again.
2. Refresh [DESIGN.md](DESIGN.md), [PRODUCT.md](PRODUCT.md) and [src/design-system.css](src/design-system.css) from the same revision. Keep the two desktop mappings in the shared theme block when the web export omits them. Set `--eclipse` from the draft’s `colors.eclipse` and map `--scrollbar-thumb` to `var(--scrollbar)`. The web entry point loads the export once through `src/App.css`.
3. Check the preset names in `src/App.tsx` and the native launch window's dark background in `src-tauri/tauri.conf.json`. Inter is bundled by `@fontsource-variable/inter` for offline use. The saved logo at `public/conduit-logo.png` serves both themes. Use `@gravity-ui/icons` for icons.
4. Run `pnpm build`, `node --test tests/*.mjs` and the [workspace checks](../../production/qa/evidence/desktop-workspace.md). Check keyboard focus and text contrast on both light and dark surfaces.

### Desktop colors

The Mauve accents are `#8451C9` in light mode and `#AE84F2` in dark mode. HeroUI Pro stores opaque colors by mode and the translucent surfaces as `light-dark()` variable overrides. The surface and overlay use 80% opacity, secondary and tertiary surfaces use 50% and 70%, and the backdrop uses 40% in light mode and 50% in dark mode. Keep the root mode class and Glass selector in sync so the browser resolves both sets of variables correctly.

HeroUI's generated design table can display a placeholder such as `#888888` for a `light-dark()` expression. Use the exported CSS to verify the two actual values. The Glass preset supplies blur, shadows and component geometry.

## Settings and navigation

Open the Settings modal with Cmd+, on macOS or Ctrl+, on other platforms. Search for Account, Providers, Model roles, Appearance, Runtime, Keyboard shortcuts or Tools. Tools opens in place and shares project changes with Context. Runtime → Status also links to Tools and MCP. Escape backs out one level and preserves your chat draft.

- **Model roles** saves the Default, Main, Background, Planning, Implement, Review and Council assignments shared with the CLI. Council supports multiple selections.
- **Composer** shows reasoning effort when supported. Choose the model name to filter the list by provider or model. Switching an idle chat keeps its history and sends that context to the selected provider on the next turn.
- **Appearance** controls the light or dark theme and text size.
- **Quick actions** opens with Cmd/Ctrl+K. Press Cmd/Ctrl+Shift+B to toggle the context panel or Cmd/Ctrl+Shift+M to edit model roles.
- **History** lets you switch recent projects and right-click a chat to rename, pin, archive or restore it. These labels and preferences stay on this device. Use Cmd/Ctrl+[ and Cmd/Ctrl+] to move back and forward. Unsent text, attachments, effort and Plan stay in memory while switching chats within a project. They clear when you switch projects or quit.

The app remembers the workspace, text size and theme locally. Go owns provider credentials, model calls, permissions and session storage. See the [sidecar contract](../../docs/DESKTOP-SERVER-API.md). The native shell handles process lifetime, the folder dialog and opening the Claude authorization page.

## During a conversation

- Choose Plan to request a plan in chat. A queued prompt keeps the mode selected when it entered the queue. The selected model and project permission limits still apply.
- Press Up or Down at the first or last line of the composer to browse your prompts in this chat. Down past the newest restores your draft. Attachments are never automatically resent.
- Enter during a response queues a follow-up. Pending messages live in the sidecar until sent, removed, stopped or the app exits. Stop clears the pending queue. Switching chats leaves the run active. Reopen a running chat to review permissions or stop it.
- The right panel shows Git changes, files, the model and tool activity. Task and subagent details reflect reports in this chat. Choose, drop or paste up to ten files (256 KiB total UTF-8 text plus 20 MiB total PNG, JPEG, GIF, WebP or PDF) into the composer. Contents are included in the prompt sent to the model and saved in the transcript.
- Settings → Providers removes a saved group and clears affected role references. Removing the last usable provider returns to setup. Credentials and transcripts are preserved.

## Workspace panel

1. **Summary** shows the Git branch, up to 100 changes, attachments, chat activity and the last observed model usage when available. Choose a change for unified or split review. Switch between staged and unstaged patches or move to the next file. Select a line number or use the old/new line controls to add a targeted note to the draft. This viewer leaves the working tree and index untouched.
2. **Files** loads up to 2,000 entries per directory as you expand the tree. Filter expanded folders or collapse them all. Refresh reloads the root. Preview a UTF-8 text file up to 256 KiB. Attach it explicitly to share its contents with the model when you send.
3. **Tools** lets you search built-ins and installed skills, agents and plugins. Tool switches apply to the next turn in this project. The existing permission checks still apply.
4. **Add server** offers Private, All projects and Shared scopes. Shared definitions write .mcp.json, which may be committed. Environment and header JSON is stored in the selected configuration. Choose stdio, HTTP or SSE. Enable only servers you trust. Test starts the command or contacts the endpoint and lists its tools. Configuration changes require renewed desktop approval. Remove is available for private project definitions. Keep secrets out of arguments and URLs. Sign in with OAuth requires an enabled HTTPS server that supports discovery and dynamic client registration.

See the [feature inventory](../../docs/DESKTOP-UI-INVENTORY.md) for screenshots, desktop coverage and open items.

## Optional draft suggestions

Use the sparkle button, choose a memory source if desired, then press Suggest. The Background model (or Default if unset) receives the draft. Use draft replaces the text for review without sending a chat message. No keystrokes are submitted automatically.

Memory defaults to Off. The chosen service receives the draft as its search query. Matching notes or messages go to the model. Configure the environment of the desktop process before launch. Use HTTPS or a loopback URL.

| Source | Required | Optional |
| --- | --- | --- |
| Hindsight | `HINDSIGHT_API_URL`, `HINDSIGHT_BANK_ID` | `HINDSIGHT_API_KEY` |
| Honcho | `HONCHO_URL`, `HONCHO_WORKSPACE_ID`, `HONCHO_PEER_ID` | `HONCHO_API_KEY` |

### Desktop parity checks

Run `node --test tests/*.mjs` to check the [CLI inventory](../../docs/DESKTOP-CLI-PARITY.md) against Go registrations and event definitions. Follow the [browser checks](../../production/qa/evidence/desktop-workspace.md) for behavior. In Settings → Runtime → Rules, select tools with the checkbox column. Filter changes clear selection. Ask, Deny and Remove require confirmation and affect exact user rules across projects on the next turn.

### Resizing the workspace

Drag the divider next to history or Context. With a divider focused, use Left and Right. The desktop remembers each expanded width and whether the panel was open in this webview's local storage. Closing a panel preserves the last expanded width. On compact windows the drawers open on demand.

In Settings, press Cmd or Ctrl with F, search for permissions and press Enter. Standard allows read-only tools by default. Plan only limits changes. Accept edits stages changes for end-of-turn review. Accept live edits presents staged changes between tool batches. Use the arrow keys to focus a segment, Space to select and Save to apply. Project overrides and explicit tool rules still apply.


## Chats and files

Use **Space** to search this project's uploads, browse project files or reattach a saved copy. The chat title and history menus offer the same actions. **Delete chat** keeps a local copy of visible uploads in Space unless you choose to delete them. You can remove those copies individually under **Kept**. Removing a project from recents leaves its directory intact. Deleting its local chats is a separate choice. Remote and legacy chats are read-only.

**Nero** schedules one follow-up per chat, from one minute to 24 hours ahead. Conduit must stay running. Use the timeline beside a conversation with multiple prompts to jump to a turn. **More** opens workspace tools or scheduled follow-ups.


## Desktop runtime

1. In **Tools → LSP**, choose **Test language server** in a trusted source project. Install the matching language server or configure `lspServers` in the user conduit.json. Enabling the tool allows startup on the next turn.
2. In **Tools**, approve pending project MCP definitions before enabling them. Use `/local server prompt` or `/local-implement server prompt` to inspect the destination before sending. `/local-mode server` routes text in this chat. Switching away and back restores both the draft and the local destination. Turn it off with `/local-mode off`. These settings last until you change projects or quit. Responses appear outside the transcript.
3. Add images and PDFs to an ordinary chat with a compatible model. Space previews images and downloads PDFs. Steering, Council, local routing and compaction do not take media.
4. Open **Context → Summary → New workflow** in a trusted chat. Select a saved workflow or run parallel prompts. Settings persist locally per project and chat. Agent calls may incur additional provider costs.

### Orchestration

- Agent teams keep up to 32 names and the last 4 KiB each of the assignment and latest answer. Work pauses at turn end. SendMessage wakes a teammate with fresh permissions. Switching teams off clears the roster.
- Workflows shows the eight most recent runs. Choose **Replay workflow → Confirm replay** to reuse matching results from a UI run. Missing calls may cost money. For a model run, use **Copy resume prompt** and send it in the same chat. Replay requires the original provider destination, model, isolation and effort. Runs without a saved provider identity remain readable. Start a new run to use another destination or repeat a legacy run.
- Workflow effort overrides node preferences where supported. Worktree isolation applies to chat Workflow agents. Open the trusted main Git root. Each isolated node starts at HEAD and can use only permitted Read, Edit and Write tools. Changed or staged worktrees stay available at the path in the workflow log. Parallel UI prompts have no file tools.
- Team state and journals contain local text, including prompts and results, under `desktop-teams` and `desktop-workflows` in the Conduit config directory. Deleting the local chat removes these records.
