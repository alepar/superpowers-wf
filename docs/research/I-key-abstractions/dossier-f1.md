# Dossier F1: Upfront versus emergent abstractions and seams

This dossier is a derived reading artefact, not an original source. Each finding is one registered
claim with the exact passage that supports it. Labels separate empirical studies from guidance and
opinion.

## Summary

The literature does not support either extreme. Parnas's criterion (hide the decisions likely to change) is a rule for where a boundary goes, not an instruction to add boundaries. The empirical record splits by scale and by whether the variation is real: a calibrated cost model and one firm's data show architecture neglect is expensive in large systems, while controlled experiments, a co-change study and a cost-to-fix study show that structure added without a present need can cost maintenance effort and that deferring a decision is often cheap. The practical reading for a small, agent-built change is that the default is no new structure, and a boundary needs a present reason.

## Facet Questions and Scope

<!-- facet: F1 -->

What do empirical studies and the foundational and practitioner literature say about deciding abstractions and module boundaries upfront versus letting them emerge?

## Source Groups and Findings

### Empirical studies

- Emergent architecture is one of five observed agile strategies, with only minimum decisions (stack, top-level styles) made up-front [63]. <!-- claim: 2c6016395dc57000; evidence: 05895d180032eb36; source: 15fe8ddeeb5d2b59 -->
  > "S3 ( EMERGENT ARCHITECTURE ) produces an architecture in which the team makes only the minimum architecture decisions up-front, such as selecting the technology stack and the highest level architectural styles and patterns." (V. Strategies, S3)
- The COCOMO II RESL factor relates the amount of extra rework effort on a project to the percent of project effort devoted to architecting [64]. <!-- claim: 2dd3e30bb81a052e; evidence: 2a7427f9bb515bb8; source: 3b529f85325578a8 -->
  > "It relates the amount of extra rework effort on a project to the percent of project effort devoted to software-intensive system architecting." (Fig. 5 discussion, RESL factor)
- In Boehm's RESL-based analysis the rework penalty from minimal architecting is 14% for a 10 KSLOC project but 91% for a 10,000 KSLOC project [64]. <!-- claim: f9d10dd67e9c200b; evidence: 202a1c7dbd074c32; source: 3b529f85325578a8 -->
  > "A small (10 thousand equivalent source lines of code, or KSLOC) could fairly easily adapt its architecture to rapid change via refactoring or its equivalent, with a rework penalty of 14% between minimal and extremely thorough architecture and risk resolution. However, a very large (10,000 KSLOC) project would incur a corresponding rework penalty of 91%" (Fig. 5 discussion)
- The same experiment found negative effects from patterns in a few tasks, where the simpler alternative was less error-prone or faster to maintain [65]. <!-- claim: ad62020eb9b0cee2; evidence: 91a8e074280f6880; source: 4208025611e8d899 -->
  > "In a few cases we found negativ e e ects: the alternativ e solution was less error-prone or required less main tenance time." (Abstract (raw PDF text, ligatures dropped))
- Prechelt et al. found a negative effect from unnecessary application of the Observer pattern, particularly for subjects with low pattern knowledge [65]. <!-- claim: 8691daa98e2f19ca; evidence: 629eeee1fef49d0a; source: 4208025611e8d899 -->
  > "Actual result: A negativ e e ect from unneces-sary application of the Obser ver pattern, par-ticularly for sub jects with lo w pattern kno wl-edge." (Section 3, Stock Ticker (ST) results)
- MacCormack et al. found a deliberate redesign made Mozilla's dependency structure significantly more modular, so structure can be changed after the fact (exploratory study of two products) [67]. <!-- claim: a9a438aba8c61471; evidence: f8c07cb98bcc9bcb; source: cfdfad095074f7aa -->
  > "Yet we also find that the re-design of Mozilla resulted in an architecture that was significantly more modular than that of its predecessor, and indeed, than that of Linux." (Abstract)
- Sturtevant reports that differences in architectural complexity could account for 50% drops in productivity, three-fold increases in defect density and order-of-magnitude increases in staff turnover [68]. <!-- claim: 688d32dbf164f396; evidence: 16822744621711ed; source: 8adc916348538b66 -->
  > "differences in architectural complexity could account for 50% drops in productivity, three-fold increases in defect density, and order-of-magnitude increases in staff turnover." (Abstract)
- Khomh et al. found that in almost all releases of Azureus and Eclipse, classes with code smells were more change-prone than other classes [71]. <!-- claim: 9c4d08cbe9e93097; evidence: c15a0a460578d787; source: 014bb757ba61d8fb -->
  > "We show that, in almost all releases of Azureus and Eclipse, classes with code smells are more change-prone than others, and that specific smells are more correlated than others to change-proneness." (Abstract)
