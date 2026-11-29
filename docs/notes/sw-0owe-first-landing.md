# sw-0owe first landing

Forced step-back rounds now start from the target design, examine the cost of keeping the current design, and recommend the largest change that removes the findings. Ordinary rounds use their existing decision guidance. All step-back submissions carry a target. The round's step-back report also carries a local alternative when the agent finds one, and the redesign agent reads that report as its brief.

In the source study, design-first was the closest arm on 5 of 13 defects (where the owner changed a rule or a component), third or last on 7 (the locally fixed ones), and below the plain question on 4 held-out (2.88 against 2.00), with one run per cell. The user chose it knowing that.

The forced-round method adapts Design Whys at `714c8eb` and the Superpowers 6.21 step-back prompt at `780435be`.

## Replay status

> not measured on superpowers-wf; A/B owed

At the profile reset, run the [captured Sonnet A/B](../../go/superauto/testdata/prompt-ab/step-back/README.md) before starting any lane on this pin. Supervisor-5 records the pin as “not for lanes until the design-first A/B passes.”

## Supervisor-5 shape note

The registered definitions move from `6ab70c492cd96c0e` to `53cf7d726f98976a` for superauto, from `7741d5bb623f0d3a` to `e0c6752be0b7a235` for superdesign, and from `ceccde68c4b2f2d2` to `29f0cf657c00fbbb` for supercode. Each entry declares migration from its previous hash and retargets its earlier migrations. State names, decisions and routes carry over. Accepted step-back results decode with empty values for the added fields, and the record reader still accepts them. New submissions require a nonblank `target`. If an agent already held an earlier prompt, it may need to add the field on the first retry.
