# Next steps

Where each line of work left off. Work items live in GitHub issues; this file points at them.
Maintained by /checkpoint: one thread per branch, pruned when the branch merges.

## At a glance

- No active mission and no open threads. servicekit takes pushdowns from consumer missions (massrelay, mcpkit). Off-mission and ready: #15, #16 (P3). Parked with triggers: #12, #14, #23, #24.
- CI runs in `CI_MODE=local`: local-ci-serve on this Mac runs `make ci` for pushes and new heads of master, and a fork's PR still runs on GitHub. Dashboard: http://localci:7317, pipeline: http://localci:7317/pipeline.
- Likeliest next pushdown: panyam/mcpkit#267 (generic `RetryWithBackoff`), still `waiting` in mcpkit.
- This run: closed #21 as out of scope, since it asked for a Redis `EventStore`, and dropped its line. The auto-tagger note moved to CLAUDE.md. v0.2.19 is the latest full release.

## Across threads
