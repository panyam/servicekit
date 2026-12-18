# Next steps

Where each line of work left off. Work items live in GitHub issues; this file points at them.
Maintained by /checkpoint: one thread per branch, pruned when the branch merges.

## At a glance

- 2026-12-10: CI runs in `CI_MODE=local` on local-ci v0.5.0 (PR #78): local-ci-serve on this Mac runs `make ci` for pushes and new heads of main, and a fork's PR still runs on GitHub. Dashboard: http://localci:7317, pipeline: http://localci:7317/pipeline.
- No active mission and no open threads. servicekit takes pushdowns from consumer missions (massrelay, mcpkit). Off-mission and ready: #84 (P1, vulncheck), #72 (P2), #15, #16 (P3). Parked with triggers: #12, #14, #21, #23, #24, #69.
- 2026-12-18: the `trpc` module merged (#89 for #88, #91 for #90). It has no release yet. The first one tags `vX.Y.Z` and then `trpc/vX.Y.Z`, with `trpc/go.mod` requiring the released root.
- v0.2.5 and hybrid/v0.2.5 shipped #68. Still to do: open an agni issue to move `internal/authgate` to servicekit's `TrustedProxies` and `CheckPlaintext` (#67 asks for it).
- `TestWSLoad_SlowConsumer` flakes on CI under `-race` (#72, P2). Rerun the `go` job once if it fails on an unrelated PR.
- Likeliest next pushdown: panyam/mcpkit#267 (generic `RetryWithBackoff`), still `waiting` in mcpkit.
- This run: dropped the trpc-88 and trpc-90 threads (PRs #89 and #91 merged). master is the only work branch.

## Across threads

