#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
out="$1"
app="$out/MySQL MCP.app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources" "$out/AppIcon.iconset"
go build -trimpath -o "$out/mysql-readonly-mcp" .
xcrun swiftc -swift-version 5 -parse-as-library -target "$(uname -m)-apple-macosx14.0" -O \
  -module-cache-path "$out/swift-cache" macos/MySQLMCP.swift -o "$app/Contents/MacOS/MySQLMCP"
xcrun swiftc -module-cache-path "$out/swift-cache" macos/Icon.swift -o "$out/icon"
"$out/icon" "$out/AppIcon.iconset"
iconutil -c icns "$out/AppIcon.iconset" -o "$app/Contents/Resources/AppIcon.icns"
cp macos/Info.plist "$app/Contents/Info.plist"
plutil -lint "$app/Contents/Info.plist"
codesign --force --sign - "$app"
codesign --verify --strict "$app"
