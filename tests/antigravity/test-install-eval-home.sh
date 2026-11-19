#!/usr/bin/env bash
# Test install-eval-home.sh with a stub agy (the real agy is never run).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
INSTALL="$SCRIPT_DIR/install-eval-home.sh"

fail() { echo "FAIL: $*" >&2; exit 1; }

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/bin"
cat > "$TMP/bin/agy" <<'STUB'
#!/usr/bin/env bash
echo "HOME=$HOME $*" >> "$AGY_STUB_LOG"
STUB
chmod +x "$TMP/bin/agy"
export AGY_STUB_LOG="$TMP/agy.log"
export PATH="$TMP/bin:$PATH"

echo "test-install-eval-home: checking installer"

H="$TMP/home"
S="$H/.gemini/antigravity-cli/settings.json"
mkdir -p "$(dirname "$S")"
echo '{"trustedWorkspaces":{"/w":true}}' > "$S"

bash "$INSTALL" "$H" /opt/engine/bin/eng >/dev/null
grep -q "HOME=$(realpath "$H") plugin install $REPO_ROOT\$" "$AGY_STUB_LOG" \
  || fail "agy plugin install not invoked with the eval home and fork root"
[ "$(jq -r .agentMode "$S")" = "" ] && jq -e 'has("agentMode")' "$S" >/dev/null \
  || fail "agentMode not set to empty string"
jq -e '.trustedWorkspaces["/w"] == true' "$S" >/dev/null || fail "trustedWorkspaces not preserved"
jq -e '.permissions.allow == ["command(/opt/engine/bin/eng)"]' "$S" >/dev/null \
  || fail "allow rule missing"

# idempotence
bash "$INSTALL" "$H" /opt/engine/bin/eng >/dev/null
jq -e '.permissions.allow | length == 1' "$S" >/dev/null || fail "rule duplicated on re-run"

# --allow-all adds command(*)
bash "$INSTALL" "$H" /opt/engine/bin/eng --allow-all >/dev/null
jq -e '.permissions.allow | index("command(*)") != null and index("command(/opt/engine/bin/eng)") != null' "$S" >/dev/null \
  || fail "--allow-all rule missing"

# no credential files created
[ -z "$(find "$H" -name '*oauth*' 2>/dev/null)" ] || fail "credential-like file present"

# real $HOME refusal (direct and via symlink)
HOME="$TMP/home" bash "$INSTALL" "$TMP/home" x >/dev/null 2>&1 && fail "accepted the real HOME"
ln -s "$TMP/home" "$TMP/homelink"
HOME="$TMP/home" bash "$INSTALL" "$TMP/homelink" x >/dev/null 2>&1 && fail "accepted symlink to the real HOME"

echo "PASS: installer layout, merge, idempotence, --allow-all, real-HOME refusal"
