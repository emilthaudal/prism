# loop-log

## Changes
- Turn 1: desk no longer gets "finished"/"stuck" idle signals for parked tracks (idleSignal returns early on mode parked, desk_stuck.go); test TestAParkedTrackSaysNothingWhenIdle, `go test ./internal/tracks -run 'Idle|Parked|Stuck|Finished'` passes (12s). Not measured on live desk log.

## Decisions for Emil
- Treated "repeated finished for a parked track" as: parked tracks should be silent to the idle watch. The re-flag key also includes the session's UpdatedAt, so a touched session can repeat; left as is until seen in use.

# Dec 7 loop (prism-self-improvement-dec7, branch worktree-prism-self-improvement-dec7)

## Changes
- Turn 1: new check kind `at YYYY-MM-DD HH:MM` (local) turns yes once its time comes, so a track waiting on a registry release-age gate or a known day can wake itself (check.go, skill/track/SKILL.md, README). Tests: TestParseCheck (valid + 5 hostile forms), TestAtCheckIsYesOnceItsTimeHasCome; full `go test ./internal/tracks` green after also fixing TestGhEventDeadListenerRestarts, which failed on this machine because TRACKS_GH_ACCOUNTS leaked into it (pre-existing, 3/3 fails before, passes after).
- Turn 2: Emil's own sessions stay in Prism's sidebar after their branch lands, so the track row's menu, the transcript's owner bar and `g` can give them back (Board.swift Sidebar.init dropped every landed session, which is why prism-self-improvement had no Give Back). Test aLandedSessionStaysListedWhileItIsEmilsSoHeCanGiveItBack; `make test` 177/177 green. Not seen in the running app (no install).
- Turn 3: gap 3 was not lost delivery: tracks.db shows D896 and D900 stamped delivered at 13:49:35, both carried by the held note (msg 2370) to stalled-prs-dec7's new session. The real flaw: an answer in Emil's own words went out bare ("you close it") with no ask quoted, so in a note that carried several answers it named nothing; the desk then re-sent it. Now worded answers go out as "Emil's answer to your ask N, "…": words", both when typed at once (decisions.go) and when queued (serve_deliver.go typedAnswer). Test TestEmilsWordsReachTheSessionWithTheirAsk fails before (got "you close it"), passes after; full `go test ./internal/tracks` green.
- Turn 4: the stuck watch judged every done desk session of a track, ended runs included, so as-1668-finish said the same "stuck" line five times at 15:35:27 (conversation 3908-3912, one per ended run). Now only a track's newest session can flag it (desk_stuck.go newestPerTrack). Live tracks.db today: 19 older done desk sessions on 6 open tracks would each have echoed their track's flag; now 0. Test TestOnlyATracksNewestSessionSpeaksForIt; full `go test ./internal/tracks` green.
- Turn 5 (beyond the four gaps, from check.log): the issue sync failed for every key of tracks whose dir is the folder ~/Developer/wag ("not a git repo with an origin", 13 errors every 10-minute run, so their Jira issues never moved). It now lists the recent PRs of the repos the track names (PR links and milestone PRs), once per repo per run, and matches keys locally. Dry run of the branch build on live tracks.db: 0 such errors (was 13), and 12 issues on security-bumps-dec7 and stalled-prs-dec7 would move. Test TestIssuePRsInTheReposATrackNames; full Go suite green on the branch (mac/ unchanged since turn 2's 177/177).

## Decisions for Emil
- Gap 1 split: a set-time wake (`at ...`) ships first; a check that polls a registry for a version's release age is left until a set time proves too coarse, since the gate's clear date is known when the track starts waiting.
- `at` takes a full local date and minute only, no bare `HH:MM`: a daily time would flip back to no each midnight and wake the track a second time.
- The card template's `check:` comment still lists only pr/ci forms; changing it would re-render every card and four fixtures for a hint the skill already gives.
- Gap 2: chose to keep Emil's landed sessions listed rather than add Give Back to the board's landed cards: the sidebar row already carries the menu, the owner bar and the key. They leave once given back; a pile-up of his landed sessions would show it, not yet seen.
- Gap 3: the goal's premise (D896/D900 undelivered) was a reading inside the one-minute hold before the new session stopped; delivery across the handover works, so I fixed the bare worded answer instead and ticked the milestone on that basis.
- Gap 4: the repeat was five old sessions flagging at once, not a re-flag over time; I fixed that and did not change the per-turn re-flag key.
- Turn 5: once installed, the next tracks check moves those 12 Jira issues (AS-1727…AS-1991, LAI-532/562/563) as the dry run lists; status moves on a track's own tickets need no ask under the track skill, so I left it to the install. The fallback reads only the 100 newest PRs per repo, so a key whose PR is older is not found; not seen yet.
- Turn 6: chose a run stamp over chasing the claude-not-found wakes, since nothing shows they still happen. The stamp goes to stderr, so a by-hand `tracks check` shows it too. If the wake failures recur after install, the stamps will date them and that becomes a slice.
