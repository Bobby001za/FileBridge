#!/usr/bin/env bash
# Builds dist/SpaceBridgeLink.exe and, when an Android SDK is installed, dist/SpaceBridgeLink.apk.
# Needs Go 1.24+; the Android app also needs JDK 17+, Gradle 8.9+ and ANDROID_HOME.
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p dist android/app/src/main/jniLibs/arm64-v8a
(cd core
 go test ./engine
 [ -f cmd/filebridge/rsrc_windows_amd64.syso ] || go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json --out cmd/filebridge/rsrc --arch amd64
 GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui" -o ../dist/SpaceBridgeLink.exe ./cmd/filebridge
 GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o ../android/app/src/main/jniLibs/arm64-v8a/libfilebridge.so ./cmd/filebridge)
if [ -n "${ANDROID_HOME:-}" ]; then
  (cd android && gradle --no-daemon -q assembleRelease)
  cp android/app/build/outputs/apk/release/app-release*.apk dist/SpaceBridgeLink.apk
else
  echo "ANDROID_HOME is not set: skipped the Android app."
fi
ls -l dist
