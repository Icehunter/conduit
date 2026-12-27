# wire-check

Wire-fingerprint drift detector for conduit vs upstream Claude Code.

Detects when the installed `claude` binary's wire format (headers, billing block, beta list, OAuth constants, system prompt shape) has drifted from conduit's pinned constants, so you know what needs updating after a Claude Code release.

## Prerequisites

- `claude` binary on PATH (`which claude` must succeed)
- The `bun-demincer` pipeline, vendored at `scripts/wire-check/bun-demincer/` and tracked in
  this repo. `run.mjs` prefers the vendored copy, falls back to a sibling `../bun-demincer`
  clone, and `BUN_DEMINCER_DIR` overrides both. Decoding sourceless binaries (2.1.358+, see
  below) needs no npm deps; re-decoding a source-bearing binary needs one `npm install` in that
  directory (babel/lebab/prettier power vendor-matching and deobfuscation only).
- Node 18+

## Usage

```bash
# From conduit repo root:

# Full run: detect version, decode if new, extract fingerprint, diff vs conduit
make verify-wire

# Re-use an existing decoded-<version>/ without running the decode pipeline again
make verify-wire-fast

# Force re-decode of the current claude version even if already archived
make verify-wire-fresh

# Diff a historical version against conduit (no binary needed)
node scripts/wire-check/run.mjs --against 1.0.126

# Different bun-demincer path
BUN_DEMINCER_DIR=/path/to/bun-demincer make verify-wire
```

## What it checks

| Field | Source | Conduit file |
|---|---|---|
| `version` | `VERSION` in macro object | `cmd/conduit/main.go` `var Version` |
| `cch` (billing block) | `cch=XXXXX;` in billing template | `internal/agent/systemprompt.go` `BillingHeader` |
| `sdk_package_version` | `@anthropic-ai/sdk` version (Stainless) | `internal/api/client.go` `SDKPackageVersion` |
| `anthropic-version` header | String literal in SDK | `internal/api/client.go` `AnthropicVersion` |
| `oauth_client_id` | `client_id` in OAuth config | `internal/auth/config.go` `ClientID` |
| `token_url` | OAuth token endpoint | `internal/auth/config.go` `TokenURL` |
| `claude_ai_authorize_url` | OAuth authorize endpoint | `internal/auth/config.go` `ClaudeAIAuthorizeURL` |
| `oauth_beta_header` | `oauth-YYYY-MM-DD` string | `internal/app/auth.go` `betaHeaders` |
| `stainless_runtime_version` | Node runtime version (dynamic) | `internal/api/client.go` (hardcoded) |
| `beta_registry` | Full CC beta catalog (1394.js) | `internal/app/auth.go` `betaHeaders` |
| `oauth_scopes` | Scope constants | `internal/auth/config.go` `ScopesAll` |
| `tools` | Tool definitions w/ `inputSchema` | `internal/tools/*/` directories |
| `discovered_headers` | Broad scan of `anthropic-*`, `x-anthropic-*`, `x-claude-*` literals | Baseline in `extract.mjs` `KNOWN_HEADERS` |

## Severity levels

- **CHANGED** — values differ; conduit must be updated before the next release
- **NEW** — present upstream, not in conduit; review and add if always-on
- **DIVERGED** — known intentional divergence (not an error)
- **OK** — values match

## Exit codes

- `0` — only OK and DIVERGED rows
- `1` — one or more CHANGED or NEW rows

## History

Each run archives the extracted fingerprint to `history/<version>/wire-fingerprint.json` and records binary metadata (sha256, mtime, path, `claude -v` output) to `history/<version>/source.json`. The `history/index.json` ledger lists all recorded versions in order.

These files are committed to the repo so version-to-version drift is visible in `git log --all -- scripts/wire-check/history/`.

## Bun bundle format

Claude Code's Bun build has changed shape mid-release: through 2.1.226 it was one monolithic
file with thousands of inlined CommonJS module wrappers; starting at 2.1.259 it's code-split
into ~1600 separate real ES modules (the entry is a thin bootstrap that `import`s the rest).
`decode.mjs` detects which shape the installed binary uses (from the module `loader`/`format`
fields in `extracted/manifest.json`) and picks the matching bun-demincer splitter —
`resplit.mjs` for the old monolithic shape, `resplit-esm.mjs` for the new code-split one. Both
produce the same `resplit/` directory shape, so nothing downstream (vendor classification,
deobfuscation) needs to know which one ran. See bun-demincer's README ("Module splitting") for
details if a future Bun/Claude Code release changes shape again.

Offsets in the module table are relative to the start of the data region, which is the
`byteCount` bytes immediately preceding the 32-byte offsets struct at `trailerOffset - 32`:
`dataStart = trailerOffset - 32 - byteCount`. A wrong base shifts every offset and makes the
module table parse as garbage; on 324MB binaries each module name clamps to ~273MB and
extraction demands a ~90GB heap.

