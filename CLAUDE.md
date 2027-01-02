# CLAUDE.md — ServiceKit

## Quick Reference

ServiceKit is a Go library for production-grade WebSocket, SSE, and gRPC-over-WebSocket infrastructure. See [ARCHITECTURE.md](ARCHITECTURE.md) for design principles and [SUMMARY.md](SUMMARY.md) for a full overview.

## Build & Test

```bash
make test          # go test ./...
make test-race     # go test -race -count=5 -timeout 300s ./...
make vet           # go vet ./...
make check-deps    # http/ and middleware/ import no grpc, protobuf, Connect, gorm or Prometheus
make check-api     # only http/socket.go imports gorilla/websocket, and http/ exports none of its types
make exercise      # mission #51: cmd/grpcws-demo with 300 grpcws subscribers, checked against /metrics
make ci            # all of CI: ci-versions, ci-go, ci-hybrid, ci-trpc, ci-ts (scripts/ci.sh)
make hooks         # install local-ci's pre-push hook in this clone
```

CI lives in `scripts/ci.sh`. Each job in `.github/workflows/ci.yml` sets up tools and runs one `make ci-<group>`, and `scripts/local-ci check-workflows` (in `ci-versions`) fails on any other `run:` step. A new CI command goes in `scripts/ci.sh`. `scripts/local-ci` pins panyam/ci-actions's local-ci. While CI runs on GitHub, the pre-push hook runs `make prepush`, which is `make test` and `make test-race`.

## Key Conventions

