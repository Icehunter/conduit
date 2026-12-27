#!/usr/bin/env node
/**
 * Phase 2: Diff wire fingerprint against conduit's pinned constants.
 *
 * Reads wire-fingerprint.json (produced by extract.mjs), extracts conduit's
 * pinned constants from Go source via line-level regex, and emits a colored
 * terminal diff grouped by severity.
 *
 * Severity:
 *   CHANGED  — values differ; conduit MUST be updated
 *   NEW      — present upstream, absent in conduit (review and add)
 *   DIVERGED — known intentional divergence (suppressed if noted in PARITY.md)
 *   OK       — values match
 *
 * Exit 0 if only OK / DIVERGED rows; exit 1 if CHANGED or NEW rows exist.
 */

import { readFileSync, existsSync, readdirSync, statSync } from "fs";
import path from "path";

// ── Reviewed betas ───────────────────────────────────────────────────────────

// Betas that appear in the upstream registry and that conduit deliberately does
// NOT send. Reported as DIVERGED with the reason rather than NEW, so a decision
// already made doesn't come back as an open question on every run. Only add an
// entry after tracing how upstream gates the beta — if it turns out to be
// always-on, it belongs in betaHeaders (internal/app/auth.go) instead.
const BETAS_DELIBERATELY_NOT_SENT = {
  "oidc-federation-2026-04-01":
    "intentional: scoped to the OIDC federation token exchange (grant_type=jwt-bearer with federation_rule_id/organization_id, upstream oidcFederationProvider). Conduit authenticates with the Max/Pro PKCE flow and never calls that path, so sending it on the messages API would be wrong.",
  "ccr-byoc-2025-07-29":
    "intentional: bring-your-own-cloud gate for Bedrock/Vertex customer-hosted deployments. Conduit only authenticates via Max/Pro OAuth and never exercises that path (COMPATIBILITY.md, 2.1.259 sync).",
  "mid-conversation-system-2026-04-07":
    "intentional: feature-gated mid-conversation system-prompt beta (behind an upstream flag, not adopted). Conduit does not send it; sending it would change the system-block shape the model expects.",
};

// Upstream tools conduit deliberately does not port. Reported as DIVERGED with
// the reason rather than NEW. Conduit's scope is the agent loop, tools,
// permissions, hooks, MCP, skills and plugins — Claude-product integrations
// (claude.ai Design/Projects/Artifacts, Cron, self-hosted runners, cloud
// memory, onboarding/feedback UI) are out of scope. Only add an entry after
// reading the upstream definition; a genuinely new coding tool belongs in
// internal/tools/ instead.
const TOOLS_DELIBERATELY_NOT_PORTED = {
  Artifact: "claude.ai Artifacts add-on (ARTIFACT_ADDON_TOOLS) — product integration",
  ClaudeDesign: "claude.ai/design project integration — product integration",
  DesignSync: "claude.ai/design sync — product integration",
  Projects: "claude.ai Projects — product integration",
  CronDelete: "remote scheduled-task (cron) management — Claude cloud feature",
  CronList: "remote scheduled-task (cron) management — Claude cloud feature",
  ScheduleWakeup: "remote scheduled-task wakeup — Claude cloud feature",
  Workflow: "remote workflow orchestration — Claude cloud feature",
  Monitor: "WebSocket monitor task for remote devices — Claude cloud feature",
  EndConversation: "remote/Claude-app conversation termination — not applicable to a local TUI",
  ListAgents: "remote agent registry listing — conduit uses in-process Task/team dispatch",
  PushNotification: "Claude mobile push — product integration",
  SendFile: "Claude app file transfer — product integration",
  SendUserFile: "Claude app file transfer — product integration",
  SendUserMessage: "Claude app cross-device messaging — product integration",
  SendFeedback: "in-product feedback submission — product integration",
  ShowOnboardingRolePicker: "CC onboarding UI — product integration",
  SuggestPluginInstall: "CC marketplace plugin suggestion UI — conduit's plugin flow is /plugins",
  SearchPlugins: "CC marketplace plugin search — conduit's plugin flow is /plugins",
  ReportFindings: "ultrareview/auto-mode findings reporter — Claude cloud feature",
  TestingPermission: "CC internal permission-system test fixture — not a real tool",
  RefreshMcpTools: "MCP tool-list refresh — conduit re-syncs MCP tools into the registry on every connect, reconnect, OAuth and add/remove (app.SyncMCPTools)",
  WaitForMcpServers: "MCP startup wait — conduit connects MCP servers in the background and the first prompt waits up to mcp.InitWaitBudget (10s) instead",
  ReadMcpResourceDirTool: "MCP resource directory listing — covered by ListMcpResources",
  memory_list: "Anthropic cloud memory store — conduit uses local memdir",
  memory_read: "Anthropic cloud memory store — conduit uses local memdir",
  memory_write: "Anthropic cloud memory store — conduit uses local memdir",
  self_hosted_runner_read_health: "SELF_HOSTED_RUNNER_TOOLS — enterprise runner ops",
  self_hosted_runner_read_metrics: "SELF_HOSTED_RUNNER_TOOLS — enterprise runner ops",
  self_hosted_runner_tail_log: "SELF_HOSTED_RUNNER_TOOLS — enterprise runner ops",
  AppifactRepl: "claude.ai Artifacts appifact SDK REPL (tengu_buzzing_lightning) — product integration",
  FetchInboxMessage: "Remote Control session-inbox relay — Claude cloud feature",
  GetTask: "background-shell task status (tengu_violin_rosin) — conduit's Bash has no run_in_background; TaskGet is the to-do list",
  PublishPlugin: "publish plugin to the claude.ai org library (tengu_copper_gazette) — product integration",
  SubagentHandback: "auto-mode sub-agent final-report handoff — conduit's Task returns the sub-agent's final text directly",
};

