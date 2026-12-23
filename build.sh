#!/bin/bash
# Builds Screech for Windows and Mac from any machine with Go installed.
# macOS signing happens only when this runs on a Mac.
set -euo pipefail
cd "$(dirname "$0")"
V=1.0.0
rm -rf dist; mkdir -p dist/Screech.app/Contents/{MacOS,Resources}
go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo -64 -o resource_windows_amd64.syso versioninfo.json
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui -X main.version=$V" -o dist/Screech.exe .
for a in arm64 amd64; do CGO_ENABLED=0 GOOS=darwin GOARCH=$a go build -trimpath -ldflags "-s -w -X main.version=$V" -o dist/mac-$a .; done
go run github.com/randall77/makefat dist/Screech.app/Contents/MacOS/Screech dist/mac-arm64 dist/mac-amd64
rm dist/mac-*
cp mac/Info.plist dist/Screech.app/Contents/; cp mac/icon.icns dist/Screech.app/Contents/Resources/
chmod +x dist/Screech.app/Contents/MacOS/Screech
if command -v codesign >/dev/null; then codesign --force --deep -s - dist/Screech.app; fi
(cd dist && zip -qry Screech-Mac.zip Screech.app)
ls -la dist
