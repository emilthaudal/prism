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
sidebar and board and through the thin paper under the conversation. It is the only place colour is loud. Everything
on top of it is ink, greys, the accent and one magenta.

## Avoid

- Shadows, bevels and skeuomorphic controls; depth comes from glass and the wall.
- SF Symbol glyphs as status marks; status is the app's own dot, ring, short bar and diamond.
- Saturated colour outside the wall, the lane marks and the status colours.
- Magenta for anything that is not a decision for Emil.
- A fourth type size, a second family, bold (700+).
- The Mac's accent colour (`.accentColor`, `.link`): Prism's accent comes from `Theme.accent`.
- A control that is not an action on the thing (a close ×) drawn in the accent.