// Model IDs that appear in the binary's string table but are not current
// catalog entries: retired models and bare family aliases referenced by the
// bundled migration/deprecation docs. Conduit's builtin catalog deliberately
// keeps some retired models for provider-key recognition (allAnthropicModelIDs
// in internal/commands/builtin.go), so these are not "missing models".
const MODEL_IDS_LEGACY = new Set([
  "claude-opus-4",
  "claude-opus-4-0",
  "claude-opus-4-1",
  "claude-opus-4-1-20250805",
  "claude-opus-4-20250514",
  "claude-opus-3",
  "claude-opus-3-20240229",
  "claude-sonnet-4",
  "claude-sonnet-4-0",
  "claude-sonnet-4-20250514",
  "claude-sonnet-3",
  "claude-sonnet-3-20240229",
  "claude-sonnet-3-5",
  "claude-sonnet-3-5-20240620",
  "claude-sonnet-3-5-20241022",
  "claude-sonnet-3-7",
  "claude-sonnet-3-7-20250219",
  "claude-haiku-3",
  "claude-haiku-3-20240307",
  "claude-haiku-3-5",
  "claude-haiku-3-5-20241022",
]);

// ── ANSI helpers ─────────────────────────────────────────────────────────────

const isTTY = process.stdout.isTTY;
const c = {
  red: (s) => (isTTY ? `\x1b[31m${s}\x1b[0m` : s),
  yellow: (s) => (isTTY ? `\x1b[33m${s}\x1b[0m` : s),
  green: (s) => (isTTY ? `\x1b[32m${s}\x1b[0m` : s),
  dim: (s) => (isTTY ? `\x1b[2m${s}\x1b[0m` : s),
  bold: (s) => (isTTY ? `\x1b[1m${s}\x1b[0m` : s),
};

// ── Conduit source extraction ─────────────────────────────────────────────────

function readSource(p) {
  if (!existsSync(p)) throw new Error(`expected conduit source file not found: ${p}`);
  return readFileSync(p, "utf8");
}

