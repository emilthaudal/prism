# Prism: character

The taste skill's craft rules are the floor; this is what makes a Prism screenshot Prism's. Tokens live in
`Sources/Prism/Theme.swift`; this page says what each is for. Where they disagree, fix one of them.

**Feels:** a calm native Mac work window you can sit in all day. Glass over one soft prism wall, with one loud
colour, magenta, which means "Emil, this is yours".

## Type

SF Pro (the system face), because a dense work tool uses one family and Prism is native. Three sizes. Weights: 600 for window and board titles and decisions, 500 for a track's name, 400 for everything else;
nothing at 700 or `.bold`. Digits are tabular wherever they count or tell time:

| Token | Size | Role |
| --- | --- | --- |
| `prismTitle` | 15 pt rounded semibold | A column's title (Board), a track's name heading the conversation |
| `prismQuestion` | 13 pt rounded semibold | A decision, wherever it is drawn. Rounded is kept for titles and decisions |
| `.body` | 13 pt regular | All other text |
| `prismMeta` / `.subheadline` | 11 pt, tabular digits | Times, ages, counts, stats, labels beside text |
| `prismDisplay` | 20 pt regular, −0.015em | Only the overview's one headline sentence (Flow), set two-tone. Nowhere in the dense columns |
| `prismMono`, `prismCode`, `prismID` | 11 / 13 pt SF Mono | Code spans, ids, branches |

**Hierarchy lever: tone.** Weight is kept for titles, decisions and track names. Everything else ranks by tone: ink, `.secondary`, `.tertiary`;
and a row leads with its name in ink, the rest in `.secondary` (`queue-api finished`), as Rex does it.

## Palette

Ink carries a cool violet cast (`#141418`, not `#000`). Text that follows ink uses the system's hierarchical
`.secondary` and `.tertiary`, on purpose: on Liquid Glass they get vibrancy, which a fixed tinted grey loses.

| Token | Light | Dark | Role |
| --- | --- | --- | --- |
| `ink` | `#141418` | `#F1F1F4` | Text that leads; Emil's own bubbles; the primary button |
| `.secondary` | system | system | Text that follows: the rest of a row, details, labels |
| `.tertiary` | system | system | Hints, placeholders, what is not live |
| `accent` | = `ink` | = `ink` | What acts or is chosen: a staged answer, the selected card, a link |
| `question` | `#D61F69` | `#FF2E7E` | **Only** a decision waiting for Emil: its mark, pill and count |
| `alert` | `#D63A1A` | `#FF6B4A` | Something failed |
| `warn` | `#B26A00` | `#F5A524` | Usage past 75 %, queued, a notice to read |
| `done` | `#13985A` | `#3DD68C` | Merged, landed, finished |
| lanes | pink, amber, teal, blue, violet | same | Handed out in board order among open tracks (`Lanes`), so five open tracks never share one. A track's identity: its lane chip, tree line and working ring. Never status |
| `paper` | white 38 % | `#16161A` 42 % | The veil under the conversation (decided; fix text, not the veil) |
| `hairline` | ink 9 % | ink 9 % | Every structural line and card edge |

A status word in a `Pill` sits 30 % toward ink from its mark, so it reads as text (Superego's `status-*-text`).

**Accent is ink (Emil, 8 Dec 2026):** picked over magenta and the Mac's system blue, so magenta stays the only loud
colour on the glass. What is chosen reads by weight and fill, not hue.

## Signature

**The prism wall**: an angular gradient of the five lane colours, blurred to a wash, seen through Liquid Glass in the
sidebar and board and through the thin paper under the conversation. It is the only place colour is loud, with one
exception inside content: in the Flow overview, a thin ring of the same gradient around the stage holding the most work,
longest (the bottleneck). Once per screen, never as decoration. Everything
on top of it is ink, greys, the accent and one magenta.

## Words on screen

Prism never shows an internal. A tool name reads as what the agent does (`Activity`; unknown reads "Working"), a check
as what it waits for ("Wakes when #6133 is approved"), a PR as `repo #N` (`PRName`: owner and a trailing `-service`
dropped, never middle-truncated), a Jira key as a quiet chip. Times are relative on cards ("14h", "now") and absolute in
lists ("08:10").

## The board's model

Mockups: `docs/mockups/board-overview.html` (picked 12 Dec 2026: A card, B pulse, C Flow; D is a diagnostic).

Every open track has exactly one **holder**, derived in DeskCore, first match wins:

1. **You**: an open question on the track, or a blocked session. Mark: diamond, `question`.
2. **Agent**: a session of the track is working. Mark: dot, `done` green, breathing.
3. **Others**: `waiting_on` names a person or team. Mark: ring, `warn`.
4. **A PR stage**: the check waits on a PR (`pr N green` → CI, `approved` → Review, `merged` → Approved), else the
   least advanced PR the track follows that isn't done. Mark: ring, `warn`.
5. **Watching**: a check on something that isn't a PR (CI on a branch, a measurement). Mark: ring, `warn`.
6. **Stalled**: none of the above; nothing will wake the track. Mark: short bar, `warn`; never hidden.

A PR's **stage** is CI, Review, Approved, Staging, Production or done, from `track_prs` state and deploy state; "since"
is when it entered that stage. A track whose last move is over 6 h old shows its time in `warn`.

- **Card (A):** lane chip, name, last-moved time; the holder as a two-tone sentence with its mark; the headline; the PRs
  each with a five-step pipe; the milestones as one progress line with the next step in full. Open: the checklist with
  reached times, "Wakes when", Jira chips.
- **Pulse (B):** top of the board. One two-tone sentence ranking the portfolio (needs you first, then the bottleneck), a
  flow bar of PRs by stage, and "Since you looked" (newest first, four lines). Replaces the Away digest.
- **Flow (C):** `⌘2`, or a board wider than 720 pt. Rows are tracks; columns Agent · You · Others · CI · Review ·
  Approved · Staging · Production (You and Others shrink to a gutter when empty). Every open track shows its holder
  token plus its PR tokens, so no track is ever off the grid; a stalled row is `warn`. The bottleneck column gets the
  signature ring.
- **Timeline (D):** a diagnostic window (Window ▸ Timeline), not a daily view: the last 12 hours per track from
  `/v1/events`, for finding stuck tracks and tool faults.
- **Motion:** `Motion` tokens only. A PR changing stage slides its fill along the pipe (`Motion.settle`); a holder
  change crossfades the sentence and morphs the mark; nothing moves on hover.

## Avoid

- Shadows, bevels and skeuomorphic controls; depth comes from glass and the wall.
- SF Symbol glyphs as status marks; status is the app's own dot, ring, short bar and diamond.
- Saturated colour outside the wall, the lane marks and the status colours.
- Magenta for anything that is not a decision for Emil.
- A fifth type size, a second family, bold (700+).
- Raw tool names, check syntax or full repo paths on screen.
- The Mac's accent colour (`.accentColor`, `.link`): Prism's accent comes from `Theme.accent`.
- A control that is not an action on the thing (a close ×) drawn in the accent.
