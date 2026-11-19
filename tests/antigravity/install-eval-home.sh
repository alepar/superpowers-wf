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

SETTINGS_REL=(.gemini .gemini/antigravity-cli .gemini/antigravity-cli/settings.json)

# Refuse when any path inside the eval home is a symlink, is not a plain
# directory / regular file (FIFO, socket, device), or resolves outside the home.
check_confined() {
  local rel p r
  for rel in "${SETTINGS_REL[@]}"; do
    p="$TARGET/$rel"
    if [ -L "$p" ]; then
      echo "refusing: $p is a symlink" >&2; exit 1
    fi
    if [ -e "$p" ]; then
      if [ "$rel" = "${SETTINGS_REL[-1]}" ]; then
        [ -f "$p" ] || { echo "refusing: $p is not a regular file" >&2; exit 1; }
      else
        [ -d "$p" ] || { echo "refusing: $p is not a directory" >&2; exit 1; }
      fi
      r="$(realpath -- "$p")"
      case "$r" in
        "$TARGET"/*) ;;
        *) echo "refusing: $p resolves outside the eval home ($r)" >&2; exit 1 ;;
      esac
    fi
  done
}
check_confined

# Scrubbed environment: only HOME, PATH and locale/terminal basics reach agy, so
# no ANTIGRAVITY_* variable (e.g. ANTIGRAVITY_APP_DATA_DIR, the records root) or
# other caller state can point it at real data outside the eval home.
AGY_ENV=(HOME="$TARGET" PATH="$PATH")
for v in LANG TERM; do
  if [ -n "${!v:-}" ]; then AGY_ENV+=("$v=${!v}"); fi
done
env -i "${AGY_ENV[@]}" agy plugin install "$REPO_ROOT"

check_confined

if [ "$ALLOW_ALL" = 1 ]; then RULE='command(*)'; else RULE="command($ENGINE)"; fi

# The write walks the home by directory fds with O_NOFOLLOW (no link is ever
# followed), reads the old settings, writes a fresh O_EXCL 0600 temp file in the
# same directory and renames it over settings.json. The result is never wider
# than 0600 and keeps a more restrictive original mode.
python3 - "$TARGET" "$RULE" <<'PY'
import json, os, secrets, stat, sys
home, rule = sys.argv[1], sys.argv[2]
DIRF = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW

def opendir(parent, name):
    try:
        os.mkdir(name, 0o700, dir_fd=parent)
    except FileExistsError:
        pass
    try:
        return os.open(name, DIRF, dir_fd=parent)
    except OSError as e:
        sys.exit("refusing: %s is not a plain directory: %s" % (name, e))

top = os.open(home, DIRF)
gem = opendir(top, ".gemini")
cfg = opendir(gem, "antigravity-cli")

name = "settings.json"
data, mode = {}, 0o600
try:
    fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=cfg)
except FileNotFoundError:
    fd = None
except OSError as e:
    sys.exit("refusing: settings.json is not a regular file: %s" % e)
if fd is not None:
    st = os.fstat(fd)
    if not stat.S_ISREG(st.st_mode):
        sys.exit("refusing: settings.json is not a regular file")
    mode = stat.S_IMODE(st.st_mode) & 0o600
    with os.fdopen(fd) as f:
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

tmp = ".settings.json.%s" % secrets.token_hex(8)
fd = os.open(tmp, os.O_CREAT | os.O_EXCL | os.O_WRONLY | os.O_NOFOLLOW, 0o600, dir_fd=cfg)
try:
    os.fchmod(fd, mode)
    with os.fdopen(fd, "w") as f:
        json.dump(data, f, indent=2)
        f.write("\n")
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, name, src_dir_fd=cfg, dst_dir_fd=cfg)
except BaseException:
    try:
        os.unlink(tmp, dir_fd=cfg)
    except OSError:
        pass
    raise
PY
echo "eval home ready: $TARGET (allow $RULE)"
