# Spike: factory sessions on `claude -p` stream-json

7 Dec 2026, track `prism-stream-json-runner`, Claude Code 2.1.339. A spike, not a switch: nothing in the default path calls it.

**Question.** Can a session the desk starts run as one long-lived `claude -p --input-format stream-json --output-format stream-json` process with stdin kept open, instead of `claude --bg` with notes typed in through `claude attach`?

**Answer.** Yes, on all four mechanics: mid-turn messages, structured prompts, stream status and resume all work against a real claude. **But don't switch yet.** The trade costs two things today's `--bg` path has. First, a running turn no longer survives a `prism server` restart. Second, Emil can't `claude attach` into the session. Code mode (REPL) is also missing in print mode. See "Recommendation".

## What was built

- `internal/streamrun`: a generic runner. `Start` launches claude with `--replay-user-messages --permission-prompt-tool stdio` (and `--session-id` or `--resume`). `Send` writes a user line at once, whatever the session is doing. `Status` is read from the stream. `can_use_tool` control requests go to a `Decide` callback and are answered with a `control_response`.
- `internal/tracks/stream_runner.go`: the Prism bridge. `startStreamSession` writes the session's row up front with `StartDeskSession` (the id is chosen before launch). It maps stream events onto the same `SessionHook` events the hooks write. A permission prompt goes through `permissionCmd`, the `--bg` session's own PermissionRequest hook code, fed the request as hook JSON. So rules, "Emil allowed this before", time-outs and the decision queue all apply unchanged. Each AskUserQuestion question becomes a queue question with its options, and the answer goes back as `answers` in `updatedInput`.
- `TRACKS_STREAM_SESSION=1` on the process makes Emil's global `tracks permission` hook step aside (see finding 2).
- The check: `go test -tags realclaude -run TestStreamRunnerAgainstRealClaude -v ./internal/tracks`. It uses a temp `TRACKS_HOME`, the real `claude`, and Sonnet. It takes about 25 s. `STREAM_SPIKE_LOG=path` keeps the transcript.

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