function extractConduitConstants(conduitDir) {
  const mainGo = readSource(path.join(conduitDir, "cmd/conduit/main.go"));
  const systemPromptGo = readSource(path.join(conduitDir, "internal/agent/systemprompt.go"));
  const authGo = readSource(path.join(conduitDir, "internal/app/auth.go"));
  const clientGo = readSource(path.join(conduitDir, "internal/api/client.go"));
  const authConfigGo = readSource(path.join(conduitDir, "internal/auth/config.go"));
  const parityMd = existsSync(path.join(conduitDir, "PARITY.md"))
    ? readFileSync(path.join(conduitDir, "PARITY.md"), "utf8")
    : "";

  const version = mainGo.match(/var\s+Version\s*=\s*"([^"]+)"/)?.[1] ?? null;

  const billingHeader = systemPromptGo.match(/const\s+BillingHeader\s*=\s*"([^"]+)"/)?.[1] ?? null;
  const cch = billingHeader?.match(/cch=([0-9a-f]+)/)?.[1] ?? null;
  const billingHeaderVersion = billingHeader?.match(/cc_version=([\d.]+)/)?.[1] ?? null;
  const billingVersion = systemPromptGo.match(/BillingVersion\s*=\s*"([^"]+)"/)?.[1] ?? null;

  const betaBlockM = authGo.match(/betaHeaders\s*:=\s*\[\]string\{([^}]+)\}/s);
  const betaHeaders = betaBlockM
    ? [...betaBlockM[1].matchAll(/"([^"]+)"/g)].map((m) => m[1])
    : [];

  const sdkVersion = clientGo.match(/SDKPackageVersion\s*=\s*"([^"]+)"/)?.[1] ?? null;
  const anthropicVersion = clientGo.match(/AnthropicVersion\s*=\s*"([^"]+)"/)?.[1] ?? null;
  const stainlessRuntimeVersion =
    clientGo.match(/X-Stainless-Runtime-Version[^"]*"(v[\d.]+)"/)?.[1] ?? null;

  const clientId = authConfigGo.match(/ClientID:\s*"([^"]+)"/)?.[1] ?? null;
  const tokenUrl = authConfigGo.match(/TokenURL:\s*"([^"]+)"/)?.[1] ?? null;
  const claudeAIAuthorizeUrl =
    authConfigGo.match(/ClaudeAIAuthorizeURL:\s*"([^"]+)"/)?.[1] ?? null;

  const scopesAllM = authConfigGo.match(/ScopesAll\s*=\s*\[\]string\{([^}]+)\}/s);
  const scopesAll = scopesAllM
    ? [...scopesAllM[1].matchAll(/"([^"]+)"/g)].map((m) => m[1])
    : [];

  const extraHeadersM = authGo.match(/ExtraHeaders:\s*map\[string\]string\{([^}]+)\}/s);
  const extraHeaders = extraHeadersM
    ? [...extraHeadersM[1].matchAll(/"([^"]+)"\s*:/g)].map((m) => m[1])
    : [];

  // Tool names as sent on the wire: every `Name() string` method under
  // internal/tools/ that returns a string literal or a package-level const.
  const registeredTools = [];
  const toolsDir = path.join(conduitDir, "internal/tools");
  if (existsSync(toolsDir)) {
    const goFiles = [];
    const walk = (dir) => {
      for (const entry of readdirSync(dir)) {
        const full = path.join(dir, entry);
        if (statSync(full).isDirectory()) walk(full);
        else if (entry.endsWith(".go") && !entry.endsWith("_test.go")) goFiles.push(full);
      }
    };
    walk(toolsDir);
    const byPkg = new Map();
    for (const f of goFiles) {
      const pkg = path.dirname(f);
      if (!byPkg.has(pkg)) byPkg.set(pkg, []);
      byPkg.get(pkg).push(readFileSync(f, "utf8"));
    }
    const nameM = /func\s+\([^)]*\)\s+Name\(\)\s+string\s*\{\s*return\s+(?:"([^"]+)"|([A-Za-z_]\w*))\s*\}/g;
    for (const sources of byPkg.values()) {
      const consts = new Map();
      for (const src of sources) {
        for (const m of src.matchAll(/^\s*(?:const\s+)?([A-Za-z_]\w*)\s*=\s*"([^"]+)"\s*(?:\/\/.*)?$/gm)) {
          if (!consts.has(m[1])) consts.set(m[1], m[2]);
        }
      }
      for (const src of sources) {
        for (const m of src.matchAll(nameM)) {
          const n = m[1] ?? consts.get(m[2]);
          if (n && !registeredTools.includes(n)) registeredTools.push(n);
        }
      }
    }
    registeredTools.sort();
  }

  return {
    version,
    cch,
    billingHeader,
    billingHeaderVersion,
    billingVersion,
    betaHeaders,
    sdkVersion,
    anthropicVersion,
    stainlessRuntimeVersion,
    clientId,
    tokenUrl,
    claudeAIAuthorizeUrl,
    scopesAll,
    extraHeaders,
    registeredTools,
    parityMd,
  };
}

// ── Diff utilities ────────────────────────────────────────────────────────────

function formatVal(v) {
  if (v === null || v === undefined) return "(none)";
  if (Array.isArray(v)) return `[${v.join(", ")}]`;
  return String(v);
}

