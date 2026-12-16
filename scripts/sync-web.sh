#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
(cd web && npm ci && npm run build)
rm -rf internal/webui/dist
mkdir -p internal/webui/dist
cp -a web/dist/. internal/webui/dist/
printf 'Synced web/dist into internal/webui/dist for go:embed.\n'
