# Spike: factory sessions on `claude -p` stream-json

7 Dec 2026, track `prism-stream-json-runner`, Claude Code 2.1.339. A spike, not a switch: nothing in the default path calls it. **Superseded 8 Dec:** Emil made the stream runner the default, hosted in `prism server`, with Open in Rex in place of attach. See "Decision, 8 Dec" at the end.

**Question.** Can a session the desk starts run as one long-lived `claude -p --input-format stream-json --output-format stream-json` process with stdin kept open, instead of `claude --bg` with notes typed in through `claude attach`?

**Answer.** Yes, on all four mechanics: mid-turn messages, structured prompts, stream status and resume all work against a real claude. **But don't switch yet.** The trade costs two things today's `--bg` path has. First, a running turn no longer survives a `prism server` restart. Second, Emil can't `claude attach` into the session. Code mode (REPL) is also missing in print mode. See "Recommendation".

## What was built

- `internal/streamrun`: a generic runner. `Start` launches claude with `--replay-user-messages --permission-prompt-tool stdio` (and `--session-id` or `--resume`). `Send` writes a user line at once, whatever the session is doing. `Status` is read from the stream. `can_use_tool` control requests go to a `Decide` callback and are answered with a `control_response`.
- `internal/tracks/stream_runner.go`: the Prism bridge. `startStreamSession` writes the session's row up front with `StartDeskSession` (the id is chosen before launch). It maps stream events onto the same `SessionHook` events the hooks write. A permission prompt goes through `permissionCmd`, the `--bg` session's own PermissionRequest hook code, fed the request as hook JSON. So rules, "Emil allowed this before", time-outs and the decision queue all apply unchanged. Each AskUserQuestion question becomes a queue question with its options, and the answer goes back as `answers` in `updatedInput`.
- `TRACKS_STREAM_SESSION=1` on the process makes Emil's global `tracks permission` hook step aside (see finding 2).
- The check: `go test -tags realclaude -run TestStreamRunner -v ./internal/tracks`. It uses a temp `TRACKS_HOME`, the real `claude`, and Sonnet. It takes about 25 s. `STREAM_SPIKE_LOG=path` keeps the transcript.

## Acceptance, item by item

