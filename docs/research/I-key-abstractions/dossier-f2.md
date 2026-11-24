# Dossier F2: Seams that pay upfront, premature abstractions and decision tests

This dossier is a derived reading artefact, not an original source. Each finding is one registered
claim with the exact passage that supports it. Labels separate empirical studies from guidance and
opinion.

## Summary

Authors converge on a short list of seams worth placing early: dependencies that are out of process, nondeterministic or not owned (databases, queues, web services, the filesystem, time and randomness), because those are what tests must control and what is costly to retrofit. They also converge that an interface with a single implementation, a layer that only forwards, and an abstraction extracted before the variation exists are the usual premature ones. The decision tests are concrete: is the dependency volatile in Seemann's sense; is there a realistic consumer now (Go); are there two implementations or a real inversion need (Rentea). Almost all of this is practitioner and vendor guidance. The one empirical study shows developers do mock external resources most and that mocks carry a maintenance cost.

## Facet Questions and Scope

<!-- facet: F2 -->

Which seams reliably pay for themselves when placed upfront, which abstractions are usually premature, and what decision tests do authors propose?

## Source Groups and Findings

### Empirical studies

- Spadini et al. interviewed and surveyed developers: they mock dependencies that make testing difficult and avoid mocking domain-rule classes [44]. <!-- claim: dff46d57babc08a0; evidence: 9f30c5583272eab4; source: 26acc4f20e9a6448 -->
  > "Developers report to frequently mock dependencies that make testing difficult and prefer to not mock classes that encapsulate domain concepts/rules of the system." (Abstract)
- Spadini et al. observed that web services and databases are the most mocked dependencies, while 36% of domain objects are mocked with no clear trend [44]. <!-- claim: c8987b5ddf25c7eb; evidence: 577266d09162db04; source: 26acc4f20e9a6448 -->
  > "We observe that Web Services and Databases are the most mocked dependencies. On the other hand, there is no clear trend in Domain objects : numbers show that 36% of them are mocked." (RQ1 results)

### Foundational texts

- Feathers defines a seam as a place where you can alter behaviour in a program without editing in that place [53]. <!-- claim: 844940d2d4bcbcbb; evidence: fdc91ec4dfd2b61b; source: 55edc7624f3f8937 -->
  > "A seam is a place where you can alter behavior in your program without editing in that place." (Seam Types (Feathers, WELC excerpt))
- Cockburn states the intent of ports and adapters as driving the application equally from users, programs and tests, and isolating it from run-time devices and databases [49]. <!-- claim: 2e3c12e28f5be0db; evidence: 104b867ed6ba0965; source: 861760b3599b99db -->
  > "Allow an application to equally be driven by users, programs, automated test or batch scripts, and to be developed and tested in isolation from its eventual run-time devices and databases." (Intent)
- Seemann says a seam costs extra work and should be introduced only when needed, namely for volatile dependencies [58]. <!-- claim: 2485ceeb4d3b4881; evidence: 46e944b8f5858c7d; source: 6c7ab336cef42098 -->
  > "Introducing Seams into an application is extra work, so you should only do it when it’s necessary." (1.3.2 Volatile Dependencies)
- Seemann classes out-of-process resources such as message queues, web services and the filesystem as volatile dependencies [58]. <!-- claim: 8dfbe82e8af7e7de; evidence: 486d69fba76825c1; source: 6c7ab336cef42098 -->
  > "Other out-of-process resources like message queues, web services, and even the filesystem fall into this category." (1.3.2 Volatile Dependencies)
- Seemann's criteria for a volatile dependency include that the dependency contains nondeterministic behaviour, which matters because tests must be deterministic [58]. <!-- claim: c13a4aa941f8b002; evidence: 98a2f25347a5d6bf; source: 6c7ab336cef42098 -->
  > "The Dependency contains nondeterministic behavior. This is particularly important in unit tests because all tests must be deterministic." (1.3.2 Volatile Dependencies)

### Vendor guidance and tool documentation

- Go Code Review Comments say not to define implementor-side interfaces for mocking [50]. <!-- claim: b3858edf2fde3b72; evidence: a000615dd0580b73; source: 7d7209181e775e43 -->
  > "Do not define interfaces on the implementor side of an API “for mocking”; instead, design the API so that it can be tested using the public API of the real implementation." (Interfaces)
