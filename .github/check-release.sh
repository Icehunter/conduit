#!/usr/bin/env bash
set -euo pipefail

version=$(python3 scripts/version.py check)
case "$GITHUB_EVENT_NAME:$GITHUB_REF" in
  workflow_dispatch:refs/heads/main) ;;
  "push:refs/tags/v$version")
    # Reject a moved tag when a workflow is rerun.
    test "$(git rev-parse "$GITHUB_REF^{commit}")" = "$(git rev-parse HEAD)"
    ;;
  *) echo "Expected a manual rehearsal on main or a push of v$version" >&2; exit 1 ;;
esac
git merge-base --is-ancestor HEAD refs/remotes/origin/main || {
  echo "Release commit must be on main" >&2
  exit 1
}
