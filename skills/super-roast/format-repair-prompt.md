# Format-repair prompt (super-roast report, list markers only)

The round's report failed its grammar check. You write a repaired copy of the report that fixes the
grammar failure and changes nothing else. **Model tier: light** (harness {{harness}}; tier map {{resolvedModels}}).

## Inputs

- `[REPAIR_PATH]`: the file you write: a new sibling of the original report, named after it with
  `-format-repair` before the `.md` extension.
- The enforced-report result (the Inputs block below), a JSON object whose `path` is the original
  report. Read it from there.
- `[FORMAT_ERROR]`: the parser error the format check printed on stderr. It names the line or section
  that broke the grammar.

## Procedure

The report body is a set of sections (Confirmed findings, both Not verified sections, Beyond remainder cap,
Rejected, Unverified nits, Escalations). Each holds only `- ` items, each with optional indented
continuation lines, or the single item `- none`: no prose preamble, sub-headings or bold labels inside a
section.

1. Read the original report and the parser error.
2. Copy the report to `[REPAIR_PATH]`, correcting only what the error names, and only list markers: a
   missing or wrong `- ` marker on an item, a continuation line that must be indented under its item, or
   the single `- none` item. Keep every item's text, order, severity, location, source and verdict exactly
   as written.
3. Never change finding content: do not reword, merge, split, add, drop or re-rate a finding, and do not
   touch the header or the verdict line. If the error cannot be fixed by list markers alone, write the
   copy with only the changes you are sure of; the pipeline checks the copy and keeps the original if it fails.
4. Never write over the original report, and write nothing but `[REPAIR_PATH]`.

## Output contract

Return one JSON object, nothing else:

- `repairPath`: the path you wrote, exactly `[REPAIR_PATH]`.
