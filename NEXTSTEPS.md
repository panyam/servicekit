# Next steps

Where each line of work left off. Work items live in GitHub issues; this file points at them.
Maintained by /checkpoint: one thread per branch, pruned when the branch merges.

## At a glance

- 2026-12-10: CI runs in `CI_MODE=local` on local-ci v0.5.0 (PR #78): local-ci-serve on this Mac runs `make ci` for pushes and new heads of main, and a fork's PR still runs on GitHub. Dashboard: http://localci:7317, pipeline: http://localci:7317/pipeline.
- No active mission and no open threads. servicekit takes pushdowns from consumer missions (massrelay, mcpkit). Off-mission and ready: #15, #16 (P3). Parked with triggers: #12, #14, #21, #23, #24.
- 2026-12-18: v0.2.16 shipped PR #95 (#69, #72, #84, #93, #94, the JSONGet fix) with goutils v0.1.20. Dependents still require older servicekit versions, and each picks up v0.2.16 at its next dagbump cascade.
- Likeliest next pushdown: panyam/mcpkit#267 (generic `RetryWithBackoff`), still `waiting` in mcpkit.
- This run: dropped the trpc-release line (v0.2.14 shipped trpc), the #72 flake line (fixed in #95) and the agni authgate line (#67 closed). No branch other than master has a thread.

## Across threads
