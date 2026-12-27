# Conduit rack sessions

The optional native store runs over authenticated HTTP through a loopback SSH forward to port 17480. The Arcane claude-agent-sessions stack hosts the endpoint at /v1/conduit. Conduit owns separate PostgreSQL tables keyed by project and session ID. Claude's file service and any filesystem exports are outside this path. Execution stays on the client.

## Opt in

The default is local. To use the service, provision the SSH forward and a private token file at `~/.config/conduit-rack/token`. Set `"sessionStorage": "postgresql"` in the user profile `~/.conduit/conduit.json` (or the chosen CONDUIT_CONFIG_DIR). Restart Conduit. Use `"local"` or omit the field for local storage. Switching modes does not copy sessions. Missing credentials or connection failures in PostgreSQL mode never enable the local store.

The server incrementally indexes committed messages. New messages may take a few seconds to appear. The project picker searches text literally with up to 200 hits. The agent tool supports PostgreSQL web search syntax, recent sessions, project and date filters, exclusions and scrolling. It returns up to 50 windows. The client never opens a local SQLite index in PostgreSQL mode.

## Migration

1. Check the rack endpoint and SSH forward. Keep clients closed for the final comparison. Run python3 -B scripts/rack/migrate.py with Python 3.11 or newer and the existing tunnel credential. This imports project-level session JSONL files and verifies SHA-256 on readback. Repeating the command checks existing IDs without overwriting them. A changed source or subsequent live append requires reconciliation.
2. Test the built client in an empty home with .config/conduit-rack/token provisioned. Set sessionStorage in the test profile too. Missing or invalid credentials in that directory fail closed. Use scripts/rack/probe.go with a project path and ID to compare native message digests between homes. A local probe requires the original file to be present.
3. Run the views command in scripts/rack/views with absolute original paths for large files. It tests the native message conversion before publishing a compact restart view on the server. The original stream remains authoritative. Only smaller projections under 64 MiB are eligible. The server streams later entries after the projection and bypasses it after reset or compaction.
4. Verify the picker, --continue, --resume and an append across process restarts before enabling the real profile. Disable the old shared-memory LaunchAgent at cutover. Subsequent visible messages enter the rack memory queue on commit. Retain the old files as a point-in-time fallback.

## Operational limits

No offline transcript spool exists. Keep the UI open on save errors. Restore the tunnel before continuing. Local prompt history, pasted image persistence, summary files, and tool-output spill files are disabled in rack mode. Hindsight and Honcho remain available for indexed memory. Explicit user exports and project workflow journals are separate from session storage. Existing local archives do not receive new messages.
