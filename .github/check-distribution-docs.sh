#!/bin/bash
set -eu

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
resources="$1"
attribution="$2"
cmp "$root/LICENSE" "$resources/LICENSE"
cmp "$root/client/assets/cards/ATTRIBUTION.md" "$resources/$attribution"
