#!/bin/bash
set -euo pipefail

if ! details="$(codesign -dvv "$1" 2>&1)"; then
  echo "Could not inspect signature: $1" >&2
  exit 1
fi
if ! printf '%s\n' "$details" | grep -Eq '^Authority=Developer ID Application: .+'; then
  echo "Expected Developer ID Application authority: $1" >&2
  exit 1
fi
if ! printf '%s\n' "$details" | grep -Fxq 'TeamIdentifier=6VSGV745RU'; then
  echo "Expected team 6VSGV745RU: $1" >&2
  exit 1
fi
