"""Require an accepted response before stapling a release."""
import json
import sys

try:
    response = json.load(sys.stdin)
    accepted = isinstance(response, dict) and response.get("status") == "Accepted"
except (ValueError, OSError):
    accepted = False

if not accepted:
    sys.exit("Apple notarization did not return Accepted")
