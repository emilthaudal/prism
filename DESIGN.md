# Prism: design

The character Prism is built to, and the board's model. Read it before changing any view in `mac/`; `~/.claude/skills/taste` holds the craft floor every project shares, and this page wins where they differ. Mockups: `docs/mockups/board-overview.html` (picked 12 Dec 2026: A, B and C; D as a diagnostic).

## Character

- **Feels:** a calm instrument on a lit wall: the gradient behind glass, the work in near-black, one loud thing where attention is owed.
- **Type:** SF Pro only (native). Weights 400 and 500; 600 for the window and board titles only; never 700. One family per panel; no rounded design in dense panels. Mono only for PR ids, branches and commands.

  | Role | Size / weight | Tracking |
  |---|---|---|
  | Board and window title | 17 / 600 | −0.012em |
  | Overview headline (two-tone) | 22 / 400 | −0.015em |
  | Pulse sentence (two-tone) | 15 / 400 | −0.01em |
  | Card name | 14 / 500 | 0 |
  | Card sentence, body | 13.5 / 400 | 0 |
  | Meta, counts, times | 12 / 400, tabular digits | 0 |
  | PR id | 11.5 mono / 400 | 0 |

- **Hierarchy is tone first.** A sentence leads in ink and goes on in grey at the same size and weight. Emphasis is darker ink, never bold.
- **Palette** (each colour has one role):
  - Ink `#141418` (dark `#F1F1F4`); greys `#5D5D66`, `#8E8E97`, `#B4B4BC` for rank. No `#000` or `#FFF` text.
  - `Theme.question` pink: needs you. `Theme.warn` amber: waits on someone else, or stale (no move for 6 h). `Theme.done` green: an agent working, a step passed. `Theme.alert`: failed.
  - Lanes (pink, amber, teal, blue, violet) name a track and nothing else. They are given in board order among open tracks, so no two open tracks share one until there are more than five.
- **Signature:** the wall gradient. Inside content it appears once on a screen: a ring around whatever holds the most work (the bottleneck stage in Flow, the question you owe on the board). Nowhere else.
- **Surfaces:** depth from fill steps and a 1 px ring (`Theme.hairline`), never drop shadows; Liquid Glass for chrome. Card radius 12, inner padding ≥ radius.
- **Marks:** the app's own four, one set everywhere, no SF Symbol status glyphs: dot = an agent working (breathes), ring = waiting on someone else, diamond = needs you, short bar = quiet.
- **Motion:** `Motion` tokens only. State changes 150–250 ms; a PR that changes stage slides its fill along the pipe (`Motion.settle`); a card's sentence crossfades; nothing moves on hover; reduced motion respected.
- **Avoid:** semibold on every label, raw tool names or check syntax on screen, middle-truncated repo paths, bordered buttons for links, drop shadows on cards, a second accent colour, numbers without tabular digits.

## Words on screen

Prism never shows an internal: tool names read as what the agent does (`Activity`), a check reads as what it waits for ("Wakes when #6133 is approved"), a PR reads as `repo #N` with the owner and `-service` suffix dropped, a Jira key as a chip. An unknown tool reads "Working". Times are relative ("14h", "now") on cards and absolute ("08:10") in lists.

## The board's model

Every open track has exactly one **holder**, derived in DeskCore in this order, first match wins:

1. **You:** an open question on the track, or a blocked session.
2. **Agent:** a session of the track is working.
3. **Others:** `waiting_on` names a person or team.
4. **A PR stage:** the check waits on a PR (`pr N green` → CI, `approved` → Review, `merged` → Approved), else the least advanced PR the track follows that isn't done.
5. **Watching:** a check on something that isn't a PR (CI on a branch, a measurement).
6. **Stalled:** none of the above: nothing will wake the track. Shown amber, never hidden.

A PR's **stage** is one of CI, Review, Approved, Staging, Production, from `track_prs` state and deploy state; "since" is when it entered that stage.

- **Card (A):** name, lane, last-moved time (amber past 6 h); the holder as a two-tone sentence with its mark; the headline; the PRs with a five-step pipe; the milestones as one progress line with the next step in full. Open: the checklist with reached times, "Wakes when", Jira chips.
- **Pulse (B):** one sentence ranking the portfolio (needs you, then the bottleneck), a flow bar of PRs by stage, "Since you looked" (newest first, four lines).
- **Flow (C):** `⌘2` or a board wider than 720 pt. Rows are tracks, columns Agent · You · Others · CI · Review · Approved · Staging · Production. Every open track shows its holder token plus its PR tokens, so no track is ever off the grid; a stalled track's row is amber. The column holding the most work, longest, gets the signature ring.
- **Timeline (D):** a diagnostic, not a daily view: Window ▸ Timeline. The last 12 hours per track from the event log, for finding stuck tracks and tool faults.
