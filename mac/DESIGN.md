# Prism: design

The authority for how Prism looks and reads (rewritten 12 Dec 2026 after the board review; it replaces the 8 Dec
character where they differ). The taste skill's craft rules are the floor. Tokens live in `Sources/Prism/Theme.swift`;
where code and this page disagree, fix one of them. Mockups: `docs/mockups/board-overview.html`.

**Feels:** a calm instrument on a lit wall: the prism gradient behind glass, the work in near-black, one loud thing
where attention is owed.

## Type

SF Pro only, not rounded: Prism is native and a dense work tool uses one family. Weights 400 and 500; 600 for the
window and board titles only; never 700 or `.bold`. SF tracks itself by size, so no manual tracking below 17 pt.
Mono only for PR ids, branches, commands and code.

| Token | Size / weight | Role |
| --- | --- | --- |
| `prismDisplay` | 22 / 400 | The Flow overview's one headline sentence, two-tone. Nowhere in the dense columns |
| `prismStat` | 28 / 500, tabular digits | A stat's number at the Flow header's trailing edge. Nowhere else |
| `prismTitle` | 17 / 600 | Window and board titles, a track's title heading the conversation |
| `prismLead` | 15 / 400 | The board's pulse sentence, two-tone |
| `prismName` | 14 / 500 | A track's name on a card, in the sidebar and on Flow rows |
| `prismQuestion` | 13 / 500 | A decision, wherever it is drawn |
| `.body` | 13 / 400 | All other text |
| `prismMeta` | 12 / 400, tabular digits | Times, ages, counts, stats, labels beside text |
| `prismMono`, `prismID`, `prismCode` | 11.5 / 13 mono | PR ids, branches, decision ids, code spans |

**Hierarchy is tone first.** A sentence leads in ink and goes on in grey at the same size and weight (`queue-api
finished`, the card's holder sentence, the pulse). Emphasis is darker ink, never bold.

## Palette

Every colour has one role. Greys are tinted toward the ink's violet cast and fixed, not the system's `.secondary`.

| Token | Light | Dark | Role |
| --- | --- | --- | --- |
| `ink` | `#141418` | `#F1F1F4` | Text that leads; Emil's own bubbles; the primary button |
| `ink2` | `#5D5D66` | `#B4B4BD` | Text that follows: the rest of a sentence, details, labels |
| `ink3` | `#8E8E97` | `#85858E` | Meta, hints, what is not live |
| `ink4` | `#B4B4BC` | `#5C5C64` | Faint marks, empty pips, placeholders |
| `accent` | = `ink` | = `ink` | What acts or is chosen (decided 8 Dec: not magenta, not system blue) |
| `question` | `#D61F69` | `#FF2E7E` | **Only** what needs Emil: its diamond, pill and count |
| `warn` | `#B26A00` | `#F5A524` | Waiting on someone else, stale (no move for 6 h), stalled, usage past 75 % |
| `done` | `#13985A` | `#3DD68C` | An agent working; a step passed; merged, landed, finished |
| `alert` | `#D63A1A` | `#FF6B4A` | Something failed |
| lanes | pink, amber, teal, blue, violet | same | A track's identity only, never status. Handed out in board order among open tracks (`Lanes`) |
| `paper` | white 38 % | `#16161A` 42 % | The veil under the conversation (decided; fix text, not the veil) |
| `hairline` | ink 9 % | ink 9 % | Every structural line and card edge |

A status word in a `Pill` sits 30 % toward ink from its mark, so it reads as text. No `#000` or `#FFF` text.

## Signature

**The prism wall**: an angular gradient of the five lane colours, blurred to a wash, seen through Liquid Glass in the
sidebar and board and through the paper under the conversation. Inside content it appears once per screen: a thin ring
of the same gradient around the Flow stage holding the most work, longest (the bottleneck).

## Surfaces, marks and motion

- Depth from fill steps, glass and a 1 px `hairline`; never drop shadows or bevels. Card radius 12, inner padding at
  least the radius.
- Marks are the app's own four, one set everywhere, never SF Symbols: **dot** an agent working (breathes), **ring**
  waiting on someone else, **diamond** needs you, **short bar** quiet or stalled.
- `Motion` tokens only. State changes 150–250 ms. A PR changing stage slides its fill along the pipe
  (`Motion.settle`); a holder change crossfades the sentence and morphs the mark; nothing moves on hover; reduced
  motion respected.

## Words on screen

Prism never shows an internal. A tool name reads as what the agent does (`Activity`; unknown reads "Working"), a check
as what it waits for ("Wakes when #6133 is approved"), a PR as `repo #N` (`PRName`: owner and a trailing `-service`
dropped, never middle-truncated), a Jira key as a quiet chip. Times are relative on cards ("14h", "now") and absolute in
lists ("08:10"). A track shows its headline, not its first prompt.

## The board's model

Every open track has exactly one **holder**, derived in DeskCore, first match wins:

1. **You**: an open question on the track, or a blocked session. Diamond, `question`.
2. **Agent**: a session of the track is working. Dot, `done`.
3. **Others**: `waiting_on` names a person or team. Ring, `warn`.
4. **A PR stage**: the check waits on a PR (`pr N green` → CI, `approved` → Review, `merged` → Approved), else the
   least advanced PR the track follows that isn't done. Ring, `warn`.
5. **Watching**: a check on something that isn't a PR (CI on a branch, a measurement). Ring, `warn`.
6. **Stalled**: none of the above; nothing will wake the track. Short bar, `warn`; never hidden.

A PR's **stage** is CI, Review, Approved, Staging, Production or done, from `track_prs` state and deploy state; "since"
is when it entered that stage. A track whose last move is over 6 h old shows its time in `warn`.

- **Card (A):** lane chip, name, last-moved time; the holder as a two-tone sentence with its mark; the headline; the PRs
  each with a five-step pipe; the milestones as one progress line with the next step in full. Open: the checklist with
  reached times, "Wakes when", Jira chips and other links.
- **Pulse (B):** top of the board. One two-tone sentence ranking the portfolio (needs you first, then the bottleneck), a
  flow bar of PRs by stage, and "Since you looked" (newest first, four lines). Replaces the Away digest.
- **Flow (C):** `⌘2`, or a board wider than 720 pt. Rows are tracks; columns Agent · You · Others · CI · Review ·
  Approved · Staging · Production (You and Others shrink to a gutter when empty). Every open track shows its holder
  token plus its PR tokens, so no track is ever off the grid; a stalled row is `warn`. The bottleneck column gets the
  signature ring.
- **Timeline (D):** a diagnostic window (Window ▸ Timeline), not a daily view: the last 12 hours per track from
  `/v1/events`, for finding stuck tracks and tool faults.

## Avoid

- Semibold on every label; bold (700+); a size outside the table; a second family; rounded type.
- Raw tool names, check syntax or full repo paths on screen; middle truncation.
- Shadows, bevels, skeuomorphic controls; bordered buttons for links.
- SF Symbol glyphs as status marks.
- Saturated colour outside the wall, the Flow ring, the lane marks and the status colours; magenta for anything that is
  not Emil's.
- The Mac's accent colour (`.accentColor`, `.link`) or system `.secondary` greys: use `Theme.accent` and `ink2`–`ink4`.
