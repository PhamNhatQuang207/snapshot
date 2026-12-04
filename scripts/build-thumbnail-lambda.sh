#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../lambdas/thumbnail"
mkdir -p dist
rm -f dist/bootstrap dist/thumbnail.zip
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags lambda.norpc -trimpath -ldflags="-s -w" -o dist/bootstrap ./cmd/lambda
if command -v zip >/dev/null 2>&1; then
  (cd dist && zip -q -9 thumbnail.zip bootstrap)
else
  python3 -c 'import zipfile; z = zipfile.ZipFile("dist/thumbnail.zip", "w", zipfile.ZIP_DEFLATED); z.write("dist/bootstrap", "bootstrap"); z.close()'
fi
rm -f dist/bootstrap
echo "built lambdas/thumbnail/dist/thumbnail.zip"
