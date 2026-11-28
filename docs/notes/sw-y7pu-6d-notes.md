# sw-y7pu slice 6d: report views (branch notes)

Branch `slice6d-sidecars`, off fork main df0f3919. The engine's rendered reports (the final review
and each roast report) gain a reader view, and the readers read the view instead of the Markdown.

## Rulings (vision, via main)

1. Option B: one renderer, in Go. `.report.json` is kept byte for byte, and `<report>.view.json`
   is added. findings-ledger's `inputs:` and `delta vs prior:` reads move to header fields in this
   slice. The gate is an equivalence test over every renderer fixture, hostile set included.
2. Held-run marker rule: mark only when every already-rendered report has its view. Until 6c lands,
   the run's reports are found by their fixed names, with a TODO for 6c1 to take run.json's
   recorded report pointers. An unreadable or partial check means don't mark, never mark.
3. `--classify` and `--repair-check` stay Markdown-only: they repair agent-written reports, and
   the ordinary path's agent reports are 6e.
4. The second format.json writer: find out whether the run-level format.json and 6b2a's per-ledger
   one are ever the same file. If they are, use one lock or a retrying compare-and-rename, plus a
   test with two writers.

Carrying the view in ReportPayload as one more JSON line, with no change to RoastEnforced's shape,
is accepted.

## As built

- **The view** (`report_view.go`, `ReportView`):
  - The fields: `{v:1, kind, verdict, header?, sections:[{label, items:[{line, text}]}]}`.
  - `text` is an item's Markdown as rendered: the first line without `- `, then its continuations.
  - `line` is that first line as literal text, which is what sink.Text escaped there, unescaped.
    It is built from the raw value with `literalText`, oneLine plus NUL as U+FFFD; json.Marshal
    replaces invalid UTF-8 byte by byte, as sink does.
  - `finalReviewDoc` and `roastReportDoc` build the list sections once, then render the Markdown
    and the view from them. `renderFinalReview` and `renderRoastReport` keep their signatures, and
    the Markdown is unchanged except for one fix: the roast's `## Finding provenance` section now
    escapes its text (mdText) like every other section. Before, a backslash-punctuation sequence
    there read back changed.
- **Writers.**
  - `writeFinalReviewMD` writes the view, then the Markdown, then marks.
  - The roast writer writes `.report.json`, then the view, then the Markdown, then marks.
  - A marker that fails to be set fails nothing; it leaves the run on Markdown reads.
- **The marker** (`format-marker.mjs`):
  - `mergeFormat(file, fields)` is format.json's one writer: an mkdir lock, broken when stale after
    10 s, then read-merge-rename. `progress-ledger.mjs commit` now uses it.
  - `reports --records <dir>` sets `"reports": 1` only when every rendered report has its view. The
    reports are found by fixed names: `*-roast-<mode>-<n>.md` under the records directory and
    `sdd/*-plan/final-review-<id>.md` (TODO 6c1).
- **Readers.**
  - report-verdict's default, `--keys` and `--complete` modes read the view, applying their own
    rules to it: the relevant-section set, the `none` marker, the roast key cut at " — ", the caps
    (still bash's `emit`), the empty-item refusal (exit 4) and the dropping of trailing blank
    continuation lines.
  - A missing view in a marked run, an unknown `reports` value, or a view that is not version 1 is
    exit 5.
  - Without a view or a marker file where the layout puts one, the script reads the Markdown and
    never starts node (the no-jq findings-ledger test still passes).
  - findings-ledger reads the degraded flag, the sha and the Blocking counts from the view's header
    fields.
- **Same file? (ruling 4)** Not in any shipped layout:
  - The engine ledger's per-ledger marker would be `{records}/sdd/<epic>-plan/format.json`, but the
    run-level marker is `{records}/format.json`.
  - The run-level file can still be written from agent dispatch: dispatch-text's 6b2b fallback, if
    an agent runs bind-review-source against an engine ledger. So both writers take the same lock.
    `tests/super-code/report-views.mjs` runs three writers at once, 400 merges each. Without the
    lock the same race loses updates in two of three trials.
  - 6c1 (run.json, landed first) added a third writer of `{records}/format.json`: `run-record.mjs`
    commit, an unlocked read-merge-write of its `run` field. Its one marker write now goes through
    `mergeFormat` too, so all three writers take the one lock. This is a one-line change in 6c's
    file.

## Tests

- `TestReportViewReadsEqualMarkdownReads` (the gate) covers 66 fixtures:
  - five final-review shapes and five roast shapes;
  - one report per text field carrying every hostile input (shared corpus plus extras);
  - one roast per hostile header value (44 inputs).

  For each, report-verdict's default, `--keys` and `--complete` and findings-ledger's ledger are
  equal on the Markdown alone and on the view. With the view present, the Markdown is replaced by
  junk, which proves the view is the one read.
- `tests/super-code/report-views.mjs` covers:
  - two (three) concurrent writers;
  - the stale lock;
  - a non-object marker;
  - the held-run rule (fresh, adopted, unlistable);
  - exit 5 in every mode;
  - unmarked and ordinary-path layouts read Markdown;
  - a bad view is refused.

## Findings for follow-up

- **Typed delta.** The view's header carries the inputs and delta text, and findings-ledger applies
  the same patterns to them. On the engine path the inputs text is `<head> vs <base>`, which has no
  `@`, so the sha is always `-`; the delta is the reporter's prose. Typing it means the reporter
  returns the counts: a schema and prompt change, near 6e.
- **Pre-existing renderer defect.** A Rejected, Nits or Escalations entry that folds to nothing
  renders as `- `, and report-verdict `--complete` refuses the whole report (exit 4, "empty finding
  item"). The view reproduces the refusal, since equivalence comes first. The fix is a renderer
  change: drop or name empty entries.
- **Possible coexistence.** In a run where the Go engine marks the run and agent-written final
  reviews are also put in `{records}/sdd/<epic>-plan/`, those reviews would have no view and read
  as exit 5. No shipped flow does this; the legacy super-auto skill path writes no marker.

## Hash and shape

superauto moves 6d8542d2e0b7db3d → 9edd98991aa45f43 (rebased onto 5e21b655, after 6c1). No recorded state changes. The new files are
`*.view.json` and format.json's `reports` field. ReportPayload carries one more JSON line;
RoastEnforced's shape is unchanged. Held runs that adopt the change keep their earlier reports'
Markdown and are never marked, so their readers keep reading Markdown.

No Sonnet A/B: no prompt changes.
