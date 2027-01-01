#!/usr/bin/env bash
# GoReleaser universal binary post-hook. Raw command line tools cannot be stapled.
set -euo pipefail
binary=$1
if [[ $2 == true ]]; then exit 0; fi # Local snapshot
identity='Developer ID Application: Ryan Wilson (HVY78N7EUW)'
profile=(--keychain-profile bedrock-notary)
if [[ ${GITHUB_ACTIONS:-} == true && -z ${CONDUIT_NOTARY_KEYCHAIN:-} ]]; then
  exec bash apps/desktop/scripts/ci-macos.sh "$binary"
fi
if [[ -n ${CONDUIT_NOTARY_KEYCHAIN:-} ]]; then
  profile+=(--keychain "$CONDUIT_NOTARY_KEYCHAIN")
fi
archs=$(xcrun lipo -archs "$binary")
[[ $archs == 'x86_64 arm64' || $archs == 'arm64 x86_64' ]]
codesign --force --timestamp --options runtime --sign "$identity" "$binary"
codesign --verify --strict "$binary"
codesign -dv --verbose=4 "$binary" 2>&1 | grep -F "Authority=$identity"
work=$(mktemp -d)
trap 'rm -f "$work/cli.zip"; rmdir "$work"' EXIT
ditto -c -k --keepParent "$binary" "$work/cli.zip"
xcrun notarytool submit "$work/cli.zip" "${profile[@]}" --wait --output-format json |
  jq -e '.status == "Accepted"'
codesign --verify --strict --check-notarization "$binary"
