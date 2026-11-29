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
function trim(s) { sub(/^[ \t]+/, "", s); sub(/[ \t\r]+$/, "", s); return s }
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
  } else print "bucket\t" k "\t" v
}
