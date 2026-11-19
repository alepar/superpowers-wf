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
echo "HOME=$HOME ADD=<${ANTIGRAVITY_APP_DATA_DIR-}> CID=<${ANTIGRAVITY_CONVERSATION_ID-}> $*" >> "$AGY_STUB_LOG"
STUB
chmod +x "$TMP/bin/agy"
export AGY_STUB_LOG="$TMP/agy.log"
export PATH="$TMP/bin:$PATH"

echo "test-install-eval-home: checking installer"

H="$TMP/home"
S="$H/.gemini/antigravity-cli/settings.json"
mkdir -p "$(dirname "$S")"
echo '{"trustedWorkspaces":{"/w":true}}' > "$S"
DECOY="$TMP/decoy"; mkdir "$DECOY"

ANTIGRAVITY_APP_DATA_DIR="$DECOY" ANTIGRAVITY_CONVERSATION_ID=x \
  bash "$INSTALL" "$H" /opt/engine/bin/eng >/dev/null
grep -q "HOME=$(realpath "$H") .* plugin install $REPO_ROOT\$" "$AGY_STUB_LOG" \
  || fail "agy plugin install not invoked with the eval home and fork root"
grep -q 'ADD=<> CID=<>' "$AGY_STUB_LOG" || fail "ANTIGRAVITY_* vars leaked to agy"
[ -z "$(ls -A "$DECOY")" ] || fail "decoy dir touched"
jq -e '.agentMode == ""' "$S" >/dev/null || fail "agentMode not set to empty string"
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

# only the settings file exists in the eval home (no credentials or extras)
[ "$(cd "$H" && find . -type f | sort)" = "./.gemini/antigravity-cli/settings.json" ] \
  || fail "unexpected files in eval home"

# real $HOME refusal (direct and via symlink): message on stderr, agy not run
ln -s "$TMP/home" "$TMP/homelink"
for arg in "$TMP/home" "$TMP/homelink"; do
  before="$(wc -l < "$AGY_STUB_LOG")"
  if HOME="$TMP/home" bash "$INSTALL" "$arg" x >/dev/null 2>"$TMP/err"; then
    fail "accepted the real HOME via $arg"
  fi
  grep -q 'refusing' "$TMP/err" || fail "no refusal message for $arg"
  [ "$(wc -l < "$AGY_STUB_LOG")" = "$before" ] || fail "agy ran despite refusal for $arg"
done

echo "PASS: installer layout, merge, idempotence, --allow-all, env isolation, real-HOME refusal"
