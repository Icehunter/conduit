#!/usr/bin/env bash
# Only for GitHub-hosted, disposable macOS runners.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_OS:-} == macOS ]]
case "${GITHUB_EVENT_NAME:-}:${GITHUB_REF:-}" in
  workflow_dispatch:refs/heads/main) ;;
  "push:refs/tags/v$(cat "$(dirname "$0")/../../../VERSION")") ;;
  *) echo "Refusing to sign an unexpected ref" >&2; exit 1 ;;
esac
umask 077
work=$(mktemp -d "$RUNNER_TEMP/conduit-sign.XXXXXXXX")
keychain="$work/signing.keychain-db"
password=$(uuidgen)
cleanup() {
  security delete-keychain "$keychain" || true
  rm -f "$work/sign.p12" "$work/AuthKey.p8"
  rmdir "$work"
}
trap cleanup EXIT
printf %s "${MACOS_CERT_P12:?}" | base64 -D > "$work/sign.p12"
printf %s "${NOTARY_KEY_P8:?}" | base64 -D > "$work/AuthKey.p8"
security create-keychain -p "$password" "$keychain"
security set-keychain-settings -lut 7200 "$keychain"
security unlock-keychain -p "$password" "$keychain"
security import "$work/sign.p12" -k "$keychain" -P "${MACOS_CERT_PASSWORD:?}" -T /usr/bin/codesign
security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$password" "$keychain" >/dev/null
security list-keychains -d user -s "$keychain" "$HOME/Library/Keychains/login.keychain-db"
xcrun notarytool store-credentials bedrock-notary --keychain "$keychain" \
  --key "$work/AuthKey.p8" --key-id "${NOTARY_KEY_ID:?}" --issuer "${NOTARY_ISSUER_ID:?}"
rm -f "$work/sign.p12" "$work/AuthKey.p8"
unset MACOS_CERT_P12 MACOS_CERT_PASSWORD NOTARY_KEY_P8 NOTARY_KEY_ID NOTARY_ISSUER_ID
umask 022
export CONDUIT_NOTARY_KEYCHAIN="$keychain"
if [[ $# -eq 1 ]]; then
  bash .github/sign-cli.sh "$1" false
else
  bash "$(dirname "$0")/release-macos.sh" --sign-only
fi