## Sourceless binaries (2.1.358+)

Starting around 2.1.358 the Claude Code Bun build ships bytecode-only: every JS module
record has `contLen=0`; there is no readable JS source anywhere in the binary. The vendored
`extract.mjs` detects this and sets `sourceless: true` in `extracted/manifest.json`; instead of
JS source it carves the embedded string table: printable ASCII runs from the app data region,
written to `_bun-strings.js` (one string per line, ~11MB for 2.1.358). Strings are stored
without delimiters, so adjacent constants concatenate.

`decode.mjs` skips resplit / vendor-match / deobfuscate in this mode and copies the carve
straight to `decoded/`. `extract.mjs` then runs in string-table mode
(`extraction_mode: "string-table"` in the fingerprint):

| Field | String-table mode |
|---|---|
| `version`, `cch`, `oauth_beta_header`, `token_url`, `claude_ai_authorize_url` | extracted reliably |
| `oauth_client_id` | the UUID adjacent to `https://platform.claude.com/oauth` (the table holds many other UUIDs) |
| `beta_registry`, `discovered_headers` | best-effort; adjacent constants concatenate. `verify.mjs` downgrades their NEW rows to DIVERGED so the noise can't block the run; review manually |
| `tools`, `oauth_scopes`, `sdk_package_version`, `anthropic_version`, `stainless_runtime_version` | not extractable without JS source; `verify.mjs` falls back to a live capture for the version fields when one exists (see below) |

To get the full source-mode fingerprint again, decode a binary whose JS modules carry source
(every build through 2.1.357 does); the pipeline picks the mode automatically from the
manifest.

## Live captures

Static extraction cannot cover everything: `cch` exists only at runtime, and string-table
mode cannot extract the stainless versions or the beta set CC actually sends. A live
mitmproxy capture fills those gaps. The addon writes
`scripts/wire-check/history/<version>/live-capture.json`, and `verify.mjs` reads it when
diffing: observed header values stand in for fingerprint fields that are not
statically extractable, and the captured `anthropic-beta` list becomes the upstream beta
set (rows labeled "live capture").

```bash
mitmdump -p 8888 -s scripts/wire-check/capture.py

# second terminal, clean environment:
env -u CLAUDE_CONFIG_DIR -u CLAUDE_CODE_ENTRYPOINT -u CLAUDE_CODE_CHILD_SESSION \
  HTTPS_PROXY=http://127.0.0.1:8888 \
  NODE_EXTRA_CA_CERTS=~/.mitmproxy/mitmproxy-ca-cert.pem \
  /path/to/claude -p "say the word hello and nothing else"
```

Notes:

- **Use a clean environment.** Claude Code session variables leaking into the shell
  (`CLAUDE_CONFIG_DIR`, `CLAUDE_CODE_CHILD_SESSION`, and friends) produce a degraded
  capture: no billing block and three betas missing. Unset `CLAUDE_*` and `ANTHROPIC_*`
  first.
- **`NODE_EXTRA_CA_CERTS` is required**, not just `SSL_CERT_FILE`: the bun runtime
  verifies mitmproxy's CA against it.
- One capture per mitmdump run: the addon exits after the first `/v1/messages` request.
- The billing suffix is checkable against a capture:
  `SHA256(billingSalt + firstMsg[4,7,20] + version).slice(0,3)` must equal the captured
  `cc_version` suffix (`TestComputeBillingSuffix_MatchesLiveCapture` pins known versions).

## Adding a new anchor

Open `anchors.json` and add an entry:

```json
"my_field": {
  "description": "What this extracts",
  "anchor": "exact string that must appear in the file",
  "regex": "regex with a capturing group",
  "group": 1,
  "exclude_vendor": true
}
```

The `anchor` is used to narrow which files to scan before applying the regex (performance filter). Test with:

```bash
node --input-type=module << 'EOF'
import path from 'path';
import { runExtract } from './scripts/wire-check/extract.mjs';
const scriptDir = path.resolve('scripts/wire-check');
const fp = runExtract({
  decodedDir: path.resolve('scripts/wire-check/bun-demincer/decoded'),
  version: 'test',
  historyDir: path.join(scriptDir, 'history'),
  scriptDir,
  outPath: '/dev/null',
});
console.log('my_field:', fp.my_field);
EOF
```

## Known limitations

- **Tool names** are extracted heuristically (`name:` property in files with both `userFacingName` and `inputSchema`). Some internal names may appear; some real tools may be missed. Treat the tool diff as informational, not authoritative.
- **Beta list** comparison is registry-based: the extractor finds all betas CC _defines_, not the exact subset CC _sends_ for a default request (which depends on runtime feature flags). Always review NEW betas before adding — some are feature-gated.
- **Discovered headers** may include headers from CC's internal admin API or bridge code that conduit doesn't need. Review the list and add confirmed-benign entries to `KNOWN_HEADERS` in `extract.mjs`.
