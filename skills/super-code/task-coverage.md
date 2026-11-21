# Recording a task coverage decision

When a supervisor or coordinator settles how a task should proceed with a specific guarantee
still unmet, append one standalone line to the task bead's description and preserve its existing
text. Use a baseline ID or a stable decision ID, cite the decision or evidence, and state the
exact trigger, the behavior left unmet, and the guarantees that still apply.

```text
coverage-decision: {"id":"B12","authority":"supervisor decision on task .15 after the terminal probe","condition":"Windows native TTY with a blocking read","behavior":"synchronous cancellation remains unmet","guarantees":"preserve input and surface read errors"}
```

The workflow reads these notes from tasks in the epic, including closed tasks. It gives them task
provenance and records them as known unmet coverage. Exact matches go in review notes or evidence
and stay visible in readiness. Any authorized exception follows the reserved person decision in
amendment review. Use ordinary comments for implementation directions and the typed
`coverageDisposition` reply for a Triage RESOLVE decision.