- A grounded-theory study of practitioners characterises architectural debt as hard to detect and its remediation as wide-ranging and often avoided, unlike code-level debt [78]. <!-- claim: 5cc16dad6c20f2e4; evidence: 90d0be02c9971e1d; source: 332976243f91b91a -->
  > "Unlike code-level technical debt, which can be readily detected by static analysers, and can often be refactored with minimal efforts, architectural debt is hard to detect, and its remediation is wide-ranging, daunting, and often avoided." (Abstract)

### Foundational texts

- Parnas's information-hiding decomposition makes each module hide one design decision from all others [62]. <!-- claim: 620776726c2879f3; evidence: a1fd1bd9dc64b2b0; source: 0f7130f1f3dd3518 -->
  > "Every module in the second decomposition is characterized by its knowledge of a design decision which it hides from all others." (Parnas 1972, Decomposition 2 discussion)
- Parnas defines the changeability criterion as design decisions that are questionable and likely to change [62]. <!-- claim: b458609ad9224fed; evidence: 4ddbea4bac975fa1; source: 0f7130f1f3dd3518 -->
  > "There are a number of design de-cisions which are questionable and likely to change under many circumstances." (Parnas 1972, Changeability list)

### Practitioner opinion

- Metz advises inlining a wrong abstraction back into duplication and re-extracting once requirements show what is shared; this is an experience-based opinion, not a measured result [69]. <!-- claim: 32ff7a488161de3e; evidence: 49db5945571f10ce; source: d2ed8622dde5741c -->
  > "Once an abstraction is proved wrong the best strategy is to re-introduce duplication and let it show you what's right." (The moral of the story)
- Fowler states that the code for a presumptive feature adds complexity that makes the software harder to modify and debug, increasing the cost of other features [51]. <!-- claim: 6514317028a4d9f8; evidence: ae7671e14996fd51; source: a2e9fbf9eabff708 -->
  > "The code for the presumptive feature adds some complexity to the software, this complexity makes it harder to modify and debug that software, thus increasing the cost of other features." (Cost of carry)
- Löwy's method decomposes by areas of potential change, encapsulating each in a building block [73]. <!-- claim: 8dee1e4719d4f277; evidence: 06b2fc621aca98c9; source: f55dd0c9b79d929b -->
  > "Volatility-based decomposition** identifies areas of potential change and encapsulates those into services or system building blocks." (Righting Software, Volatility-Based Decomposition)
- Ousterhout argues decomposition can be taken too far, producing shallow interfaces that hide little [75]. <!-- claim: 1681411da744a2e4; evidence: dac1af0cf54419b2; source: b2be041ecec3c50e -->
  > "As methods get smaller and smaller there is less and less benefit to further subdivision." (John Ousterhout, Method Length)

## Counterevidence and Disagreements

Passages the retrieval worker recorded as running against the facet's leading position:

- Under rapid change the modelled architecting sweet spot falls from about 20% to about 10-15% of effort, so high up-front architecture investment stops paying [64]. <!-- claim: c5f0bd8ad12f0e68; evidence: 3b8c63283c641418; source: 3b529f85325578a8 -->
  > "Quantitatively, this moves the sweet spot from roughly 20% to 10% of effective architecture investment (but actually 15% due to the 50% cost penalty)." (Fig. 5 discussion, rapid change)
- In Prechelt et al.'s controlled experiment, most of the nine maintenance tasks showed positive effects from using a design pattern compared with the simpler alternative [65]. <!-- claim: 3f2a0ab45c96a363; evidence: a53eac4146fe77fa; source: 4208025611e8d899 -->
  > "In most of our nine main tenance tasks we found p os-itiv e e ects from using a design pattern: either its inheren t additional exibilit y was ac hiev ed without requiring more main tenance time or main tenance time was reduced compared to the simpler alterna-tiv e." (Abstract (raw PDF text, ligatures dropped))
- Prechelt et al. concluded that, if in doubt, using the pattern rather than the simpler solution appears to be a good default approach [65]. <!-- claim: 11e2285ee3803842; evidence: 8a3fbd0f14574bcf; source: 4208025611e8d899 -->
  > "Hence, if in doubt, using the pattern rather than the simpler solution app ears to b e a go o d default approac h." (Lessons learned)
- Across 126 Java projects, client-implementation pairs that are directly coupled were less likely to cochange than pairs coupled through an interface, a result the authors present as counter to the expected benefit of programming to an interface [70]. <!-- claim: ca5baa939c5009f9; evidence: d43fdc9c8047e228; source: 617941c2afc01b5e -->
  > "Our results on a set of 126 open-source Java projects show that the directly coupled client-implementation (unprotected) pairs are less likely to be involved in cochanges than their indirectly coupled (protected) counterparts." (Conclusion)
