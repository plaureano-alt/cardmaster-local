#!/bin/bash
set -euo pipefail

target="$1"

check_signature() {
  local details
  if ! details="$(codesign "$@" -dvv "$target" 2>&1)"; then
    echo "Could not inspect signature ($*): $target" >&2
    exit 1
  fi
  if ! printf '%s\n' "$details" | grep -Eq '^Authority=Developer ID Application: .+'; then
    echo "Expected Developer ID Application authority ($*): $target" >&2
    exit 1
  fi
  if ! printf '%s\n' "$details" | grep -Fxq 'TeamIdentifier=6VSGV745RU'; then
    echo "Expected team 6VSGV745RU ($*): $target" >&2
    exit 1
  fi
}

check_signature
macho="$target"
if [[ "$target" == *.app && -d "$target" ]]; then
  if command -v plutil >/dev/null 2>&1; then
    executable="$(plutil -extract CFBundleExecutable raw -o - "$target/Contents/Info.plist" 2>/dev/null || true)"
  else
    executable="$(python3 -c 'import plistlib, sys; v = plistlib.load(open(sys.argv[1], "rb")).get("CFBundleExecutable"); sys.exit(1) if not isinstance(v, str) else print(v)' "$target/Contents/Info.plist" 2>/dev/null || true)"
  fi
  if [ -z "$executable" ]; then
    echo "Could not identify app executable: $target" >&2
    exit 1
  fi
  case "$executable" in
    ''|.|..|*/*) echo "Invalid app executable: $target" >&2; exit 1 ;;
  esac
  macho="$target/Contents/MacOS/$executable"
fi
if ! architectures="$(lipo -archs "$macho" 2>/dev/null)"; then
  echo "Could not inspect architectures: $macho" >&2
  exit 1
fi
set -f
IFS=$' \t\n'
count=0
for arch in $architectures; do
  case "$arch" in
    *[!a-zA-Z0-9_]*) echo "Invalid architecture: $arch" >&2; exit 1 ;;
  esac
  count=$((count + 1))
  check_signature --arch "$arch"
done
if [ "$count" -eq 0 ]; then
  echo "No architectures found: $macho" >&2
  exit 1
fi