- **All writes through Writer** — never write directly to a `Socket` or `http.ResponseWriter` from user code. Use `SendOutput()` / `Writer.Send()`.
- **Parent OnStart/OnClose** — always call parent when overriding lifecycle hooks (`c.BaseConn.OnStart(conn)`, `c.BaseSSEConn.OnClose()`).
- **SSE requires WriteTimeout=0** — SSE endpoints are long-lived; `http.Server.WriteTimeout` must be 0 or they'll be killed.
- **Log through slog, never `log`** — use the connection's `Log()` or the config's `Logger` (nil means `slog.Default()`). Client-caused events log at debug, server-side failures at warn. See `http/DESIGN.md` (#93).
- **No event stores or hubs here** — servicekit sends event ids and passes on the client's last id. Apps bring their own `http.EventStore`. See ARCHITECTURE.md, "What servicekit leaves out" (#98).
- **No gorilla/websocket in exported signatures or errors** — use `http.Socket`, `http.Upgrader` and `http.CloseError`. Only `http/socket.go` wraps gorilla, and `make check-api` (in CI) enforces it. See ARCHITECTURE.md, "The WebSocket library".
- **Nil-safe middleware** — all middleware components are no-ops when nil.
- **Transport/codec separation** — pings/errors are always JSON at transport layer, regardless of data codec.
- **No real gRPC server for tests** — grpcws integration tests use channel-driven test doubles satisfying the stream interfaces. No protobuf codegen needed.
- **One version for Go and TS** — the Go module and `@panyam/servicekit-client` share one version. A release sets it in `clients/typescript/package.json`, and `scripts/check-versions.sh` fails the publish when the tag says otherwise. Publishing the GitHub release `vX.Y.Z` publishes the client at X.Y.Z through `publish-npm.yml` (pushing the tag alone does not). The workflow calls `panyam/ci-actions`' `npm-publish.yml` (npm trusted publishing, no token).
- **A green `master` tags itself** — local-ci-serve runs `make tag-next` after each green run, which pushes a `release: vX.Y.Z` commit and tags, with no GitHub release or npm publish. Run `git fetch --tags` and pull before you pick a version by hand.
- **The TS client uses pnpm.** Run `pnpm install --frozen-lockfile`, `pnpm run build` and `pnpm test` in `clients/typescript`. pnpm 12 runs esbuild's install script only because `pnpm-workspace.yaml` there allows it.

## Modules

- Root `github.com/panyam/servicekit`: `http/`, `middleware/`, `grpcws/`, `prom/`. Its `go.mod` has no Connect or gorm (v0.2.0 deleted `auth/` and moved `connectbridge` into `hybrid/`). It does require Prometheus client_golang, for `prom/` only. `http/` and `middleware/` must not import grpc, protobuf, Connect, gorm or Prometheus; `make check-deps` (in CI) enforces it. Proto codecs are in `http/protocodec`, gRPC-status helpers in `http/grpcutil`, Prometheus in `prom/` (an `http.ConnObserver`). `internal/loadtest` is the client driver for the load tests and `make exercise`; it imports no servicekit package, so tests inside `package http` can use it.
- `hybrid/` is a separate module (grpc-gateway, Connect v2, `hybrid/connectbridge`). Root `go test ./...` skips it; run `make -C hybrid test exercise`. Releases go through dagbump, which tags root, `hybrid/` and `trpc/` in lockstep at one X.Y.Z. Each sub-module requires the root at that version, plus an in-repo `replace github.com/panyam/servicekit => ..` that dagbump manages. Consumers ignore a dependency's replace. dagbump only tags a sub-module that already has a tag, so a new one needs a first tag by hand (`trpc/v0.2.13` was one).
- `trpc/` is a separate module too, released with the others. It serves the tRPC v11 wire to `@trpc/client`. `trpc/WIRE.md` records the wire, and `make ci-trpc` runs `TestInterop` against the client pinned in `trpc/interop`.
- `hybrid/demo/gen` is generated: `make -C hybrid gen` (buf remote plugins). The Connect plugin is pinned to `buf.build/connectrpc/go:v2.0.2` to match `connectrpc.com/connect/v2` in `hybrid/go.mod`. Connect v2 drops `Request[T]`/`Response[T]` and per-handler options: handlers register on a `*connect.Server`, and codecs go to `connecthttp.Mount` (`WithCodecs` replaces the defaults). `connectbridge` depends only on `Send(*T) error`, so it serves v1 callers too.

## Gotchas

- **ResponseWriter flush race** — never call `flusher.Flush()` from outside the `conc.Writer` goroutine after `OnStart`. The initial header flush must happen inside `OnStart`, before `conc.NewWriter()` is created. (See v0.0.10 fix.)
- **`BaseSSEConn.Ready()`** — use `<-conn.Ready()` before sending if you get the connection reference before `OnStart` completes (e.g., from `Validate`). The `ready` channel is lazily initialized via `sync.Once`.
- **`timestamppb.Timestamp` in protojson** — serializes as RFC 3339 string (`"1970-01-01T00:16:40Z"`), not `{"seconds":N}`. Tests must account for this.
- **gocurrent dependency** — requires v0.0.13+ for race-free `Writer` and `Reader`. Earlier versions have data races on `isRunning` (Writer) and `closedChan` (Reader).
- **`conc.Writer` input is unbuffered** — `Send` blocks while the Writer is stuck in a write to a client that stopped reading. Anything that must happen regardless (a hard-close timer, a deadline) has to be armed *before* the `Send`, as `BaseConn.CloseAfterSend` does. (Issue #47.)
- **`conc.Reader` reports `net.ErrClosed` only on `ClosedChan()`**, never on `OutputChan()`. `WSHandleConn` selects on both. A clean client close (1000) lands there too, because the read wrapper maps it to `net.ErrClosed`.
- **Close reasons are settled when the read loop ends.** `WSHandleConn` defers `settleClose` before `OnClose`; anything noted after (a grpcws stream cancelled in `OnClose` calls `CloseAfterSend`) is ignored. A write failure or `CloseAfterSend` noted earlier outranks the loop's own reason. Writes that fail with `ErrCloseSent` record nothing: gorilla answers a client's close frame from inside `ReadMessage`, so every later write fails that way. Both races showed up only in `make exercise` (19 `write_error` and 1 extra `server_close` out of 300).
- **macOS listen backlog is 128.** A test that dials a few hundred clients at once gets `connection reset by peer`. `loadtest.Dial` caps dials at 32; do the same in hand-rolled loops.
- **Stuck-client tests need big frames** — loopback socket buffers absorbed 1.8M small frames (~70MB) without blocking. Use 256KB+ payloads (e.g. `wrapperspb.String`) so writes actually block.
- **Secret scanning flags `http/webhooks` tests.** `webhooks_test.go` uses the Standard Webhooks spec's published `whsec_` test vector, which GitHub reports as a "Stripe Webhook Signing Secret" (alert 1). It's public, so dismiss such alerts as used in tests rather than changing the vector.

## Issues and missions

Work is ranked by mission (`~/.claude/skills/retriage/CONVENTIONS.md`); `~/.claude/skills/retriage/queue.sh` prints the queue. No mission is active: #51 `mission_observable_relay` (metrics, v0.2.1), #52 `mission_massrelay_eviction` and #53 `mission_lean_import` are done. servicekit is consumer-driven for now (retriage 2026-10-24): new work arrives as pushdowns from massrelay and mcpkit missions, and the parked issues each name the trigger that would wake them. `make exercise` stays in CI. A new issue gets one of `P0`–`P3` and either a mission link or `waiting` with its trigger.

## Project Docs

| File | Purpose |
|------|---------|
| [ARCHITECTURE.md](ARCHITECTURE.md) | Design principles, package structure, component details |
| [SUMMARY.md](SUMMARY.md) | Full overview with recent changes and file reference |
| [LLMGUIDE.md](LLMGUIDE.md) | Templates and quick-reference for LLMs |
| [NEXTSTEPS.md](NEXTSTEPS.md) | TODO list with completed/remaining work |
| [README.md](README.md) | User-facing tutorial and API guide |
| [UPGRADING.md](UPGRADING.md) | Migration guides (JSONConn → typed BaseConn) |

## Module

```
github.com/panyam/servicekit
```

Packages: `http/` (+ `http/protocodec`, `http/grpcutil`, `http/webhooks`), `grpcws/`, `middleware/`, `clients/typescript/`; separate modules `hybrid/` and `trpc/`
