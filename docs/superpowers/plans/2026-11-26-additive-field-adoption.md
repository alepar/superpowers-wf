# Adoption across additive optional fields (sw-l8ao, plan only)

Not to be built until the user decides; it touches versioning step 4 (sw-s98m), which the user
holds. Origin: sw-hlkn. sw-ubmj (scope grade `Ungraded`) and sw-pp7j (scout `Other`, `Family`,
`Unavailable`) only added fields whose zero value is the old behaviour. Even so, `resume --adopt`
refused both held runs on the child seams, and the fork had to declare a `wf.Migration` by hand.
A declared migration skips every shape check. So the hand-written one is weaker than the
structural check the engine could have run.

## Proposal

- **Engine (mechanism).** In `adoptWith`, a seam or state whose recorded shape differs from the
  new one is not refused when the new type is the old type plus fields. Every old field keeps its
  name and type, recursively for named struct types, and every added field is marked additive
  (below). Anything else stays a refusal: a removed, renamed or retyped field, or an unmarked new
  field. The migrated record stays `Adopted: true` and gains `Additive: ["<def>/<state>: <Type>.<Field>", ...]`,
  so the journal says what was taken on trust.
- **Workflow (policy).** The author marks the field, for example with the tag
  `wf:"additive"` on `Ungraded`. The tag means "a record without this field decodes to its zero
  value, and that is the old behaviour". The engine checks the form (the tag is present and the
  field is `omitempty` JSON). It never checks the claim (rule 3).
- **Recorded shape.** Today's shape strings are Go type strings
  (`superauto.TaskResult{Status superauto.TaskStatus; Head string; ...}`), with no tags. The
  check needs the field list with tags. That is a richer shape record, and a journal format
  change under sw-u94w (format version, upcasters). Old shapes compare as today, so an old run
  needs one more hand-written migration.

## Relation to sw-s98m

Under the frozen-run decision, a run is never moved to new code implicitly; `--upgrade-build` is
the explicit operator action. This rule then becomes one of `--upgrade-build`'s checks next to
"every recorded state still exists or is renamed", not a default that widens `--adopt`. Until
sw-s98m lands, it would widen today's `--adopt`. That is the decision the user needs to make:
ship it now under `--adopt`, or only as part of `--upgrade-build`.

## Risks

- **The claim is the author's.** A new field whose zero value is not the old behaviour, such as a
  bool that now gates a branch, routes an old run differently and silently. The tag makes the
  claim explicit and reviewable. It does not make the claim true.
- **Inputs already handed out.** A child running when the run is adopted got the old input. Its
  submit is decoded into the new output type, which is safe only while the new field is
  `omitempty` and its zero value is accepted by the output's checks (maxlen, required).
- **Edges reading the new field.** An edge or compute on the new field sees its zero value for
  every pre-adoption record. That is the intended reading, but a fuzz cover or an edge inventory
  from new journals will not exercise it. The corpus test (versioning step 7) should include a
  pre-change journal for each additive change.
- **Recursion and named types.** A field whose type is a named struct that itself gained fields
  needs the same check one level down. Maps, slices and pointers of such types follow the
  element type. Getting this wrong admits a retyped field.
- **Hash.** The definition hash still changes, so `TestEdgeInventoryCurrent` still fires. If the
  parked landing gate (sw-wfal) is built, it should accept "additive only" as the explanation
  instead of asking for a migration.
- **Format churn.** The richer shape is a journal format bump. It is worth batching with
  sw-u94w rather than shipping alone.
