# tracks: how we build it

Emil decided on 2026-11-24 to build tracks and the desk with more risk and faster iteration: fewer adversarial reviews, and more judging by how it feels in use. This overrides the default tier process (in a global `~/.claude/CLAUDE.md`, else the Tiers section of `skill/track/SKILL.md`) for this repo only.

- **Pane, skills, prompts, docs, keys, wording:** tier 1. Make the change, read your own diff, merge, and Emil uses it.
- **Code that types into agents, writes `tracks.db` or runs unattended (hooks, launchd, resume):** one completion check at the end, no reviewer. Act-on covers only what is hard to undo: losing or corrupting `tracks.db`, the desk acting on a track it doesn't own, or anything that reaches outside tracks (a merge, a deploy, a push, another repo). Every other finding is a note in the PR body, not a fix round. No second round, and no probing end-to-end runs.
- **Schema migrations of `tracks.db`:** take a verified backup first, as `tracks migrate` does. That backup is the safety net, not more review.
- **Slices are small and fix-forward.** Merge, use it for a day, note what felt wrong, and make that the next slice. A revert is cheap; a week of hardening before anyone used it is not.
- **Don't harden edge cases nobody has hit.** Fix a case when it happens in use, not when a reviewer imagines it.

**Who merges.** Desk sessions stop at a commit on their branch. The desk merges a finished branch into `main` itself, when the rules above let that work merge, and pushes `main` to `origin` (Emil, 25 Nov). It then installs `main` (`make install install-skills`, which restarts `prism server`) when none of its sessions is working or blocked, and no standing order holds installs back (Emil, 12 Dec: he does not run installs; the desk asks him only when an install would stop ongoing work, and a schema change of `tracks.db` migrates behind its verified backup); it closes its own finished tracks, which Emil reopens with `u` in the handled log (EMI-415). Prism.app installs follow the same rule (ask only if he is using the app); anything Emil starts himself stays his.

The structural guards stay and do the safety work instead of review: desk tracks stop at a commit or a PR, confirm pages, GitHub branch protection, and auto mode.

## Design

- For design choices, build two to five options in the real app behind a launch flag with a picker. Emil picks by using them; the other options, the flag and the picker are removed in the same slice. Record each pick on the design page and on its Linear issue.
- The wall gradient shows through the conversation under a thin veil (`Theme.paper`), and that is decided. Fix hard-to-read text in the text or the card, not the veil.
- Status marks come from the app's own shapes (dot, ring, short bar, diamond): one set across sidebar, conversation and board, and no SF Symbol glyphs.
- "Feels physical" means quality of feel inside the gradient and Liquid Glass identity: no bevels, shadows or skeuomorphic controls. When Emil names a reference, ask what quality he means.
