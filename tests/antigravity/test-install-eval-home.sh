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
export AGY_STUB_LOG="$TMP/agy.log"
AGY_ENV_LOG="$TMP/agy.env"
# The installer scrubs the environment, so the stub's log paths are baked in.
cat > "$TMP/bin/agy" <<STUB
#!/usr/bin/env bash
echo "HOME=\$HOME args: \$*" >> "$AGY_STUB_LOG"
env > "$AGY_ENV_LOG"
STUB
chmod +x "$TMP/bin/agy"
export PATH="$TMP/bin:$PATH"

echo "test-install-eval-home: checking installer"

H="$TMP/home"
S="$H/.gemini/antigravity-cli/settings.json"
mkdir -p "$(dirname "$S")"
echo '{"trustedWorkspaces":{"/w":true}}' > "$S"
DECOY="$TMP/decoy"; mkdir "$DECOY"

ANTIGRAVITY_APP_DATA_DIR="$DECOY" ANTIGRAVITY_CONVERSATION_ID=x CALLER_UNRELATED=leak \
  bash "$INSTALL" "$H" /opt/engine/bin/eng >/dev/null
grep -q "HOME=$(realpath "$H") .* plugin install $REPO_ROOT\$" "$AGY_STUB_LOG" \
  || fail "agy plugin install not invoked with the eval home and fork root"
# scrubbed environment: only HOME, PATH (and LANG/TERM when set) reach agy
! grep -q '^ANTIGRAVITY_' "$AGY_ENV_LOG" || fail "ANTIGRAVITY_* vars leaked to agy"
! grep -q '^CALLER_UNRELATED=' "$AGY_ENV_LOG" || fail "caller variable leaked to agy"
! grep -q '^AGY_STUB_LOG=' "$AGY_ENV_LOG" || fail "exported caller variable leaked to agy"
extra="$(cut -d= -f1 "$AGY_ENV_LOG" | grep -vxE 'HOME|PATH|LANG|TERM|PWD|SHLVL|_' || true)"
[ -z "$extra" ] || fail "unexpected vars reached agy: $extra"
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

# settings mode: a private 0600 file stays 0600 under umask 022, and a new file is 0600
chmod 600 "$S"
(umask 022; bash "$INSTALL" "$H" /opt/engine/bin/eng >/dev/null)
[ "$(stat -c %a "$S")" = 600 ] || fail "pre-existing 0600 settings widened to $(stat -c %a "$S")"
H2="$TMP/home2"
(umask 022; bash "$INSTALL" "$H2" /opt/engine/bin/eng >/dev/null)
[ "$(stat -c %a "$H2/.gemini/antigravity-cli/settings.json")" = 600 ] \
  || fail "new settings file is not 0600"

# a planted predictable temp-name link is not followed
OUTSIDE="$TMP/outside.json"; echo 'outside' > "$OUTSIDE"
ln -s "$OUTSIDE" "$S.tmp"
bash "$INSTALL" "$H" /opt/engine/bin/eng >/dev/null
[ "$(cat "$OUTSIDE")" = outside ] || fail "planted .tmp link was followed"
[ -L "$S.tmp" ] || fail "planted .tmp link was replaced"
[ ! -L "$S" ] || fail "settings.json became a link"
rm "$S.tmp"

# symlinked components inside the eval home are refused; nothing is written, agy not run
refuse_case() {  # <label> <home>
  local before; before="$(wc -l < "$AGY_STUB_LOG")"
  if bash "$INSTALL" "$2" /opt/engine/bin/eng >/dev/null 2>"$TMP/err"; then
    fail "accepted symlinked $1"
  fi
  grep -q 'refusing' "$TMP/err" || fail "no refusal message for symlinked $1"
  [ "$(wc -l < "$AGY_STUB_LOG")" = "$before" ] || fail "agy ran despite symlinked $1"
}
EXT="$TMP/ext"; mkdir -p "$EXT/antigravity-cli"
echo '{"x":1}' > "$EXT/antigravity-cli/settings.json"
snapshot() { (cd "$EXT" && find . -printf '%p %s %T@\n' | sort); }
ext_before="$(snapshot)"

HL="$TMP/hl1"; mkdir -p "$HL"; ln -s "$EXT" "$HL/.gemini"
refuse_case .gemini "$HL"
HL="$TMP/hl2"; mkdir -p "$HL/.gemini"; ln -s "$EXT/antigravity-cli" "$HL/.gemini/antigravity-cli"
refuse_case antigravity-cli "$HL"
HL="$TMP/hl3"; mkdir -p "$HL/.gemini/antigravity-cli"
ln -s "$EXT/antigravity-cli/settings.json" "$HL/.gemini/antigravity-cli/settings.json"
refuse_case settings.json "$HL"
# an in-home link is refused too (no symlink component at all)
HL="$TMP/hl4"; mkdir -p "$HL/real/antigravity-cli"; ln -s real "$HL/.gemini"
refuse_case "in-home .gemini" "$HL"
[ ! -e "$HL/real/antigravity-cli/settings.json" ] || fail "wrote through in-home link"

# a FIFO at settings.json is refused promptly (no hang), agy not run, nothing written
HF="$TMP/hfifo"; mkdir -p "$HF/.gemini/antigravity-cli"
mkfifo "$HF/.gemini/antigravity-cli/settings.json"
before="$(wc -l < "$AGY_STUB_LOG")"
rc=0; timeout 10 bash "$INSTALL" "$HF" /opt/engine/bin/eng >/dev/null 2>"$TMP/err" || rc=$?
[ "$rc" != 124 ] || fail "installer hung on a FIFO settings.json"
[ "$rc" != 0 ] || fail "accepted a FIFO settings.json"
grep -q 'refusing' "$TMP/err" || fail "no refusal message for FIFO settings.json"
[ "$(wc -l < "$AGY_STUB_LOG")" = "$before" ] || fail "agy ran despite FIFO settings.json"
[ -p "$HF/.gemini/antigravity-cli/settings.json" ] || fail "FIFO settings.json was replaced"
[ "$(ls -A "$HF/.gemini/antigravity-cli")" = settings.json ] || fail "files written beside FIFO"

[ "$(snapshot)" = "$ext_before" ] || fail "symlink target outside the eval home was modified"

echo "PASS: installer layout, merge, idempotence, --allow-all, scrubbed env, 0600 mode, no-follow temp, symlink confinement, FIFO refusal, real-HOME refusal"
