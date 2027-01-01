#!/usr/bin/env bash
# Check the same set of archives and checksums a user would download.
set -euo pipefail
version=$(python3 scripts/version.py check)
jq -e --arg v "$version" '.version == $v and .tag == ("v" + $v)' dist/metadata.json
test -s dist/homebrew/Formula/conduit.rb
test -s dist/scoop/bucket/conduit.json
test -s "dist/winget/manifests/i/Icehunter/conduit/$version/Icehunter.conduit.yaml"

# Six desktops, five CLI archives (universal macOS), five SBOMs and source.
desktop=bin/release-desktop
grep '  Conduit-Code_' dist/checksums.txt | diff - "$desktop/desktop-checksums.txt"
test "$(wc -l < dist/checksums.txt)" -eq 17
for archive in conduit_{darwin_all,linux_amd64,linux_arm64}.tar.gz conduit_windows_{amd64,arm64}.zip; do
  for file in "$archive" "$archive.sbom.json"; do
    cut -c67- dist/checksums.txt | grep -Fxq "$file"
    test -s "dist/$file"
  done
done
cut -c67- dist/checksums.txt | grep -Fxq "conduit_${version}_source.tar.gz"
test "$(tar -xOf "dist/conduit_${version}_source.tar.gz" VERSION)" = "$version"
cp "$desktop"/Conduit-Code_* dist/
(cd dist && shasum -a 256 -c checksums.txt)
tar -xzf dist/conduit_darwin_all.tar.gz -C dist conduit
codesign --verify --strict --check-notarization dist/conduit
dist/conduit version | grep -F "conduit $version ("
