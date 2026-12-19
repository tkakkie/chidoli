#!/usr/bin/env bash
# Usage: scripts/check-version.sh <version> --before-review|--before-acceptance
set -euo pipefail
tool=$("$(dirname "$0")/build-tool.sh")
exec "$tool" check-version "$@"
