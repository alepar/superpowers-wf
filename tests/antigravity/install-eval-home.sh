#!/usr/bin/env bash
# Lay out an agy eval home: install this repo as an agy plugin and merge Default
# agent mode plus a command allow rule into the CLI settings file.
#
# usage: install-eval-home.sh <home> <engine binary> [--allow-all]
#
# The settings path <home>/.gemini/antigravity-cli/settings.json matches the
# records root default pinned to probe FINDINGS q4 (engine side: sw-sj5.6.3).
# Never reads, prints or copies credentials; refuses the invoking user's real $HOME.
set -euo pipefail

usage() { echo "usage: $0 <home> <engine binary> [--allow-all]" >&2; exit 2; }

[ $# -ge 2 ] && [ $# -le 3 ] || usage
HOME_ARG="$1"; ENGINE="$2"; ALLOW_ALL=0
if [ $# -eq 3 ]; then [ "$3" = "--allow-all" ] || usage; ALLOW_ALL=1; fi

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

[ -n "$ENGINE" ] || { echo "empty <engine binary>" >&2; exit 2; }

TARGET="$(realpath -m -- "$HOME_ARG")"
REAL_HOME="${HOME:-$(getent passwd "$(id -u)" | cut -d: -f6)}"
REAL="$(realpath -m -- "$REAL_HOME")"
if [ "$TARGET" = "$REAL" ]; then
  echo "refusing: <home> is the real \$HOME ($REAL)" >&2
  exit 1
fi
mkdir -p -- "$TARGET"

# Clear every ANTIGRAVITY_* variable (e.g. ANTIGRAVITY_APP_DATA_DIR, the records
# root when set) so agy cannot be pointed at real data outside the eval home.
UNSET=()
while IFS= read -r v; do UNSET+=(-u "$v"); done < <(compgen -e | grep '^ANTIGRAVITY_' || true)
env "${UNSET[@]}" HOME="$TARGET" agy plugin install "$REPO_ROOT"

if [ "$ALLOW_ALL" = 1 ]; then RULE='command(*)'; else RULE="command($ENGINE)"; fi

SETTINGS_DIR="$TARGET/.gemini/antigravity-cli"
mkdir -p -- "$SETTINGS_DIR"
python3 - "$SETTINGS_DIR/settings.json" "$RULE" <<'PY'
import json, os, sys
path, rule = sys.argv[1], sys.argv[2]
data = {}
if os.path.exists(path):
    with open(path) as f:
        text = f.read().strip()
    if text:
        try:
            data = json.loads(text)
        except json.JSONDecodeError as e:
            sys.exit("settings.json is not valid JSON: %s" % e)
data["agentMode"] = ""
perms = data.setdefault("permissions", {})
allow = perms.setdefault("allow", [])
if rule not in allow:
    allow.append(rule)
tmp = path + ".tmp"
with open(tmp, "w") as f:
    json.dump(data, f, indent=2)
    f.write("\n")
os.replace(tmp, path)
PY
echo "eval home ready: $TARGET (allow $RULE)"
