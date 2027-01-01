#!/usr/bin/env bash
# Inspect exactly the extracted deb payload. No base image or registry push.
set -euo pipefail
payload=${1:?path to extracted deb}
arch=${2:-$(dpkg --print-architecture)}
case $arch in amd64|arm64) ;; *) exit 1 ;; esac
work=$(mktemp -d)
tag="conduit-scan:$(basename "$work")"
cleanup() {
  docker image rm "$tag" >/dev/null 2>&1 || true
  rm -f "$work/image.tar" "$work/report.json"
  rmdir "$work"
}
trap cleanup EXIT
# GitHub's classic Docker image store cannot export a Buildx tarball directly.
tar -C "$payload" -cf - . | docker import --platform "linux/$arch" - "$tag"
docker save -o "$work/image.tar" "$tag"
trivy image --scanners vuln --list-all-pkgs --input "$work/image.tar" \
  --format json --output "$work/report.json"
jq -e 'any(.Results[]?; .Type == "gobinary" and (.Target | endswith("usr/bin/conduit")) and (.Packages | length > 0))' \
  "$work/report.json" >/dev/null || { echo 'Trivy did not inventory the Go sidecar' >&2; exit 1; }
jq '.Results[] | {Target, packages: (.Packages | length), vulnerabilities: [.Vulnerabilities[]?.VulnerabilityID]}' "$work/report.json"
jq -e 'all(.Results[]; (.Vulnerabilities | length) == 0)' "$work/report.json" >/dev/null
