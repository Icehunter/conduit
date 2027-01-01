#!/usr/bin/env bash
# Build and notarize the first-party application and its bundled Go sidecar.
set -euo pipefail
cd "$(dirname "$0")/.."
identity='Developer ID Application: Ryan Wilson (HVY78N7EUW)'
profile=(--keychain-profile bedrock-notary)
if [[ -n ${CONDUIT_NOTARY_KEYCHAIN:-} ]]; then
  profile+=(--keychain "$CONDUIT_NOTARY_KEYCHAIN")
fi
app='src-tauri/target/release/bundle/macos/Conduit Code.app'
case ${1:-} in
  '') pnpm tauri build --ci --bundles app --no-sign -- --locked ;;
  --sign-only) ;; # CI builds before importing its signing key.
  *) echo 'Usage: release-macos.sh [--sign-only]' >&2; exit 2 ;;
esac
security find-identity -v -p codesigning | grep -F "$identity" >/dev/null
xcrun notarytool history "${profile[@]}" >/dev/null
# Sign inside out. Only Conduit's own executables are in this bundle.
sidecar="$app/Contents/MacOS/conduit"
for target in "$sidecar" "$app"; do
  codesign --force --timestamp --options runtime --sign "$identity" "$target"
  codesign --verify --strict --verbose=2 "$target"
  codesign -dv --verbose=4 "$target" 2>&1 | grep -F "Authority=$identity"
done
work="$(mktemp -d)"
trap 'rm -f "$work/Conduit.zip"; rmdir "$work"' EXIT
ditto -c -k --keepParent "$app" "$work/Conduit.zip"
xcrun notarytool submit "$work/Conduit.zip" "${profile[@]}" --wait
xcrun stapler staple "$app"
xcrun stapler validate "$app"
codesign --verify --deep --strict --verbose=2 "$app"
spctl --assess --type execute --verbose=4 "$app"
