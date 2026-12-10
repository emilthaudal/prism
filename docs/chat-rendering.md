# Chat rendering: what Prism takes from opencode-rune

Track `prism-chat-rendering`, 10 Dec 2026. Read from github.com/anomalyco/opencode-rune at 9015443,
`crates/session-view` (Rust/Rune port of OpenCode Desktop's session timeline).

## Where Prism's track view is today

`GET /v1/sessions/{id}/transcript` (`foldLine`, `internal/tracks/serve_live.go`) folds a Claude
transcript into two roles: `user` (a prompt) and `assistant` (text plus a count of tool calls as
"N steps"). `TranscriptView` (`mac/Sources/Prism/ChatView.swift`) draws every `user` entry as
`EmilBubble`.

Fixed on this track:

- The compaction summary showed as a prompt sent to the track. It is now left out.
- The headless desk's `tracks send` was stored as `from_kind emil`. It is now `desk`.

Still wrong: in a desk session's transcript the desk's notes (`[desk] …`), the start prompt
(`/track NAME …`) and check wakes (`[check] …`, `[review] …`) all draw as Emil's bubble.

## What rune does that fits Prism

1. **Who sent each prompt.** Rune keeps the sender on each user message, and quotes and notices
   render apart from the user's own words. Prism could do this by matching each prompt
   against the session's `messages` rows: `from_kind` already says desk, Emil or system. Emil's
   words stay a bubble. The desk's notes and system wakes would be quieter rows, for example a
   one-line "Desk: …" that you click to open.
2. **Compaction as a quiet divider.** Rune (`compaction.rs`) draws a thin rule labelled
   Compacting, then Compacted. Pressing it opens the summary. Prism now hides the summary, so
   nothing shows that the agent lost its earlier context. A divider would show that.
3. **Name the work, not the count.** Rune labels a turn's folded tool group by what the agent
   did (`activity/label.rs`): "Edited 2 files · 3 reads, 1 command", "Explored 4 files,
   2 searches". Prism says "12 steps". The transcript already has the tool names, so
   `foldLine` can count them by kind.
4. **Fold long prompts.** Rune (`fold.rs`) shows only the first 8 lines of a prompt longer than
   12, fading into Read more / Show less, so copy still gets the whole text. `/track` start
   prompts with their milestone lists are this long.

Left out: streamed line reveal, per-session scroll recall, Mermaid and generated UI, subagent
cards, and the Working shimmer. Prism either has its own version (Arrivals, the activity label)
or doesn't stream token by token.

## Order

1 and 2 change what a reader thinks happened in the session, so they come first. 3 and 4 are
polish. Where an item has more than one way to look, it gets options in the app behind a flag,
as the repo's Design rule says.
