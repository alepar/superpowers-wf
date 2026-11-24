- B1 · "Timed playback: what is on screen is a function of elapsed monotonic time, so a slow terminal
    drops frames instead of stretching the film. The film ends on schedule." · source: run input, Requirements
- B2 · "Resizing the terminal mid-film re-lays out the current scene; it doesn't crash or garble." · source: run input, Requirements
- B3 · "Ctrl-C or q exits cleanly at any time and restores the terminal (cursor, alternate screen, modes)." · source: run input, Requirements
- B4 · "Works without color (NO_COLOR or a dumb terminal) by degrading to monochrome." · source: run input, Requirements
- B5 · "`lanternfall --seek <mm:ss>` starts from that point, and `--duration` prints the runtime and exits;
    these make it testable." · source: run input, Requirements
- B6 · "Tests: `go test ./...` covers the timeline, scene selection by time, and rendering of a frame at a
    fixed time into an in-memory screen (golden frames are fine).
  " · source: run input, Requirements
