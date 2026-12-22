#!/bin/bash
# Set APPLE_SIGNING_IDENTITY and NOTARY_PROFILE before running locally.
set -euo pipefail
: "${APPLE_SIGNING_IDENTITY:?Set a Developer ID Application identity}"
: "${NOTARY_PROFILE:?Set a notarytool keychain profile}"

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"
mkdir -p desktop/binaries
GOOS=darwin GOARCH=arm64 go build -o desktop/binaries/locald-aarch64-apple-darwin ./cmd/locald
GOOS=darwin GOARCH=amd64 go build -o desktop/binaries/locald-x86_64-apple-darwin ./cmd/locald
lipo -create desktop/binaries/locald-aarch64-apple-darwin desktop/binaries/locald-x86_64-apple-darwin -output desktop/binaries/locald-universal-apple-darwin
codesign --force --sign "$APPLE_SIGNING_IDENTITY" --options runtime --timestamp desktop/binaries/locald-universal-apple-darwin
codesign --verify --deep --strict desktop/binaries/locald-universal-apple-darwin
bash .github/check-developer-id.sh desktop/binaries/locald-universal-apple-darwin

# The disk image is notarized explicitly using the named profile.
unset APPLE_CERTIFICATE APPLE_CERTIFICATE_PASSWORD APPLE_API_KEY APPLE_API_ISSUER APPLE_API_KEY_PATH APPLE_ID APPLE_PASSWORD APPLE_TEAM_ID
cd desktop
cargo tauri icon icons/cardmaster.svg --output icons/generated
cargo tauri build --target universal-apple-darwin --bundles app,dmg
shopt -s nullglob
apps=(target/universal-apple-darwin/release/bundle/macos/*.app)
dmgs=(target/universal-apple-darwin/release/bundle/dmg/*.dmg)
[ "${#apps[@]}" -eq 1 ] && [ "${#dmgs[@]}" -eq 1 ]
codesign --verify --deep --strict "${apps[0]}"
bash "$root/.github/check-developer-id.sh" "${apps[0]}"
codesign --verify --deep --strict "${apps[0]}/Contents/MacOS/locald"
bash "$root/.github/check-developer-id.sh" "${apps[0]}/Contents/MacOS/locald"
codesign --verify --strict "${dmgs[0]}"
xcrun notarytool submit "${dmgs[0]}" --keychain-profile "$NOTARY_PROFILE" --wait --output-format json | python3 "$root/.github/check-notary-result.py"
xcrun stapler staple "${dmgs[0]}"
xcrun stapler validate "${dmgs[0]}"
printf '%s\n' "${dmgs[0]}"
