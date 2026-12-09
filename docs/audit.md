# tracks audit

`tracks audit` checks `tracks.db` against the six rules of the agent coordination plan (step 2) and lists every break, grouped by rule. It is the eval for the coordination work: a slice that doesn't lower a rule's count, or raises one, is wrong. Run it after every install.

## Command

- `tracks audit [--since DURATION | --from TIME] [--json]`. The window ends at the newest row in the database and starts `--since` before it (default `14d`; any Go duration or whole days such as `3d`), or at `--from` (`2006-01-02`, `2006-01-02T15:04` in local time, or RFC 3339).
- Text output: a summary line with the count per rule, then each rule with its findings. A finding shows its time, D id (and the earlier D id for rule 2), track, message ids, session, and a one-line why.
- `--json`: `{from, to, counts: {"1": n, …}, findings: [{rule, at, track, d, earlier_d, messages, session, now, why}]}`.
- It only reads: it opens `tracks.db` with SQLite's `mode=ro`, never migrates, and calls nothing else (no Rex, gh, Claude or network). On the real database it takes under a second.

## What the data holds, and the proxies it forces

- **Answers** are rows of `questions` with `answered_at`, `answered_by` (`emil`, `desk`, `conveyor`) and `delivered_at`. Only a track agent's own questions (`from_kind = agent`) are delivered to a session.
- **"Delivered"** means a different thing on each path. Typed into a Rex pane: `delivered_at` is stamped when the text was typed, which can be before the agent reads it. Held for a busy or background session: a `messages` note from `emil` that starts "Emil's answer" carries it, and the note's `delivered_at` is when the session got it (EMI-526). The audit takes `questions.delivered_at`, and where a carrying note exists, the note too: a note stamped within 2 s of the answer, to a session of the same track.
- **Desk sends** are `messages` notes `from_kind = desk` (and `system` for rule 3) to a session of the track, without the `/track NAME` first prompt, plus the desk's chat replies in `conversation` (role `desk`).
- **Parked and closed.** A track is parked from a `mode parked` event until its next `mode` or `open` event, and closed from a `close` event (or `closed_at`) until an `open` event. An answer of Emil's that tells a track to park also parks it, even when the mode never changed: the answer text, or the picked option's label, contains "park", "parked" or "parking", and not after "don't", "do not", "not", "no need to" or "never". Such a park ends at the next `mode` or `open` event or at Emil's next answer on the track.
- **What the desk has seen.** Prism server tells the desk of answers to its own questions (`answeredLines`), but never of Emil's answers to a track's own asks: the desk sees those only by reading `tracks.db`, which leaves no trace. So "an answer the desk hadn't seen" is read from what the desk wrote, below.
- **Card history** is not kept: `check_text` and `waiting_on` hold only today's values. Rule 5 therefore judges the past by what happened next, and today by the card.

## The rules

### 1. Every answer reaches its session exactly once

An answer to a track agent's question, older than 10 minutes, is judged by the cursor model when a row carries it (`questions.message_id`, schema 19 on). It breaks the rule when:

- its row is past its session's cursor: the session never took it in;
- (not a finding) answered after the first answer that went out as a row, with `delivered_at` and no row: it went back through the hook's reply (a permission prompt, a Conveyor confirm) or to no session ("Close this track?"), so there is nothing to take in. Until 9 Dec the audit flagged these as typed into a Rex pane; that path is gone.

A row can't be taken in twice: the cursor only moves forward. Older answers, with no row, are judged as before. They break the rule when:

- it has no `delivered_at` (never stamped delivered);
- it has `delivered_at` but the note that carries it was never delivered (still held). Both stamps exist on D951: the question says delivered at 19:26, while note #2648 with "park" stayed held;
- the same answer note (same track, same text) was delivered twice;
- a desk or system note to the track says "answered D<n>" for a question of that track whose answer had already reached the session (`delivered_at` before the note): the desk passed it on a second time.

Not counted: answers typed straight into a pane that left no message row can't be checked for a second delivery.

### 2. No question is raised again once answered

A question on a track breaks the rule when an earlier question on the same track:

- has the same normalised text (lower case, punctuation and D ids dropped) and was answered before the new one was raised, was still open then, or had closed unanswered (the ask came back after its first copy was dropped); or
- was answered before the new one was raised and shares at least 60% of its words (Jaccard over words of three letters or more, at least four on each side), names the same numbers (PR numbers, shas, versions: "deploy #682" and "deploy #683" are different questions), and the new one isn't a hook prompt (permission, MCP approval, AskUserQuestion), which only count on the same text.

Each repeat is listed once, against the newest earlier copy. No model reads the text; "same meaning" is only these two cheap tests.

### 3. Nothing is sent to a parked or closed track

A desk or system note to a session of the track breaks the rule when it was written while the track was parked or closed, or written before and delivered after the track was parked or closed. A desk-owned session started while the track was parked or closed breaks it too. Emil's own notes don't count: Emil writing to a parked track is him unparking it.

### 4. No desk send lands after an answer it hadn't seen

A desk send breaks the rule when:

- **overtaken:** a desk note to a track was written before one of Emil's answers on that track, and delivered after the answer reached the session, so the session read the desk's stale note last; or
- **calls an answered question open:** a desk note or desk chat message names a D id Emil had answered before the message was written, in a sentence that says it still waits on him ("still open", "still waiting", "is open", "waits on you", "waiting on/for you", "is with Emil", "in your queue", "needs your answer"), and the same sentence doesn't say it was answered, confirmed, approved, no longer open or closed.

### 5. No session waits with nothing that would wake it

- **In the window:** a desk-owned session ended (`ended_at`) while its track was neither parked nor closed and had no question open for Emil, and the first thing to reach the track after that was a desk note or a new session (the desk or Emil by hand), more than an hour later; or nothing reached it at all and the track is still open. A `[check]` or other system note, an answer from Emil, or a mode, close or open event counts as a wake by itself, and clears it.
- **Now:** a desk-owned open track, not parked, whose newest session isn't working and was last updated more than 10 minutes ago, with no open question, no `check:` and no `waiting_on`. These findings carry `now` and are shown whatever the window.

Not counted: a check that errors on every run (its errors live in `check_errors.json`, not the database), and Emil's own sessions, which wait for Emil.

### 6. Milestones follow the work

Read from the state at the end of the log, for each open track with milestones; these findings carry `now` and are shown whatever the window.

- **Card ahead of its milestones:** the card was last written more than 24 hours after the milestones last changed. The change is the newest `milestones` event (a set, tick or untick), else the newest reached time, else the card's start. Card history is not kept, so the card's `updated_at` (any write to it) stands for "the card moved on".
- **Ticked out of order:** a milestone is reached while an earlier one is not, or at a time before an earlier one was reached.
- **Too long:** more than seven milestones.