- Go Code Review Comments say not to define an interface before a realistic use exists [50]. <!-- claim: 52040a2074a261d7; evidence: 09e370e87434dc98; source: 7d7209181e775e43 -->
  > "Do not define interfaces before they are used: without a realistic example of usage, it is too difficult to see whether an interface is even necessary, let alone what methods it ought to contain." (Interfaces)
- Go Code Review Comments say interfaces generally belong in the package that uses values of the interface type, not the package that implements them [50]. <!-- claim: 7ac439a6be0f67a1; evidence: c08f34d6fc1955b6; source: 7d7209181e775e43 -->
  > "Go interfaces generally belong in the package that uses values of the interface type, not the package that implements those values." (Interfaces)
- Google's guidance: prefer real or fake third-party types, and only if neither is feasible wrap the type in an owned class and mock that [54]. <!-- claim: 65794d9da55e4051; evidence: fc093b4d89ef5624; source: 38ca4e406d176f01 -->
  > "If you can’t use the real implementation and a fake implementation doesn’t exist (and library owners aren’t able to create one), create a wrapper class that calls the type, and mock this instead." (Don't Mock Types You Don't Own)

### Engineering write-ups

- The Google chapter warns that retrofitting seams for test doubles into code not designed for testing can need a major refactor [45]. <!-- claim: 42e9c145355371b3; evidence: b2a4021809051378; source: d436f617163b2337 -->
  > "If the codebase isn’t designed with testing in mind and you later decide that tests are needed, it can require a major commitment to refactor the code to support the use of test doubles." (Ch.13, Testability)

### Practitioner opinion

- Fowler restricts YAGNI to presumptive features and exempts effort that makes software easier to change (refactoring, tests, delivery practices) [51]. <!-- claim: 88217f150c9cd1f8; evidence: a34eaf1141a7c860; source: a2e9fbf9eabff708 -->
  > "Yagni only applies to capabilities built into the software to support a presumptive feature, it does not apply to effort to make the software easier to modify." (Yagni)
- Rentea's rule for interfaces in onion or hexagonal codebases is to remove them unless there are at least two implementations or they serve dependency inversion [55]. <!-- claim: 4b8adefb2199e56b; evidence: a065863b0cee2e1c; source: ff96c9fb144d149c -->
  > "Useless Interfaces** => remove them unless ≥2 implementations or Dependency Inversion" (Conclusion)

## Counterevidence and Disagreements

Passages the retrieval worker recorded as running against the facet's leading position:

- Seemann's article states that having only one implementation of a given interface is a code smell [52]. <!-- claim: c0e1ec879e035d94; evidence: 0ac77e16754cfe4e; source: e98502228d46343e -->
  > "Having only one implementation of a given interface is a code smell." (body)
- Surveyed developers report that keeping mocks in sync with real behaviour is hard and that mocking couples tests to production code [44]. <!-- claim: ca893741b112e2e7; evidence: 0ebad6a6f0d5134d; source: 26acc4f20e9a6448 -->
  > "developers report that maintaining the behavior of the mock compatible with the behavior of original class is hard and that mocking increases the coupling between the test and the production code." (Abstract)
- Google reports preferring real implementations because mock overuse produced repetitive test code that drifted from the real implementation and hindered refactoring [45]. <!-- claim: ee97eab1dea66b7e; evidence: a905c70a6e3644f8; source: d436f617163b2337 -->
  > "At Google, the preference for real implementations developed over time as we saw that overuse of mocking frameworks had a tendency to pollute tests with repetitive code that got out of sync with the real implementation and made refactoring difficult." (Ch.13 Test Doubles)
- Google reports early mock-framework tests were costly to maintain and rarely found bugs [45]. <!-- claim: 558876ec50c9dd48; evidence: d87ab2c2eba58cfa; source: d436f617163b2337 -->
  > "though these tests were easy to write, we suffered greatly given that they required constant effort to maintain while rarely finding bugs." (Ch.13 Test Doubles)
- DHH defines test-induced design damage as code changes made to ease testing that harm the clarity of the code, usually through needless indirection and conceptual overhead [46]. <!-- claim: 91a0ae86bd2de31a; evidence: d2bef83d968aeb8f; source: cdff0b9c276516c0 -->
  > "Such damage is defined as changes to your code that either facilitates a) easier test-first, b) speedy tests, or c) unit tests, but does so by harming the clarity of the code through — usually through needless indirection and conceptual overhead." (Test-induced design damage)
