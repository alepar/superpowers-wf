#!/usr/bin/env bash
# Test: Session environment
# Verifies the plugin exports each bash command's session and a task
# subagent's parent session (OPENCODE_SESSION_ID, OPENCODE_PARENT_SESSION_ID).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

echo "=== Test: Session environment ==="

source "$SCRIPT_DIR/setup.sh"
trap cleanup_test_env EXIT

node "$SCRIPT_DIR/test-session-env.mjs" "$SUPERPOWERS_PLUGIN_FILE"
