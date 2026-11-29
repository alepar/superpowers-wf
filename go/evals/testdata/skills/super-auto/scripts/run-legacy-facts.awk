# The legacy reader of run.md (sw-y7pu slice 6c): the facts of a run written before the run
# record (no run.json, no format.json "run" marker), in the form run-record.mjs facts prints for a
# run that keeps one. It is the one reader of run.md text: report-status runs it with awk alone
# (it must run with only bash and awk on PATH), and run-record.mjs facts runs it for a run without
# the record.
#
# A field written twice takes its FIRST line (readRunField and every first-line reader agreed;
# report-status took the last before 6c2). Top-level `name: value` fields; the flags line's k=v
# pairs; the codeBuckets block's `  key: value` lines (a list bucket's ids split on commas, none
# and - meaning empty); the parked block's `- <source> · <kind> · <text>[ · resolves-on: sweep]`
# items.
#
# It is also the one parser of the free-text values the engine still writes as text (sw-y7pu 6c3):
# run-record.mjs runs it over a writer's value and keeps the typed fact it prints in run.json, so a
# run that keeps the record and one that does not give the readers the same typed facts:
#   exit <kind> <detail>                         roastCodeExit: `<kind>` or `<kind> (<detail>)`
#   capped <code|design> <round> <stopped> <report>
#                                                roastCodeCapped / roastDesignCapped: round from a
#                                                capped-round-N marker (else empty); stopped 1/0 for
#                                                design (its last part starts "stopped"), empty for
#                                                code; the report is the second part
#   cappedkey <code|design> <key>                one per finding key or bare id of the first part
#   review <verdict> <text>                      verdict clean, ready, not-ready, not-run, none, other
#   sweep <status> <passed> <failed> <errors> <sha> <text>
#                                                status pass, fail, deferred, invalid, unavailable or
#                                                unknown; counts and sha empty when the text has none
function trim(s) { sub(/^[ \t]+/, "", s); sub(/[ \t\r]+$/, "", s); return s }
function exitfact(v,   i, k, d) {
  k = v; d = ""
  if (v ~ / \(.*\)$/) { i = index(v, " ("); k = substr(v, 1, i - 1); d = substr(v, i + 2); d = substr(d, 1, length(d) - 1) }
  print "exit\t" k "\t" d
}
# cappedfact: the keys of the first part split only on `, [` / `, rN [` (a key may hold commas);
# a part without brackets holds bare ids, split on commas. The capped-round-N marker the engine
# writes in place of keys names the round.
function cappedfact(loop, v,   n, p, first, round, stopped, s, k, ids, j, m) {
  n = split(v, p, / · /)
  first = trim(p[1]); round = ""; stopped = ""
  if (loop == "design") stopped = (n >= 2 && trim(p[n]) ~ /^stopped/) ? 1 : 0
  m = 0
  if (first != "" && tolower(first) != "none" && first != "-") {
    if (index(first, "[") == 0) {
      j = split(first, ids, ",")
      for (k = 1; k <= j; k++) { s = trim(ids[k]); if (s ~ /^capped-round-[0-9]+$/) round = substr(s, 14); else if (s != "") key[++m] = s }
    } else {
      s = first; sub(/^(r[0-9]+ )?/, "", s)
      while (match(s, /,[ \t]*(r[0-9]+ )?\[/)) { k = trim(substr(s, 1, RSTART - 1)); if (k != "") key[++m] = k; s = substr(s, RSTART + RLENGTH - 1) }
      s = trim(s); if (s != "") key[++m] = s
    }
  }
  print "capped\t" loop "\t" round "\t" stopped "\t" (n >= 2 ? trim(p[2]) : "")
  for (k = 1; k <= m; k++) print "cappedkey\t" loop "\t" key[k]
}
function reviewfact(v,   d) {
  d = v == "CLEAN" ? "clean" : v ~ /^ready( |$)/ ? "ready" : v ~ /^not[ -]ready( |$)/ ? "not-ready" : v == "not-run" ? "not-run" : v == "none" || v == "" ? "none" : "other"
  print "review\t" d "\t" v
}
# sweepfact: report-status's sweep rules, read once. A failing signal (a non-zero failed or errors
# count, or FAIL, DEFERRED, INVALID or UNAVAILABLE) is not a pass; a pass is the text
# `<N> passed, <N> failed, <N> errors`; the stamp is `@ <sha>`, seven or more hex digits.
function sweepfact(v,   st, pa, fa, er, sha, t) {
  pa = ""; fa = ""; er = ""; sha = ""
  if (match(v, /(^|[^0-9])[0-9]+ passed/)) { t = substr(v, RSTART, RLENGTH); gsub(/[^0-9]/, "", t); pa = t + 0 }
  if (match(v, /(^|[^0-9])[0-9]+ failed/)) { t = substr(v, RSTART, RLENGTH); gsub(/[^0-9]/, "", t); fa = t + 0 }
  if (match(v, /(^|[^0-9])[0-9]+ errors/)) { t = substr(v, RSTART, RLENGTH); gsub(/[^0-9]/, "", t); er = t + 0 }
  if (match(v, /@[ \t]*[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]+/)) { sha = substr(v, RSTART + 1, RLENGTH - 1); sub(/^[ \t]+/, "", sha) }
  if (v ~ /UNAVAILABLE/) st = "unavailable"
  else if (v ~ /INVALID/) st = "invalid"
  else if (v ~ /(^|[^0-9])0*[1-9][0-9]* (failed|errors)/ || v ~ /FAIL/) st = "fail"
  else if (v ~ /DEFERRED/) st = "deferred"
  else if (v ~ /(^|[^0-9])[0-9]+ passed, 0+ failed, 0+ errors/) st = "pass"
  else st = "unknown"
  print "sweep\t" st "\t" pa "\t" fa "\t" er "\t" sha "\t" v
}
{ sub(/\r$/, "") }
/^[^ \t-]/ { block = "" }
/^[A-Za-z][A-Za-z0-9-]*:/ {
  name = substr($0, 1, index($0, ":") - 1); value = trim(substr($0, length(name) + 2))
  if (name == "codeBuckets") { block = "cb"; if (!(name in seen)) print "buckets"; seen[name] = 1; next }
  if (name == "parked") { block = "parked"; next }
  if (name in seen) next
  seen[name] = 1
  if (name == "flags") {
    n = split(value, f, /[ \t]+/)
    for (i = 1; i <= n; i++) if (split(f[i], kv, "=") == 2) print "flag\t" kv[1] "\t" kv[2]
    next
  }
  if (name == "phase") {
    skipped = (value ~ /[ \t]*\(skipped\)$/)
    sub(/[ \t]*\(skipped\)$/, "", value)
    print "phase\t" value "\t" (skipped ? 1 : 0)
    next
  }
  if (name == "roastCodeExit") { exitfact(value); next }
  if (name == "roastCodeCapped") { cappedfact("code", value); next }
  if (name == "roastDesignCapped") { cappedfact("design", value); next }
  print "field\t" name "\t" value
  next
}
block == "parked" && /^[ \t]*- / {
  n = split($0, p, / · /)
  res = (n > 3 && trim(p[n]) ~ /^resolves-on:[ \t]*sweep$/)
  if (res) n--
  text = p[3]
  for (i = 4; i <= n; i++) text = text " · " p[i]
  print "parked\t" trim(p[2]) "\t" (res ? 1 : 0) "\t" text
  next
}
block == "cb" && /^[ \t]+[A-Za-z]+:/ {
  line = trim($0); k = substr(line, 1, index(line, ":") - 1); v = trim(substr(line, length(k) + 2))
  if (k in seenb) next
  seenb[k] = 1
  if (k == "completed" || k == "escalated" || k == "pendingRetry" || k == "parked") {
    print "list\t" k
    n = split(v, ids, ",")
    for (i = 1; i <= n; i++) { id = trim(ids[i]); if (id != "" && tolower(id) != "none" && id != "-") print "item\t" k "\t" id }
  } else if (k == "review") reviewfact(v)
  else if (k == "sweep") sweepfact(v)
  else print "bucket\t" k "\t" v
}
