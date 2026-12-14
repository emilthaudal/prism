# Prism (macOS)

Prism is the desk's native window (renamed from Desk on 2026-11-25; the CLI keeps `tracks desk` for now) (docs/desk-v3.md, step 6): sessions | conversation | board, a client of `prism server`
(docs/serve-api.md) and nothing else.

- SwiftPM only, no Xcode project, no third-party dependencies, laid out like ~/Developer/lumen. `DeskCore` holds the
  models, the API client, the fixture client and all logic (sync, board, sidebar, keys, the answer countdown); `Prism` is
  the SwiftUI/AppKit shell.
- `make test` must pass. `make app` builds and signs `build/Prism.app`; `make install` copies it to `~/Applications`.
- `Prism --fixture ../mock/serve-fixture.json` (`make demo`) runs on the fixture with actions applied in memory; tests and
  shots never touch `prism server`, `tracks.db` or Rex.
- `make shots` captures the window from the fixture into docs/ in the background: `open -g`, `--background` (no Dock
  icon, never active, no notifications), `screencapture -l` by window id, quit. Never activate the app, steal focus or
  drive the UI on Emil's Mac.
- `--timeline` opens the Timeline window (Window > Timeline, ⌥⌘T) at launch; with `--snapshot` it draws that window instead of the main one.
- `make motion` plays `scripts/motion-sample.json` on the fixture, films the window in the background with
  ScreenCaptureKit and fails on a step that hitches, plays twice or shows doubles (docs/motion.md). Run it before and
  after a motion change.
- `make perf` plays every motion scenario against the display's frame budget (6.9 ms at 144 Hz) and prints each step's
  main-thread work: the update before its first frame (two frames at most) and the longest spell while it moves (one
  frame at most). See docs/motion.md, "Frame budget". The goal is that every scenario passes.
- `make motion-composer` plays loading, answering, Undo and sending a decision in the composer (EMI-461).
- `make motion-arrive` plays the arrival and leaving scenarios on a longer fixture (docs/motion.md); `Motion` in Theme.swift holds the
  animation tokens and nothing else in `Sources/Prism` should write an animation literal.
- Without a Screen Recording grant, `--snapshot PNG` draws the window in-process and quits. Glass doesn't draw that way
  and neither does the split view's sidebar, so `--sidebar-only` (fixture only) hosts the sidebar alone for a capture;
  `--demo-pick N` stages option N of the `--select`ed question.
- The app icon is `Resources/Prism.icon` (macOS 26 Icon Composer format), compiled by `actool` in `make app`; Xcode
  must be installed. `make icon` redraws its art from `scripts/icon.mjs`. A plain `.icns` would sit in macOS 26's grey
  tile.
- `make ui-check` plays `scripts/ui-sample.json` on the fixture, sets hover, press, focus and selection inside the app, takes a
  still per step in the background and compares it with `ui/baselines`, which are local and not in git: `make ui-baseline` before a change, `make ui-check` after it (docs/motion.md).
- `make stress` writes worst-case fixtures into build/stress (scripts/stress-fixture.py): `big` (40 tracks, 120 sessions,
  30 open questions, 2000 messages, plus `replay.json`, a report every half second), `worst` (long, one-letter, emoji and
  non-Latin names, huge counts, missing fields) and `empty`. An idle window should sit near 0 % CPU on `big` (`top -l`).
- `PRISM_BODY_PROBE=1` makes `BodyProbe.hit` print `body NAME` to stderr on each body run (board, milestones, question
  and report cards, the composer, its question and option rows; `appear`/`disappear` per row button, by target). Run the binary on `big` with `--background --demo-script build/stress/big/replay.json` and count
  them: the replay's reports should add none to the board (EMI-504). The board reads `store.work`, the snapshot without
  the conversation; a board view that reads `store.snapshot` redraws on every chat message.
- Nothing animates forever through SwiftUI (`repeatForever`, a `TimelineView` at frame rate): each frame re-renders the
  whole window's display list on the main thread. The working spinner and the breathing dot are Core Animation layers
  (`Spinner`, `BreathingDot`); an idle window should leave the main thread near 0 %, not ~64 % as the SwiftUI breath did.
- A view reads the narrowest part of the store that it shows: `conversation`, `questions`, `tracks`, `needsYou`, `readyToLand`
  and `boardSummary` are each set only when they change, while `work` and `snapshot` change with every session's activity line
  (several times a second while agents work). Cards and rows that take a closure conform to Equatable in
  EquatableCards.swift and are built with `.equatable()`; compare `now` to the minute, since `store.now` is the clock.
  Each split-view column sits in `FillColumn`, so AppKit's minimum-size query measures nothing.
- Board rows move as one piece (`.geometryGroup()` in `BoardGroup` and `.arrives`): without it each text inside a row
  animates its own frame, slides apart from its card and is set again on every frame of the move.
- One spacing scale (`Space` in Theme.swift), native controls first, text never closer to a shape's edge than its corner
  radius.
