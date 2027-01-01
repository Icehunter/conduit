#!/usr/bin/env bash
set -euo pipefail
version=0.77.0
case $(uname -m) in
  x86_64) cpu=64bit; sha=c9504e6ff8184b91e8e7266c84ad8538f76347f1e5488e07cb083855883cd9a6 ;;
  aarch64) cpu=ARM64; sha=fd74c0251b136a68532f1cdbe38c3a52c2da1b4f11b0b81f643babfbc36ca595 ;;
  *) exit 1 ;;
esac
cd "${RUNNER_TEMP:?}"
curl -fsSL --retry 3 "https://github.com/aquasecurity/trivy/releases/download/v$version/trivy_${version}_Linux-$cpu.tar.gz" -o trivy.tar.gz
echo "$sha  trivy.tar.gz" | sha256sum -c -
mkdir -p trivy-bin
tar -xzf trivy.tar.gz -C trivy-bin trivy
echo "$PWD/trivy-bin" >> "$GITHUB_PATH"