- Abramov describes an abstraction that removed duplication but became harder to change when new special cases arrived [47]. <!-- claim: ef09e96e96d5aa36; evidence: 7f76a75c8771041c; source: 1e22b1ce9983ad01 -->
  > "My code traded the ability to change requirements for reduced duplication, and it was not a good trade." (Goodbye, Clean Code)
- Dodds reports encountering over-abstraction that was even more harmful than duplication [48]. <!-- claim: bfdcb3f672ed6d76; evidence: a318321e43a8107b; source: 2d4a93bd89452372 -->
  > "there was some over-abstraction that was even more harmful than duplication." (AHA Programming)
- Rentea argues that applying concentric architectures by the book causes overengineering [55]. <!-- claim: c3abd5c3605a4484; evidence: 2621ea9e9169eb39; source: ff96c9fb144d149c -->
  > "Applying these architectures ‘by the book’ can lead to overengineering that causes useless development effort and risks and can impede a deep strategical refactoring on a different axis tomorrow." (Intro)

## Methodological Limits and Open Gaps

Only one empirical study (mocking practice) is in this dossier; everything else is argument from experience. Counter-positions are real: testability-driven indirection is called design damage, and Google reports that mock-heavy tests were costly and found few bugs, which argues for few seams and for fakes or real implementations behind them. Texts not retrieved: the Go proverbs, Bernhardt's talk content, Cockburn's own caveats, Beck's test desiderata. The Seemann text is a pre-publication draft.

Source notes:

- [44] empirical: MSR 2017: quantitative analysis of mocking in three OSS systems and one industrial system, interviews and a survey of 105 developers.
- [45] engineering-writeup: Google practice account; no controlled study.
- [46] practitioner-opinion: Opinion post criticising hexagonal decoupling and TDD-driven indirection.
- [47] practitioner-opinion: Personal anecdote about a premature DRY refactor.
- [48] practitioner-opinion: Opinion: avoid hasty abstractions; contrasts DRY and WET.
- [49] foundational: Original pattern description.
- [50] vendor-guidance: Official Go wiki style guidance.
- [51] practitioner-opinion: Cites Kohavi et al. (empirical, secondhand) for the one-third figure.
- [52] practitioner-opinion: Argues 1:1 interface/class pairs violate Reused Abstractions Principle.
- [53] foundational: Definition of seam and enabling point.
- [54] vendor-guidance: Google internal guidance.
- [55] practitioner-opinion: Criticism and an interface-existence test.
- [58] foundational: Stable vs volatile dependency criteria; MEAP draft.

## Bibliography

[44] [To Mock or Not To Mock? An Empirical Study on Mocking Practices](https://sback.it/publications/msr2017b.pdf)
[45] [Software Engineering at Google, ch.13 Test Doubles](https://abseil.io/resources/swe-book/html/ch13.html)
[46] [Test-induced design damage](https://dhh.dk/2014/test-induced-design-damage.html)
[47] [Goodbye, Clean Code](https://overreacted.io/goodbye-clean-code/)
[48] [AHA Programming](https://kentcdodds.com/blog/aha-programming)
[49] [Hexagonal Architecture (Ports and Adapters)](https://alistair.cockburn.us/hexagonal-architecture/)
[50] [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments)
[51] [Yagni](https://martinfowler.com/bliki/Yagni.html)
[52] [Interfaces are not abstractions](https://blog.ploeh.dk/2010/12/02/Interfacesarenotabstractions/)
[53] [Seam Types, Working Effectively with Legacy Code (excerpt)](https://www.informit.com/articles/article.aspx?p=359417&seqNum=3)
[54] [Testing on the Toilet: Don't Mock Types You Don't Own](https://testing.googleblog.com/2020/07/testing-on-toilet-dont-mock-types-you.html)
[55] [Overengineering in Onion/Hexagonal Architectures](https://victorrentea.ro/blog/overengineering-in-onion-hexagonal-architectures/)
[58] [Dependency Injection Principles, Practices, and Patterns ch.1 (MEAP)](https://manning-content.s3.amazonaws.com/download/a/f2d01b6-2110-412b-a928-28604a346847/Seemann2_DE2E_MEAP_V13_ch1.pdf)
