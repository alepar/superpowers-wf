# super-auto run — 2026-11-20-reentry-stalled

flags: planOneShot=false skipPlanRoast=false skipCodeRoast=false autonomous=true
phase: report
roastCodeExit: reentry-blocked

codeBuckets:
  completed: bd-1, bd-2
  escalated:
  pendingRetry:
  parked:
  stalled: true
  review: not-run
  sweep: not-run: engine sweep follows
