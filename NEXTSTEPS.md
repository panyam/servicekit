# Next steps

Where each line of work left off. Work items live in GitHub issues; this file points at them.
Maintained by /checkpoint: one thread per branch, pruned when the branch merges.

## At a glance

- No active mission and no open threads. servicekit takes pushdowns from consumer missions (massrelay, mcpkit). Off-mission and ready: #15, #16 (P3). Parked with triggers: #12, #14, #21, #23, #24.
- #21 asks for a Redis `EventStore` in this repo. ARCHITECTURE.md now says stores don't go here (PR #100), so decide whether to close it.
- CI runs in `CI_MODE=local`: local-ci-serve on this Mac runs `make ci` for pushes and new heads of master, and a fork's PR still runs on GitHub. Dashboard: http://localci:7317, pipeline: http://localci:7317/pipeline.
- Likeliest next pushdown: panyam/mcpkit#267 (generic `RetryWithBackoff`), still `waiting` in mcpkit.
- This run: PR #100 merged, with #98 and #99 closed on it. Dropped the v0.2.16 line, since later versions shipped.
- After a green master, `make tag-next` tags the next patch on its own, with no GitHub release. `git fetch --tags` before picking a version by hand.

## Across threads