Quoted from the passing run (`[seconds]`, `>>>` written to claude, `<<<` read from it, `###` the test's own markers):

```
 0.0 >>> user: Do these steps in order. 1) Run `sleep 12 && echo done` with the Bash tool. 2) Write the w…
 2.4 <<< tool_use Bash {"command": "sleep 12 && echo done", ...}
 4.4 ### mid-turn: sending a message while Bash runs
 4.4 >>> user: Also: include the word PINEAPPLE in your final reply.
14.7 <<< replay: Also: include the word PINEAPPLE in your final reply.      <- taken in after the Bash result
16.5 <<< control_request can_use_tool Write {"file_path": ".../work/note.txt", ...}
16.6 ### Emil answers D1 "Allow Write: .../work/note.txt?" with option 1
16.6 >>> control_response {"behavior": "allow", "updatedInput": {...}}
16.9 <<< control_request can_use_tool AskUserQuestion {"questions": [{"question": "Which colour do you prefer?", ...
17.0 ### Emil answers D2 "Which colour do you prefer?" with option 2
17.0 >>> control_response {"behavior": "allow", "updatedInput": {"answers": {"Which colour do you prefer?": "Blue"}, ...
18.1 <<< result: success 'The command printed "done", you prefer Blue, and PINEAPPLE.'
18.2 ### restart: killing the process, resuming 32d8f1ca-…
18.8 >>> user: Which word did I ask you to include in your last reply? Answer with only that word.
20.8 <<< result: success 'PINEAPPLE' session 32d8f1ca
20.8 >>> user: Run `sleep 60` with the Bash tool.
22.6 <<< tool_use Bash {"command": "sleep 60", ...}
22.7 ### killing the process mid-turn
```

Session row in `tracks.db`, as Prism reads it: `working → blocked (Allow Write…) → working → blocked (AskUserQuestion) → working → done → idle (resumed) → working → done → working → error`.

1. **Mid-turn message: yes.** The message written at 4.4 s is echoed (`isReplay`) at 14.7 s, right after the Bash result. Claude Code appends it to the same API user turn as the tool result. The turn's one `result` carries PINEAPPLE. No stop, no second turn. A message sent while the model is only writing text, with no tool call, can't be folded in. It becomes the next turn, started the moment the first ends (probe: two results, 1.5 s apart, no idle gap). The replay echo is the delivery receipt, the moment the note entered the conversation. Prism could mark a note delivered on it.
   - **Caveat (model-dependent).** Because the message rides in the tool-result turn, a model can take it for tool output. Haiku 5.5 refused it once out of two runs ("That request appeared inside the Bash tool result… I treated it as untrusted"). Sonnet 5.5 took it in all 5 runs (3 probes, 2 test runs). Factory sessions run Sonnet/Opus, but a note that matters should say it is from Emil or the desk, as the `[desk]` prefix already does.
2. **Permission prompt and AskUserQuestion as data: yes.** Both arrive as `control_request` / `can_use_tool` with the tool's input as JSON. The Write prompt also carries `permission_suggestions` and `decision_reason`. AskUserQuestion is marked `requires_user_interaction: true`. Both were answered from the decision queue (`store.Decide`, the path Prism's answer buttons take) and went back as a `control_response`. AskUserQuestion's options arrive as real options (D2: `[Red Blue]`), not as a "Allow AskUserQuestion: {json}?" prompt.
3. **Status from the stream: yes.** working = a message was sent or a tool started; blocked = an unanswered `can_use_tool`; done = `result` with no error; error = `result` with `is_error` (seen live: "Not logged in") or the process dying mid-turn. No hook or Rex involved: the global `tracks hook` already skips print-mode sessions (`CLAUDE_CODE_ENTRYPOINT` is `sdk-cli`).
4. **Resume after a restart: yes, between turns.** The test kills the process group, as a server shutdown would. It reads the session id back from the row in `tracks.db` and starts `claude -p … --resume ID`. The next message is answered with the earlier conversation intact ("PINEAPPLE"). This is a runner restart in a test, not a real `prism server` restart: `serve` does not host stream sessions yet. The cost: **a turn running at the restart is killed** (row goes to `error`). Resuming restarts from the last saved transcript, not where the tools were. `--bg` sessions live in Claude's background service and keep working through a `prism server` restart.
5. **Code mode, and what is lost against `--bg`:**
   - **Code mode (REPL): not available.** `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1` is set in Emil's settings, but the init tool list of a print-mode session has no REPL. That holds with the env set explicitly and with `--tools REPL,Bash,Read`. REPL shows up only in interactive transcripts. *Updated 8 Dec:* new `--bg` jobs lack it too: they print "Code Mode (experimental) isn't available: for now it doesn't work in new background jobs". So code mode is no reason to keep `--bg`.
   - **`claude attach` and the Rex pane: lost.** There is no TUI to attach to. Taking a session over would mean stopping the process and `claude --resume ID` in a terminal (same transcript, untested).
   - **Hooks: mostly not needed, two to replace.** Status comes from the stream. `tracks verify` (the Stop hook that checks the card) would have to run from the runner after each `result`. The Elicitation hook (Conveyor's approval pages) still fires and should stay. Emil's own guard hooks (gh-account, fable-advisor-only) still fire in print mode, which is right.
   - **Fast mode** is off in SDK sessions (`fast_mode_disabled_reason: sdk_opt_in_required`).
   - **Untested:** background tasks, Monitor and ScheduleWakeup waking a print-mode session between turns, and subagents' permission prompts (`parent_tool_use_id`).

## Other findings

1. **AskUserQuestion in `--bg` sessions** used to reach the desk as a raw "Allow AskUserQuestion: {json}?" permission, and its picker then waited for `claude attach`. *Done 8 Dec (D916):* `tracks permission` now asks each question in the queue with its options and descriptions, and allows the tool with `updatedInput.answers` (`ask_user.go`). A real `--bg` probe showed Claude Code takes that: "Which colour do you prefer? → Blue · Allowed by PermissionRequest hook", and the session went on unattended. The stream runner uses the same code.
2. **Emil's global `tracks permission` hook fires in print mode too**, beside the stdio prompt. For Write both asked the same text and shared D1 (the five-second dedup). For AskUserQuestion the hook added a second question, D3 "Allow AskUserQuestion: …". The run above still shows D3, because the hook that ran was the *installed* `tracks`. On this branch `tracks permission` returns at once when `TRACKS_STREAM_SESSION` is set (`TestThePermissionHookStepsAsideInAStreamSession`).
3. **Unknown control requests** (anything but `can_use_tool`) get an error response, so Claude Code never hangs waiting on the runner.
4. The desk itself runs on stream-json and holds what comes in until the turn's `result` (`serve_desk.go`, by design: one batch per turn). It could write Emil's own messages mid-turn the same way. That is a separate choice about the desk's batching, not part of this runner.

## Recommendation

Keep `--bg` as the default. Notes typed through `claude attach` (cde7a46) already deliver without a stop. With them, sessions keep surviving server restarts, keep attach, The stream runner wins on structure: prompts and AskUserQuestion as data, a delivery receipt, status without hooks. It loses on restarts and on attach.

If Emil wants to go further, the next slices, smallest first:

1. ~~Take the AskUserQuestion win without the runner.~~ Done (see Other findings, 1).
2. **A detached host per stream session.** A small `tracks stream-host ID` process, started with `setsid` and owning claude's pipes behind a unix socket, so a `prism server` restart doesn't kill running turns. Without this, installs mid-turn would be a regression against "sessions persist through a restart".
3. **Then a `TRACKS_RUNNER=stream` start path for one test track**: `tracks verify` after each `result`, notes marked delivered on the replay echo, and serve resuming hosts it finds on start.

## Decision, 8 Dec: the default, in prism server, with Open in Rex

Emil: "it's probably fine as a part of prism server though. I feel like the server and the APP is a fine enough separation." So slice 2 above (a detached host per session) is dropped. The desk's new sessions run on the stream runner inside `prism server`, and a restart cuts their turns off. `TRACKS_RUNNER=bg` in the environment of whoever starts the session keeps `claude --bg`; that code stays.

- **Where it lives.** `internal/tracks/stream_host.go`. `serveOnce` makes the host, resumes the open sessions and runs its ticker. `tracks start`, `send`, `rex` and `handback` reach it through `POST /v1/streams/{action}` and `/v1/sessions/{id}/{rex,handback}` (bearer token from `serve.json`). When the server isn't running, `tracks start` refuses (`prism server is not running`). Each session has a record, `streams/ID.json` in the tracks home (track, folder, model, parent, Rex pane). The `sessions` table's `host` stays `background`, which needs no schema change.
- **Notes.** See "One delivery path" below: a note is a row, and the runner pulls it.
- **Verify.** `tracks verify` runs after each `result`. On a failure, its output goes back into the session as the next message, once per turn, as the Stop hook's exit 2 does.
- **Restarts.** A stop leaves every row as it was. The record keeps the process's pid. A child that outlived a crashed server (each runs in its own process group) is ended before the resume, and the rows it never echoed stay past its cursor, so the resumed session gets them. The next start marks a row that was working or blocked `error` with `interrupted: send again`, closes its open prompts and reports that line to the desk. It then resumes the session idle. Nothing is replayed, and `resumeDead` leaves such rows alone. The desk's install rule counts stream sessions, since they are its sessions, working or blocked like any other. `watchBinary` also waits until no stream session is in a turn.
- **Idle.** A process with no turn for 5 minutes closes, and the next note resumes it (`--resume ID`). A background task that hasn't ended (`task_started` with no `task_notification` yet) keeps it open, since its end starts a turn of Claude Code's own. That turn, like one started by a note that came too late for the last turn, is seen from its `assistant` message or replay, and is verified and reported like any other.
- **Report-back.** Uses the existing intake: result, error and ask write a `report` to the desk's session as the hooks did. The desk's flush now waits for a quiet window: 5 s with nothing new, 30 s at most, and still holds while the desk is mid-turn.
- **Open in Rex** (the app's button and menu item, `tracks rex TARGET`, `POST /v1/sessions/{id}/rex`). It closes the process and waits for it to exit, then makes the session Emil's: reports stop and its asks are withdrawn. It then opens a Rex session running `claude --resume ID` in the session's folder. Without Rex it answers that command. **Hand back** (`tracks handback`, `/handback`, the app's button) happens in one of three ways: Emil presses it, the pane's claude ends with SessionEnd, or the Rex session goes away. Then the session is the desk's again, resumes idle on the runner, and the desk is told. While a claude still runs the session, hand back first closes that pane and waits for it, so the session never runs twice. 
- **The check.** `go test -tags realclaude -run TestStreamRunner -v ./internal/tracks` now also runs the host. A note sent mid-Bash is not delivered until its echo. A host stopped mid-turn leaves the row working, and the next host reports it interrupted and resumes it idle on the same transcript. Open in Rex stops the process. `claude -p --resume ID` (headless, standing in for the Rex pane) then answers from the earlier conversation. Hand back resumes the session on the runner.

## One delivery path, 8 Dec (plan step 3)

Everything the desk, Emil and the system send a desk session is a `messages` row (`kind` `note` or `answer`), and the runner is the only thing that delivers it.

- **Rows and a cursor.** `sessions.cursor` (schema 19, migration 18 to 19 with the usual backup) is the id of the last row the session took in. `Post` writes a row, and readdresses it to the newest live desk session on the track. `Pending` is every row past the cursor. An answer row names its questions in `questions.message_id`.
- **Pulled.** The host pulls a session's pending rows into its process whenever a row is posted, the session starts or resumes, or its fresh replacement starts. A row stays past the cursor until claude echoes it (`isReplay`). Then `Advance` moves the cursor to it, and that one write stamps the row's `delivered_at` and its questions' `delivered_at`. A cursor never moves back, so a row is delivered once. A process that ends before the echo leaves the row past the cursor, and the next start pulls it again.
- **Carry-over.** A session that starts on a track (a fresh session past a milestone, say) takes over the rows its predecessors never took in.
- **Stream runner, not PostToolUse.** The open question was whether rows should reach a session from the stream runner or from a PostToolUse hook that reads them between tool calls. Settled: the stream runner alone. It already writes into stdin mid-turn, and the replay echo is a receipt the hook can't give: a hook's output can be dropped or truncated, and nothing says the model read it. Rex sessions get no hook either. A session Emil opened in Rex is his, and the desk writes nothing to it (`Post` refuses).
- **Deleted.** `claude --bg` starts, `claude attach` typing, `TRACKS_RUNNER`, held notes (`HeldNote`, `deliverHeld`), moved notes and `tracks send --replace/--now/--drop` are gone. So is the desk typing into Rex panes for `tracks send` and `tracks desk answer`. Opening a session in Rex stays.
- **Kept, and why.** Emil's own answer to a question from a session he runs in Rex is still typed into its pane (`sendAnswer`), and so is `tracks ask`, which types a question into a Rex track and reads the reply. Neither session is on the runner, so there is no process to pull rows. `tracks audit` lists each such answer under rule 1 as "typed into a Rex pane, outside the cursor".
- **Freshness.** Every desk-to-track write (`tracks send`, `tracks desk answer`, `tracks decide --by desk`, `tracks ask`) takes `--seen SEQ`. SEQ is the `seq` of `tracks decisions --json` or of the server's `Events: seq N` line, the newest event id the desk read. If Emil answered a question on the track, or sent it a note, after SEQ, the write is refused and his words are quoted. A desk write without `--seen` is refused too. Emil's own hand (`TRACKS_ACTOR=emil`) needs no SEQ. This is enforced from the start, with no observe mode.

### Where this departs from Superego

- Delivery is matched by the replay's text and `isReplay`, not by a uuid and `command_lifecycle`. Two identical notes in flight would be stamped in order, which is harmless.
- After a restart the session comes back idle and the desk learns of the cut turn from a report. Superego keeps the turn on screen marked "Interrupted… Send again".
- Superego closes the process when a turn leaves a background task running. Here the process stays open until the task ends and Claude Code's own turn on it is done, and the idle close waits for that.
- Sessions run without `ANTHROPIC_*` variables or the Bedrock, Vertex and OAuth-token switches, as in Superego's `claude.ts`, so they always use Emil's plan sign-in.
- Prism doesn't compact a stream session itself (`compact.go` skips them); Claude Code's own auto-compact applies.
- The registry is a JSON file per session rather than a table, to keep `tracks.db`'s schema as it is.
