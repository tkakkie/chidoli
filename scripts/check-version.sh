#!/usr/bin/env bash
# Usage: scripts/check-version.sh <version> --before-review|--before-acceptance
# Exit status 0 means every check passed, 1 a failed check,
# 2 a usage error or a tool that cannot be built.
set -euo pipefail
tool=$("$(dirname "$0")/build-tool.sh") || exit 2
exec "$tool" check-version "$@"
