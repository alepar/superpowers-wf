# Shared helper of the stub skills root (sourced by every stub script; the real
# root has no such file). Not a script of any skill.
#
# stub_begin NAME: if STUB_EXIT_<NAME> is set (NAME upper-cased, "-" to "_"),
# exit with that code, printing a line to stderr when it is non-zero. This is
# how a test reaches each exit code a script documents.
stub_begin() {
  local var="STUB_EXIT_$(printf '%s' "$1" | tr 'a-z-' 'A-Z_')"
  local code="${!var:-}"
  [ -n "$code" ] || return 0
  [ "$code" = 0 ] || echo "stub $1: forced exit $code" >&2
  exit "$code"
}

# stub_need_file PATH: exit 2 with a stderr line when PATH is not a file, as the
# real scripts do for an input file they read. A missing input is how a missing
# producer stays visible: the stub must not paper over it.
stub_need_file() {
  [ -f "${1:-}" ] || { echo "no such file: ${1:-}" >&2; exit 2; }
}
