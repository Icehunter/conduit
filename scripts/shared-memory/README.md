# Shared project memory on macOS

For [rack sessions](../rack/README.md), leave this scanner off. The rack enqueues committed messages directly. This watcher is for the original file store only.

This optional integration sends visible saved chat text to a private rack running the Conduit memory endpoint in claude-agent-sessions. It works across provider changes because it reads Conduit session records. It does not move or replace the Conduit session store.

1. Configure Hindsight and Honcho in the user MCP configuration. Use the Hindsight coding-agent stdio server with HINDSIGHT_MCP_HARNESS=conduit and the same Git project bank rules as the other CLIs. Point the Honcho HTTP client at the shared coding workspace. Configure the human peer in the rack worker and MCP settings consistently. Keep tokens out of this repo.
2. Configure the authenticated loopback tunnel on port 17480 and its token file at ~/.config/claude-rack/token. Create ~/.config/conduit-memory/config.json with {"aliases":{}}. Run python3 -B scripts/shared-memory/scan.py to inspect the bank mapping. Set aliases for missing project directories by mapping their sanitized names to coding-agent::project. Custom Hindsight overrides must also be mapped here.
3. Only after approving export of existing and future chats, run python3 -B scripts/shared-memory/install.py with Python 3.11 or newer. It installs a user skill and a launch agent that checks file signatures every 30 seconds. Restart Conduit to load the MCP servers. To stop the watcher, run launchctl bootout gui/$(id -u)/com.conduit.shared-memory.

The watcher reads top-level UUID transcripts. It skips imported Claude records already present on the rack, copied compaction tails, tool blocks and inline file attachments. Pattern-based redaction cannot guarantee removal of all secrets in text. Changed sessions are reread and submitted as compressed snapshots. Checkpoints contain file signatures, IDs, banks and counts. Unresolved directories, incomplete lines and failed uploads retry on a later pass. Check ~/.config/conduit-memory/sync.log for failures.

The rack checks independent Honcho and Hindsight checkpoints. Search is tool-driven, with no blocking recall hook. Memory extraction can lag behind accepted messages. The current endpoint accepts under 2 MiB compressed and up to 16 MiB expanded per session.

Run tests from this directory with python3 -B -m unittest.
