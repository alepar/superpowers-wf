# Idea: "Lanternfall", a five-minute space-opera short that plays in the terminal

Build `lanternfall`, a cross-platform command-line program in Go (module `lanternfall`, the
standard library plus at most one terminal library) that, when run, plays an **original** animated
space-opera short film in the terminal and exits on its own when the film ends.

Background research for this build, with recommendations and tradeoffs, is in
`docs/research/terminal-film/report.md` (its dossiers are alongside it). Read it before designing.

## The film (all original: story, names, art; credit no real people or studios)
Runtime 5:00 (±5 s), measured from the first frame to exit, on any terminal size from 80x24 up.

**The quality bar.** This should be Hollywood-polished and aesthetically pleasing: a short someone
would show a friend, not a tech demo. In practice that means every frame is composed rather than
merely filled, the pacing lets moments land, scenes hand over to each other with intent, and one
consistent visual language runs from the first frame to the last. How to achieve that in a terminal
is yours to decide.

Below is the plot, at a high level only. The scenes, visuals, any text and the pacing are yours to
invent.

**The world.** Pell is a bare rock with a lantern on it at the edge of the Murk Nebula, and pilots
cross the Murk by its light. Years ago the lantern failed for a single night, and a whole convoy
vanished inside.

**The people.**
- **Ines Varro**, pilot of the worn freighter *Kettle*. She was in that convoy and was the only one
  who flew out, by not turning back. She wants this crossing to be her last: deliver her cargo, be
  paid, and never see the Murk again.
- **Tock**, her repair drone and only crew.
- **The Hollow Fleet**, what became of the lost convoy: crews who stayed alive by gutting their own
  ships. They want the lantern kept dark, because they believe its promise of safe passage is a lie
  that will only draw more crews in to be abandoned as they were. They are wrong about the remedy,
  not about the grievance.

**The plot.** The lantern has died for good, and the *Kettle* carries the one part that can relight
it. The Hollow Fleet hunts Ines through the Murk to stop her. The turn comes when she understands
who is chasing her, and that outrunning them would be leaving them a second time.

Reaching Pell is not enough: the lantern has nothing left to burn, and the only thing that can
light it is the *Kettle* itself, her way out. She gives it up. Relit and stronger than it ever was,
the light reaches deep enough into the Murk to show the Hollow Fleet a way home, and the pilot who
once fled stays to keep it.

## Requirements
- Timed playback: what is on screen is a function of elapsed monotonic time, so a slow terminal
  drops frames instead of stretching the film. The film ends on schedule.
- Resizing the terminal mid-film re-lays out the current scene; it doesn't crash or garble.
- Ctrl-C or q exits cleanly at any time and restores the terminal (cursor, alternate screen, modes).
- Works without color (NO_COLOR or a dumb terminal) by degrading to monochrome.
- `lanternfall --seek <mm:ss>` starts from that point, and `--duration` prints the runtime and exits;
  these make it testable.
- Tests: `go test ./...` covers the timeline, scene selection by time, and rendering of a frame at a
  fixed time into an in-memory screen (golden frames are fine).
