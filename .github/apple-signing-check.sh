#!/bin/bash
set -eu

case "${1:-}" in
  direct)
    names=(APPLE_CERTIFICATE APPLE_CERTIFICATE_PASSWORD APPLE_SIGNING_IDENTITY APPLE_API_KEY APPLE_API_ISSUER APPLE_API_KEY_P8)
    ;;
  store)
    names=(APPLE_DISTRIBUTION_CERTIFICATE APPLE_DISTRIBUTION_CERTIFICATE_PASSWORD APPLE_STORE_INSTALLER_CERTIFICATE APPLE_STORE_INSTALLER_CERTIFICATE_PASSWORD APPLE_STORE_MACOS_PROFILE APPLE_STORE_IOS_PROFILE)
    ;;
  *)
    echo "Unknown Apple signing mode" >&2
    exit 1
    ;;
esac

count=0
for name in "${names[@]}"; do
  if [ -n "${!name:-}" ]; then count=$((count + 1)); fi
done
if [ "$count" -eq "${#names[@]}" ]; then
  echo "enabled=true"
elif [ "$count" -ne 0 ]; then
  echo "Incomplete Apple $1 signing configuration" >&2
  exit 1
elif [[ "${GITHUB_REF:-}" == refs/tags/* ]]; then
  if [ "$1" = direct ]; then
    echo "Tag releases require macOS Developer ID signing & notarization" >&2
  else
    echo "Tag releases require Apple Store signing" >&2
  fi
  exit 1
else
  echo "enabled=false"
fi