- Menzies et al. found no evidence for the delayed issue effect: the effort to resolve issues in a later phase was not consistently or substantially greater than when they were resolved soon after introduction [77]. <!-- claim: 76cb08598e1742aa; evidence: 4697b436f08a546d; source: 0c1654845eec2edd -->
  > "We found no evidence for the delayed issue effect; i.e. the effort to resolve issues in a later phase was not consistently or substantially greater than when issues were resolved soon after their introduction." (Abstract)

## Methodological Limits and Open Gaps

The evidence on upfront architecture comes from large human-built systems and a parametric model; none of it is about changes of the size one workflow run produces. The pattern experiments are small and old, and their authors still recommend the pattern as a default when in doubt. No empirical test of the rule of three, fitness functions or the last responsible moment was found; those rest on practitioner argument. Ousterhout's book text was not retrieved; his position is taken from a published debate.

Source notes:

- [51] practitioner-opinion: Cites Kohavi et al. (empirical, secondhand) for the one-third figure.
- [62] foundational: CACM paper; argues decomposition should hide design decisions likely to change, shown on a small KWIC example; no controlled data.
- [63] empirical: ICSE 2015 grounded theory; 44 participants in 37 interviews; six forces and five strategies.
- [64] empirical: Reports COCOMO II RESL analysis (161 project calibration) of rework vs architecting effort and sweet spot under change and criticality.
- [65] empirical: Controlled experiment, professional subjects, nine maintenance tasks, pattern vs simpler designs (TSE 27(12)); PDF text has dropped ligatures.
- [67] empirical: Management Science; design structure matrices of Linux and Mozilla, including Mozilla's redesign; exploratory.
- [68] empirical: MIT PhD thesis; one software firm, eight product versions, architectural complexity vs defect density, productivity, turnover.
- [69] practitioner-opinion: Blog post from the author giving the 'duplication is far cheaper than the wrong abstraction' argument; experience only.
- [70] empirical: ASE 2019 mining study of cochange in 126 Java projects on GitHub.
- [71] empirical: WCRE 2009 tech report; 29 smells in 9 Azureus and 13 Eclipse releases; includes Speculative Generality-type smell in the smell set.
- [73] practitioner-opinion: Book chapter excerpt on InformIT stating the volatility-based decomposition directive and argument against functional decomposition.
- [75] practitioner-opinion: GitHub repository transcript of a debate between the two authors on method length, deep versus shallow modules and TDD.
- [77] empirical: 171 software projects 2006-2014; tests the delayed issue effect; found no consistent evidence.
- [78] empirical: ECSA 2020 grounded theory from interviews with architects and senior technical staff.

## Bibliography

[51] [Yagni](https://martinfowler.com/bliki/Yagni.html)
[62] [On the criteria to be used in decomposing systems into modules](https://wstomv.win.tue.nl/edu/2ip30/references/criteria_for_modularization.pdf)
[63] [How Much Up-Front? A Grounded Theory of Agile Architecture](https://ecs.wgtn.ac.nz/foswiki/pub/Main/TechnicalReportSeries/ECSTR15-01.pdf)
[64] [Architected Agile Solutions for Software-Reliant Systems](https://web.mst.edu/lib-circ/files/Special%20Collections/INCOSE2010/Architected%20Agile%20Solutions%20for%20Software%20Reliant%20Systems.pdf)
[65] [A controlled experiment in maintenance comparing design patterns to simpler solutions](http://page.mi.fu-berlin.de/prechelt/Biblio/patmain_tse2001.pdf)
[67] [Exploring the Structure of Complex Software Designs: An Empirical Study of Open Source and Proprietary Code](https://www.hbs.edu/ris/Publication%20Files/05-016.pdf)
[68] [System Design and the Cost of Architectural Complexity](https://dsmsuite.github.io/external/CostOfComplexityReport.pdf)
[69] [The Wrong Abstraction](https://sandimetz.com/blog/2016/1/20/the-wrong-abstraction)
[70] [Empirical Study of Programming to an Interface](https://espace2.etsmtl.ca/id/eprint/19359/1/Fuhrman%202019%2019359.pdf)
[71] [An Exploratory Study of the Impact of Code Smells on Software Change-proneness](https://swat.polymtl.ca/~foutsekh/docs/TechReport.pdf)
[73] [Volatility-Based Decomposition (Righting Software)](https://www.informit.com/articles/article.aspx?p=2995357&seqNum=2)
[75] [aposd-vs-clean-code](https://github.com/johnousterhout/aposd-vs-clean-code)
[77] [Are delayed issues harder to resolve? Revisiting cost-to-fix of defects throughout the lifecycle](https://arxiv.org/abs/1609.04886)
[78] [Architectural Technical Debt: A Grounded Theory](https://robertoverdecchia.github.io/papers/ECSA_2020.pdf)
