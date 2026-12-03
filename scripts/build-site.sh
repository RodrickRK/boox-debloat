#!/bin/sh
# Builds the web version into site/: the page from web/, the app's rules
# compiled to WebAssembly, and the WebUSB bridge (webusb/).
#   scripts/build-site.sh [version]
set -eu
cd "$(dirname "$0")/.."
VERSION="${1:-dev}"
OUT=site

rm -rf "$OUT"
mkdir -p "$OUT"
cp -R web/. "$OUT"/
GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o "$OUT/boox.wasm" .

cd webusb
[ -d node_modules ] || npm ci --no-audit --no-fund
mkdir -p build
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" build/
npx esbuild src/web.js --bundle --format=iife --target=chrome100 --minify --log-level=warning --outfile="../$OUT/web.js"
cd ..

# The page loads web.js, which starts the WebAssembly server, then app.js.
sed 's|<script src="app.js"></script>|<script src="web.js"></script>|' web/index.html > "$OUT/index.html"
grep -q 'src="web.js"' "$OUT/index.html"
echo "Built $OUT/ ($VERSION)"