function makeRow(severity, field, upstream, conduit, note) {
  const tag = { CHANGED: c.red("CHANGED "), NEW: c.yellow("NEW     "), DIVERGED: c.dim("DIVERGED"), OK: c.green("OK      ") }[severity];
  const lines = [`${tag}  ${c.bold(field)}`, `          upstream: ${formatVal(upstream)}`, `          conduit:  ${formatVal(conduit)}`];
  if (note) lines.push(`          ${c.dim(note)}`);
  return { severity, line: lines.join("\n") };
}

function setDiff(a, b) {
  const setA = new Set(a);
  const setB = new Set(b);
  return {
    onlyInA: [...setA].filter((x) => !setB.has(x)),
    onlyInB: [...setB].filter((x) => !setA.has(x)),
  };
}

// ── Report ────────────────────────────────────────────────────────────────────

export function runVerify(opts) {
  const { fingerprintPath, conduitDir } = opts;

  if (!existsSync(fingerprintPath)) {
    throw new Error(`wire-fingerprint.json not found: ${fingerprintPath}\nRun 'make verify-wire' first.`);
  }

  const fp = JSON.parse(readFileSync(fingerprintPath, "utf8"));
  const co = extractConduitConstants(conduitDir);

  // Live capture (history/<version>/live-capture.json) is observed wire data:
  // the exact headers the real CLI sent. When the fingerprint can't extract a
  // field statically (string-table mode), the capture supplies the upstream
  // value so the comparison stays real.
  const capturePath = path.join(path.dirname(fingerprintPath), "history", fp.version, "live-capture.json");
  let capture = null;
  if (existsSync(capturePath)) {
    try {
      capture = JSON.parse(readFileSync(capturePath, "utf8"));
    } catch {
      capture = null;
    }
  }
  const capHeader = (name) => {
    if (!capture?.headers_sent) return null;
    const entry = Object.entries(capture.headers_sent).find(([k]) => k.toLowerCase() === name);
    return entry ? entry[1] : null;
  };
  const rows = [];

  // Version.
  rows.push(
    fp.version === co.version
      ? makeRow("OK", "version", fp.version, co.version)
      : makeRow("CHANGED", "version", fp.version, co.version, "update var Version in cmd/conduit/main.go"),
  );

  // Billing-header cc_version. The API validates it against the User-Agent
  // version and 400s every request on drift — the 2.1.259 sync bumped Version
  // but missed this constant and broke all requests until live-tested.
  rows.push(
    fp.version === co.billingVersion && co.billingHeaderVersion === co.billingVersion
      ? makeRow("OK", "billing cc_version", fp.version, co.billingVersion)
      : makeRow("CHANGED", "billing cc_version", fp.version, `BillingVersion=${co.billingVersion} BillingHeader=${co.billingHeaderVersion}`, "update BillingVersion and the BillingHeader literal in internal/agent/systemprompt.go"),
  );

  // cch (billing block): not reproducible — the real CLI substitutes the
  // source literal "00000" natively with a per-request value whose inputs
  // aren't visible in the decoded JS. API accepts "00000" from conduit.
  if (fp.cch === "<<bun-macro>>") {
    rows.push(makeRow("DIVERGED", "cch (billing header)", "<<not reproducible — per-request native substitution>>", co.cch, "run via mitmproxy to observe real values; see COMPATIBILITY.md 2.1.266 entry"));
  } else {
    rows.push(
      fp.cch === co.cch
        ? makeRow("OK", "cch (billing header)", fp.cch, co.cch)
        : makeRow("CHANGED", "cch (billing header)", fp.cch, co.cch, "update const BillingHeader in internal/agent/systemprompt.go"),
    );
  }

  // SDK package version. Not extractable from sourceless binaries
  // (extraction_mode=string-table); a live capture of the same version
  // supplies the observed header instead. Missing from both sources is "not
  // observed", not a drift, so treat it as OK rather than a false CHANGED.
  const capSdk = capHeader("x-stainless-package-version");
  const sdkUpstream = fp.sdk_package_version ?? capSdk;
  rows.push(
    !sdkUpstream || sdkUpstream === co.sdkVersion
      ? makeRow("OK", "sdk_package_version", sdkUpstream, co.sdkVersion,
        sdkUpstream ? "live capture (observed header)"
          : fp.extraction_mode === "string-table" ? "not extractable without JS source" : undefined)
      : makeRow("CHANGED", "sdk_package_version", sdkUpstream, co.sdkVersion, "update SDKPackageVersion in internal/api/client.go"),
  );

  // anthropic-version header (capture fallback as above).
  const capAnthropicVersion = capHeader("anthropic-version");
  const anthropicUpstream = fp.anthropic_version ?? capAnthropicVersion;
  rows.push(
    !anthropicUpstream || anthropicUpstream === co.anthropicVersion
      ? makeRow("OK", "anthropic-version", anthropicUpstream, co.anthropicVersion, anthropicUpstream ? "live capture (observed header)" : undefined)
      : makeRow("CHANGED", "anthropic-version", anthropicUpstream, co.anthropicVersion, "update AnthropicVersion in internal/api/client.go"),
  );

  // Stainless runtime version (upstream uses process.version at runtime; conduit pins a literal).
  if (fp.stainless_runtime_version === "<<runtime:process.version>>") {
    rows.push(makeRow("DIVERGED", "stainless_runtime_version", "<<runtime>>", co.stainlessRuntimeVersion, "upstream reads process.version at runtime; conduit pins v22.0.0 (Bun node-compat version)"));
  } else {
    const capStainless = capHeader("x-stainless-runtime-version");
    const stainlessUpstream = fp.stainless_runtime_version ?? capStainless;
    rows.push(
      !stainlessUpstream || stainlessUpstream === co.stainlessRuntimeVersion
        ? makeRow("OK", "stainless_runtime_version", stainlessUpstream, co.stainlessRuntimeVersion, stainlessUpstream ? "live capture (observed header)" : undefined)
        : makeRow("CHANGED", "stainless_runtime_version", stainlessUpstream, co.stainlessRuntimeVersion, "update X-Stainless-Runtime-Version in internal/api/client.go"),
    );
  }

  // OAuth client ID.
  rows.push(
    !fp.client_id || fp.client_id === co.clientId
      ? makeRow("OK", "oauth_client_id", fp.client_id, co.clientId)
      : makeRow("CHANGED", "oauth_client_id", fp.client_id, co.clientId, "update ClientID in internal/auth/config.go"),
  );

  // Token URL.
  rows.push(
    !fp.token_url || fp.token_url === co.tokenUrl
      ? makeRow("OK", "token_url", fp.token_url, co.tokenUrl)
      : makeRow("CHANGED", "token_url", fp.token_url, co.tokenUrl, "update TokenURL in internal/auth/config.go"),
  );

  // Claude.ai authorize URL — conduit intentionally skips the claude.com/cai attribution
  // bounce (goes direct to claude.ai/oauth/authorize). Documented in internal/auth/config.go.
  // Mark DIVERGED unconditionally when upstream uses the cai bounce and conduit doesn't.
  if (fp.claude_ai_authorize_url?.includes("claude.com/cai") && co.claudeAIAuthorizeUrl?.includes("claude.ai/oauth/authorize")) {
    rows.push(makeRow("DIVERGED", "claude_ai_authorize_url", fp.claude_ai_authorize_url, co.claudeAIAuthorizeUrl, "intentional: conduit skips claude.com/cai attribution bounce (documented in internal/auth/config.go)"));
  } else if (fp.claude_ai_authorize_url && fp.claude_ai_authorize_url !== co.claudeAIAuthorizeUrl) {
    rows.push(makeRow("CHANGED", "claude_ai_authorize_url", fp.claude_ai_authorize_url, co.claudeAIAuthorizeUrl, "update ClaudeAIAuthorizeURL in internal/auth/config.go"));
  } else {
    rows.push(makeRow("OK", "claude_ai_authorize_url", fp.claude_ai_authorize_url, co.claudeAIAuthorizeUrl));
  }

  // OAuth beta header.
  const upstreamOAuthBeta = fp.oauth_beta_header;
  const conduitOAuthBeta = co.betaHeaders.find((b) => b.startsWith("oauth-")) ?? null;
  rows.push(
    upstreamOAuthBeta === conduitOAuthBeta
      ? makeRow("OK", "oauth_beta_header", upstreamOAuthBeta, conduitOAuthBeta)
      : makeRow("CHANGED", "oauth_beta_header", upstreamOAuthBeta, conduitOAuthBeta, "update betaHeaders in internal/app/auth.go"),
  );

  // Betas upstream vs conduit's sent list. A live capture carries the exact
  // anthropic-beta header CC sent, which beats the string-table extraction
  // (noisy concatenation) when present; otherwise fall back to the extracted
  // registry.
  const capBetaHdr = capHeader("anthropic-beta");
  const captureBetas = capBetaHdr ? capBetaHdr.split(",").map((b) => b.trim()).filter(Boolean) : null;
  const betaFromCapture = Boolean(captureBetas?.length);
  const betaSource = betaFromCapture ? captureBetas : fp.beta_registry;
  if (betaSource?.length) {
    const { onlyInA: allNewUpstream, onlyInB: removedFromRegistry } = setDiff(betaSource, co.betaHeaders);
    const reviewed = allNewUpstream.filter((b) => b in BETAS_DELIBERATELY_NOT_SENT);
    const newUpstream = allNewUpstream.filter((b) => !(b in BETAS_DELIBERATELY_NOT_SENT));
    if (newUpstream.length) {
      const stringMode = !betaFromCapture && fp.extraction_mode === "string-table";
      rows.push(makeRow(
        stringMode ? "DIVERGED" : "NEW",
        betaFromCapture ? "betas CC sends (not sent by conduit)" : "betas in upstream registry (not sent by conduit)",
        newUpstream,
        [],
        stringMode
          ? "string-table mode: beta extraction is noisy (delimiter-less constants concatenate); review manually, or re-decode a source-bearing binary for a clean registry"
          : "review: some are feature-gated; add always-on ones to betaHeaders in internal/app/auth.go",
      ));
    }
    for (const b of reviewed) {
      rows.push(makeRow("DIVERGED", `beta not adopted: ${b}`, [b], [], BETAS_DELIBERATELY_NOT_SENT[b]));
    }
    if (removedFromRegistry.length) {
      // Conduit sends betas the comparison source doesn't show. From a
      // capture that means the captured request shape didn't carry them
      // (model gating, or a stale conduit beta); from the extracted registry
      // it usually means the regex missed them. Either way, not blocking.
      rows.push(makeRow(
        "DIVERGED",
        betaFromCapture
          ? "betas sent by conduit (not in CC's captured request)"
          : "betas sent by conduit (not in upstream extracted registry)",
        removedFromRegistry,
        [],
        betaFromCapture
          ? "capture is one request shape (default model, plain main request); check whether these are model-gated or stale before removing"
          : "conduit sends feature-enabling betas not found by extractor; verify periodically via mitmproxy capture",
      ));
    }
    if (!newUpstream.length && !removedFromRegistry.length) {
      rows.push(makeRow("OK", "beta_registry overlap",
        betaFromCapture ? `${betaSource.length} sent by CC (live capture)` : `${betaSource.length} upstream`,
        `${co.betaHeaders.length} sent by conduit`));
    }
  }

  // OAuth scopes.
  if (fp.oauth_scopes?.length && co.scopesAll.length) {
    const { onlyInA: newScopes, onlyInB: removed } = setDiff(fp.oauth_scopes, co.scopesAll);
    if (newScopes.length) rows.push(makeRow("NEW", "oauth_scopes (upstream only)", newScopes, [], "update ScopesAll in internal/auth/config.go"));
    if (removed.length) rows.push(makeRow("CHANGED", "oauth_scopes (conduit only)", [], removed));
    if (!newScopes.length && !removed.length) rows.push(makeRow("OK", "oauth_scopes", fp.oauth_scopes, co.scopesAll));
  }

  // Model catalog drift: model IDs embedded in the binary vs conduit's
  // builtin catalog. Catches a new generation before anyone notices the
  // picker is stale.
  if (fp.model_ids?.length) {
    const builtinGo = readSource(path.join(conduitDir, "internal", "catalog", "builtin.go"));
    const builtinIds = new Set([...builtinGo.matchAll(/ID:\s*"(claude-[^"]+)"/g)].map((m) => m[1]));
    const stripDate = (id) => id.replace(/-\d{8}$/, "");
    const known = (id) =>
      builtinIds.has(id) ||
      builtinIds.has(stripDate(id)) ||
      MODEL_IDS_LEGACY.has(id) ||
      MODEL_IDS_LEGACY.has(stripDate(id));
    const unknown = fp.model_ids.filter((id) => !known(id));
    if (unknown.length) {
      rows.push(makeRow(
        "NEW",
        "model IDs in binary not in conduit catalog",
        unknown,
        [],
        "new generation? add to internal/catalog/builtin.go and internal/api/cost.go, then update Default/Fast/resolveModelName/accountModelNames",
      ));
    } else {
      rows.push(makeRow("OK", "model catalog", `${fp.model_ids.length} model IDs in binary`, `${builtinIds.size} in conduit catalog`));
    }
  }

  // Tool registry. Upstream API names vs conduit's Name() literals.
  // KNOWN_TOOL_ALIASES maps upstream names that conduit implements under a
  // different wire name.
  const KNOWN_TOOL_ALIASES = {
    Agent: "Task",                       // internal/tools/agenttool/ — conduit kept the pre-2.1.x name
    Skill: "SkillTool",                  // internal/tools/skilltool/
    PowerShell: "Shell",                 // Windows shell tool; registered instead of Bash on windows
    ListMcpResourcesTool: "ListMcpResources", // internal/tools/mcpresourcetool/
    ReadMcpResourceTool: "ReadMcpResource",   // internal/tools/mcpresourcetool/
    mcp: "(mcp__<server>__<tool> dynamic registration)", // upstream MCP pass-through alias → internal/mcp
  };
  if (fp.tools?.length && co.registeredTools.length) {
    const conduitSet = new Set(co.registeredTools);
    const { onlyInA: newTools } = setDiff(fp.tools, co.registeredTools);
    const aliased = newTools.filter((t) => t in KNOWN_TOOL_ALIASES && (KNOWN_TOOL_ALIASES[t].startsWith("(") || conduitSet.has(KNOWN_TOOL_ALIASES[t])));
    const notPorted = newTools.filter((t) => !aliased.includes(t) && t in TOOLS_DELIBERATELY_NOT_PORTED);
    const genuinelyNew = newTools.filter((t) => !aliased.includes(t) && !notPorted.includes(t));
    if (aliased.length) {
      rows.push(makeRow("DIVERGED", "tools handled under different conduit names", aliased, aliased.map((t) => KNOWN_TOOL_ALIASES[t]), "implemented in conduit under a different wire name — see KNOWN_TOOL_ALIASES"));
    }
    for (const t of notPorted) {
      rows.push(makeRow("DIVERGED", `tool not ported: ${t}`, [t], [], TOOLS_DELIBERATELY_NOT_PORTED[t]));
    }
    if (genuinelyNew.length) {
      rows.push(makeRow("NEW", "tools (upstream only)", genuinelyNew, [], "new tools detected upstream — read the definition in bun-demincer/decoded; port it or add to TOOLS_DELIBERATELY_NOT_PORTED with a reason"));
    }
    if (!genuinelyNew.length) {
      rows.push(makeRow("OK", "tool_registry", `${fp.tools.length} upstream`, `${co.registeredTools.length} in conduit; ${aliased.length} aliased, ${notPorted.length} not ported`));
    }
  }

  // Discovered headers — broad scan for new header strings not in baseline.
  if (fp.discovered_headers?.length) {
    const stringMode = fp.extraction_mode === "string-table";
    rows.push(makeRow(
      stringMode ? "DIVERGED" : "NEW",
      "discovered headers (not in baseline)",
      fp.discovered_headers,
      [],
      stringMode
        ? "string-table mode: header extraction is noisy (delimiter-less constants concatenate); review manually"
        : "potential new headers found by a broad scan; review each and add benign ones to KNOWN_HEADERS in extract.mjs",
    ));
  }

  // Render.
  const changed = rows.filter((r) => r.severity === "CHANGED");
  const newItems = rows.filter((r) => r.severity === "NEW");
  const diverged = rows.filter((r) => r.severity === "DIVERGED");
  const ok = rows.filter((r) => r.severity === "OK");

  process.stdout.write(
    `\n${c.bold("Wire fingerprint diff")}  upstream=${fp.binary_version ?? "unknown"}  conduit=${co.version ?? "unknown"}\n` +
    `extracted: ${fp.extracted_at ?? "unknown"}\n\n`,
  );

  for (const r of [...changed, ...newItems, ...diverged, ...ok]) {
    process.stdout.write(r.line + "\n");
  }

  process.stdout.write(
    `\n${c.bold("Summary")}  ${c.red(`${changed.length} CHANGED`)}  ${c.yellow(`${newItems.length} NEW`)}  ${c.dim(`${diverged.length} DIVERGED`)}  ${c.green(`${ok.length} OK`)}\n\n`,
  );

  return changed.length + newItems.length > 0 ? 1 : 0;
}
