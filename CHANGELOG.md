# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/). Releases up to v0.1.5 were tag-only
and are not back-filled here.

## [v0.3.0] - 2027-01-01

This release takes gorilla/websocket types out of the public API, so we can change WebSocket library later without breaking callers. gorilla still does the work, and nothing changes on the wire. It also adds a Go WebSocket client and an origin check for plain HTTP.

### Breaking

`UPGRADING.md` has the full table, and says what each of our own dependents changes. Most apps change one line or none (PR 104).

- `OnStart(conn *websocket.Conn) error` becomes `OnStart(conn gohttp.Socket) error`. `ReadMessage`, `WSHandleConn`, `WSConnWriteMessage`, `grpcutil.WSConnWriteError` and `grpcutil.WSConnJSONReaderWriter` take a `Socket` too.
- `WSConnConfig.Upgrader` is a `gohttp.Upgrader`. The field names are the same, except that `WriteBufferPool` is gone. Code that sets `config.Upgrader.CheckOrigin` still compiles.
- Close errors are `*gohttp.CloseError`, with `Code` and `Reason`. Old checks for `*websocket.CloseError` still compile and never match, so search for them.
- `DialConfig.Dialer` is gone. It was tagged in v0.2.21 only. Use `TLSClientConfig`, `Proxy`, `NetDialContext`, `Subprotocols` and `HandshakeTimeout`.

### Added

- `gohttp.DialWS`: a WebSocket client with typed messages and the same codecs as the server side (PR 103).
- `middleware.RequireOrigin`: answers 403 to requests from other sites, on plain HTTP as well as WebSocket upgrades (PR 102, issue 101).
- `gohttp.Socket`, `Upgrader.Upgrade`, `IsWebSocketUpgrade`, `ErrReadLimit`, `ErrCloseSent` and the `CloseCode` constants (PR 104).

### Also in this release

- v0.2.20 and v0.2.21 were tagged without a GitHub release, so npm never got them. Their changes are listed here. The TypeScript client's code hasn't changed since v0.2.19.

## [v0.2.19] - 2026-12-23

This release is mostly documentation. It explains how to resume a client after a reconnect, and says which parts of that job servicekit leaves to you. No Go or TypeScript behavior changes.

### Documentation

- `README.md` has a new section, "Resuming After a Reconnect". Apps bring their own `http.EventStore`, and the section lists what `Store`, `Replay` and `Trim` must do (PR 100).
- `trpc/README.md` shows a subscription that resumes straight from a streaming system such as Redis Streams, JetStream or Kafka. It needs no `EventStore` or `WithResume`. A new test runs that handler on two servers that share one log.
- `ARCHITECTURE.md` has a new section, "What servicekit leaves out". Event storage, ordering and fan-out belong to a streaming system or the app (issues 98 and 99).
- `LLMGUIDE.md` has a template for resuming SSE from your own store.

### Also in this release

- v0.2.17 and v0.2.18 were tagged without a GitHub release, so npm never got them. Their changes are listed here.
- CI publishes npm prereleases of the TypeScript client under their own dist-tag (PR 96).
- CI checks for committed build artifacts (PR 97).

### Dependencies

- gocurrent v0.1.7 -> v0.1.8 and goutils v0.1.20 -> v0.1.21 in all three modules. Neither changes any Go code.

## [v0.2.16] - 2026-12-18

This release ships PR 95. Connection logs move to `log/slog`, so a server with no logger no longer prints a line for every connection. Connect and gRPC-Web clients of a hybrid server get the right status code. It also fixes a `JSONGet` call that could exit the process, and moves x/net past GO-2026-7051.

### Changed

- Connection logs go through `log/slog` (issue 93). Anything a client can cause logs at debug: starts, closes, upgrade and read failures, pongs. Server-side failures log at warn, and graceful shutdown progress at info. `slog.Default()` drops debug records, so a server that sets no logger no longer gets per-connection lines on stderr. Set `WSConnConfig.Logger` or `SSEConnConfig.Logger` to a debug-level logger to see them.
- `trpc`: a subscription that fails after `started` gets its error and then `stopped`, as from `@trpc/server`. Bad input still gets the error alone (issue 94).

### Added

- `Logger` fields on `WSConnConfig`, `SSEConnConfig`, `BaseConn`, `BaseSSEConn`, `SSEHub` and `URLWaiter`, and a `WithLogger` option for `ListenAndServeGraceful`. A connection's own `Logger` wins over the config's. `BaseConn.Log` and `BaseSSEConn.Log` return the logger with `conn` and `conn_id` attached.
- `hybrid.GRPCStatusInterceptor`: pass it to `connect.NewServer`, and a handler's `status.Errorf(codes.NotFound, ...)` reaches Connect clients as `not_found` with its message, and gRPC-Web clients as `grpc-status: 5`. Without it they got `unknown` and no message (issue 69).

### Fixed

- `JSONGet` returns an error for a non-JSON body. It used to call goutils' `JsonDecodeBytes`, and `JsonDecodeBytes` exited the process with `log.Fatal`. It used to drop a failed body read, and now returns it.
- `TestWSLoad_SlowConsumer` no longer fails on a busy runner under `-race` (issue 72).

### Dependencies

- golang.org/x/net v0.61.0 -> v0.65.0 in all three modules, for GO-2026-7051 (issue 84). x/sys moves to v0.51.0 and x/text to v0.45.0.
- github.com/panyam/goutils v0.1.19 -> v0.1.20 in all three modules. v0.1.20 stops `JsonDecodeBytes`, `JsonReadFile` and `JsonWriteFile` from exiting the process (goutils issue 16).

## [v0.2.14] - 2026-12-18

This release adds the `trpc` module, `github.com/panyam/servicekit/trpc`. It serves a TypeScript frontend built on `@trpc/client` from Go, with the frontend unchanged. It's meant for apps moving off a Node tRPC server. The root module's code is the same as in v0.2.13.

### Added

- `trpc`: a separate Go module that serves the tRPC v11 wire. One handler serves `httpLink`, `httpBatchLink`, `httpBatchStreamLink` (JSON Lines) and `wsLink`. Procedures register with `trpc.Query`, `trpc.Mutation` and `trpc.Subscription` (PR 89, issue 88).
- `trpc.SuperJSON` sends `time.Time` as a superjson `Date`. An input with any other superjson type fails with `BAD_REQUEST`, naming the type and its path.
- `trpc.WithResume` replays missed subscription events from an `http.EventStore` after `lastEventId`. `Sink.Live` makes sure an event published during the reconnect arrives exactly once.
- `Router.Drain` sends tRPC's reconnect notification, waits for clients to leave, and closes the rest with 1012. `WithMaxBatchSize` caps HTTP batches and WebSocket array frames, as `@trpc/server`'s `maxBatchSize` does (PR 91, issue 90).
- `trpc/WIRE.md` records the wire shapes. `TestInterop` runs `@trpc/client` 11.37.1 against the Go server in the new `trpc` CI group.

### Dependencies

- gocurrent v0.1.5 -> v0.1.7 and goutils v0.1.17 -> v0.1.19 in `go.mod`, `hybrid/go.mod` and `trpc/go.mod`.

## [v0.2.10] - 2026-12-09

A dependency-only release that picks up new versions of its dependencies.

Dependencies
- github.com/panyam/gocurrent v0.1.4 -> v0.1.5

## [v0.2.9] - 2026-12-06

This release only moves goutils to v0.1.17.

### Dependencies

- github.com/panyam/goutils v0.1.16 -> v0.1.17

## [v0.2.8] - 2026-11-30

This release publishes `@panyam/servicekit-client` to npm. The v0.2.7 publish never ran: its version check read CAPABILITIES.md, which the release did not bump. The Go code is the same as in v0.2.7.

### Fixed

- `scripts/check-versions.sh` compares the release tag with `clients/typescript/package.json`, so the npm publish runs again. CI on master was failing on the same check.

### Changed

- CAPABILITIES.md is gone. `clients/typescript/package.json` is the one file that holds the version.

### From v0.2.7

- gocurrent v0.1.4 stops `Writer`, `Reader` and `FanIn` from logging on routine stops, so closing a WebSocket or SSE connection no longer writes lifecycle lines to the log (gocurrent PR 10).
- `go.mod` and `hybrid/go.mod`: gocurrent v0.1.1 -> v0.1.4, goutils v0.1.8 -> v0.1.16.

## [v0.2.7] - 2026-11-29

This release only moves servicekit onto newer gocurrent and goutils. The root module and `hybrid/` carry no code changes since v0.2.6. With gocurrent v0.1.4, a `conc.Writer` or `conc.Reader` no longer logs when it stops in the normal way, so servicekit connections close without log noise. Both dependencies already require Go 1.26.0, the same as servicekit, so the minimum Go version does not change.

### Changed

- gocurrent v0.1.4 stops `Writer`, `Reader` and `FanIn` from logging on routine stops and removals. As a result, closing a WebSocket or SSE connection no longer writes lifecycle lines to the log (gocurrent PR 10).

### Dependencies

- `go.mod` and `hybrid/go.mod`: github.com/panyam/gocurrent v0.1.1 -> v0.1.4. Also brings a bounded `Queue` with offset-preserving eviction, which servicekit does not use yet (gocurrent PR 7).
- `go.mod` and `hybrid/go.mod`: github.com/panyam/goutils v0.1.8 -> v0.1.16. Adds `memfs` and `mountfs` and drops the unused `experimental/gae` and `grpc` packages. servicekit imports none of these.

## [v0.2.6] - 2026-11-23

### Fixed
- `github.com/gorilla/websocket` moves to v1.5.4-0.20240701034025-d67f41855da4,
  which fixes GO-2026-6278. A client's mask keys came from a weak PRNG, and now
  come from `crypto/rand`. No tagged gorilla release has the fix yet. Both the
  root module and `hybrid` require it, so a service built on either reads as
  fixed under govulncheck.

## [v0.2.5] - 2026-11-22

### Added
- `middleware.TrustedProxies` answers two questions behind a proxy that ends
  TLS: who the client is (`ClientIP`) and whether it used HTTPS (`IsHTTPS`,
  from the first `X-Forwarded-Proto`, or `Forwarded` `proto=`). Forwarding
  headers count only when the TCP peer is a listed proxy, and an empty list
  trusts nobody. `ParseTrustedProxies` takes CIDRs and bare addresses and
  returns an error on a bad entry. It mirrors oneauth's `core.TrustedProxies`
  (issue 67, PR 68).
- `middleware.CheckPlaintext(addr, tls, proxies)` is a startup check for
  services that accept credentials. It refuses plain HTTP on a non-loopback
  address unless TLS is on or trusted proxies are named.
- `middleware.SetDefaultTrustedProxies` points the package-level `ClientIP`
  (used by RequestLogger, ConnLimiter, Recovery, OriginChecker and the default
  rate-limit key) at a `TrustedProxies`.
- `make -C hybrid exercise` runs again over TLS through `gohttp.WithTLS`, and
  both runs add a gRPC-Web client, which uses HTTP/2 over TLS (issue 61, PR 70).

### Changed
- `ClientIPExtractor` now wraps `TrustedProxies`. With named proxies it walks
  `X-Forwarded-For` right to left and skips trusted hops. Before, it returned
  the leftmost entry, which the client writes, so a client behind a trusted
  proxy could choose its own rate-limit key. With every hop trusted, the
  leftmost entry still wins.
- Deprecated: an empty `NewClientIPExtractor` / `SetTrustedProxies` list,
  and the package default, still trust every peer. A later release will make
  an empty list trust nobody. UPGRADING.md has the migration.
- The root module now needs Go 1.26 (toolchain go1.27.4). `golang.org/x/net`
  moves to v0.61.0, which fixes GO-2026-6603, GO-2026-6610, GO-2026-6611,
  GO-2026-6612 and GO-2026-6617.
- The TypeScript client builds with pnpm. CI scans for vulnerabilities weekly
  and uses panyam/ci-actions v0.1.4.

## [v0.2.4] - 2026-11-20

### Added
- `servicekit/http/webhooks` signs and verifies the Standard Webhooks
  asymmetric ed25519 schemes. `SignV2a` and `VerifyV2a` implement `v2a`,
  which signs SHA-256 of `endpoint_id.msg_id.timestamp.payload`, so one key
  pair can serve every endpoint and a KMS signer only sees the 32-byte
  digest. `SignV1a` and `VerifyV1a` implement `v1a`, which standard-webhooks
  PR 372 deprecated on 2026-11-18. MCP's SEP-3415 still names `v1a`. Signers
  take a `crypto.Signer`, and verifiers take a list of trusted keys for
  rotation. `GenerateKeyPair`, `ParsePrivateKey`, `ParsePublicKey`,
  `EncodePrivateKey` and `EncodePublicKey` handle `whsk_` and `whpk_` keys.
  The `v2a` code matches the spec's test vector (`mcpkit#1437`).

## [v0.2.3] - 2026-11-16

### Added
- `WithTLS(certFile, keyFile)` and `WithTLSConfig(*tls.Config)` options for
  `ListenAndServeGraceful`. They serve HTTPS through `srv.ServeTLS`, so ALPN
  offers `h2` and `http/1.1` and gRPC clients reach the server over TLS.
  Wrapping a listener in `tls.NewListener` and passing it with `WithListener`
  negotiated only HTTP/1.1, and grpc-go failed the handshake on the missing
  ALPN. Graceful drain works the same over TLS (issue 60, PR 62).
- `ErrTLSOptionsConflict`, returned before serving when both TLS options are
  passed, and `ErrListenerAlreadyTLS`, returned when a `WithListener`
  listener already does TLS. Without that check, every client got
  `400 Client sent an HTTP request to an HTTPS server`.

## [v0.2.2] - 2026-10-24

### Added
- `servicekit/http/webhooks` signs and verifies Standard Webhooks v1
  deliveries: `Sign`, `Verify` (accepts any of several space-separated
  signatures), `TimestampWithinTolerance`, `GenerateSecret` and
  `ValidateSecret` for `whsec_` secrets. The HMAC key is the decoded secret, as
  the spec says. It is standard library only, and matches the spec's test
  vector and the reference Go library. It moved from mcpkit's
  `experimental/ext/events` (`mcpkit#1578`, PR 59).

## [v0.2.1] - 2026-10-24

Connection metrics. Servers can now see how many WebSocket, SSE and grpcws
connections are open, why each one closed (including clients dropped for
not reading), and how many frames went each way, without hand-rolling it.
The hooks have no metrics dependency, and `servicekit/prom` exports them to
Prometheus (issues 11 and 13, PR 58).

### Added
- `http.ConnObserver`, with `ConnInfo` and `CloseReason`. Set it on
  `BaseConn.Observer` / `BaseSSEConn.Observer`, once on
  `WSConnConfig.Observer` / `SSEConnConfig.Observer`, or on
  `grpcws.ConnOptions.Observer`. It hears every open, every close with a
  reason (`client_close`, `server_close`, `write_timeout`, `write_error`,
  `pong_timeout`, `read_error`, `start_failed`) and lifetime, and every frame
  sent or received. A nil observer costs nothing.
- `servicekit/prom`: `ConnMetrics` implements `ConnObserver` for Prometheus,
  and `HTTPMetrics` is request middleware labelled by mux route template. The
  root `go.mod` now requires `prometheus/client_golang` v1.24.1, but
  `http/` and `middleware/` don't import it, and `make check-deps` now fails if
  they do.
- Load tests for WebSocket (100 connections, 500 connect/disconnect cycles
  with a goroutine-leak check, broadcast, a slow consumer) and SSE (100
  connections, hub churn). They skip under `-short`.
- `make exercise`: `cmd/grpcws-demo -exercise` opens 300 grpcws
  subscribers, 10 of which never read, and checks `/metrics` against what the
  driver did. CI runs it. The demo serves `/metrics` and takes
  `-write-timeout` and `-close-on-stream-end`.

### Fixed
- `cmd/grpcws-demo`: a room sent its join/leave/action events while holding
  its lock, and its broadcast loop needs that lock to drain them, so many
  players leaving at once could deadlock it.

## [v0.2.0] - 2026-10-24

A breaking release that batches everything we had queued, so consumers
migrate once. A JSON-only WebSocket or SSE server no longer links grpc or
protobuf, and the root module no longer requires gorm or Connect. Most callers
only need the import and rename table in UPGRADING.md. The one change in
behaviour is `EventStore.Replay`, which now iterates instead of copying. The new
`hybrid` module (tagged `hybrid/v0.2.0`) serves one proto service over grpcws,
grpc-gateway JSON and Connect v2 with the same JSON on all three.

### Breaking
- `ProtoJSONCodec` and `BinaryProtoCodec` moved from `servicekit/http` to
  `servicekit/http/protocodec`. `SendJsonResponse`, `ErrorToHttpCode`,
  `WSConnWriteError` and `WSConnJSONReaderWriter` moved to
  `servicekit/http/grpcutil`. Behaviour is unchanged, and there are no aliases
  (see UPGRADING.md) (issue 17, PR 54).
- Go-style initialisms with no deprecated wrappers: `ConnID()` (on `WSConn`,
  `BiDirStreamConn`, `SSEConn`), `ConnIDStr`, `PingID`, `JSONGet`,
  `JSONToQueryString`, `NewJSONRequest`, `MakeURL`, `NormalizeWSURL`,
  `DefaultHTTPClient` and the QPS clients, `grpcutil.SendJSONResponse`,
  `grpcutil.ErrorToHTTPCode`. Wire JSON keys are unchanged (issue 56, PR 57).
- `EventStore.Replay` returns `iter.Seq2[StoredEvent, error]` instead of a
  slice. `ReplayAll` collects it. `MemoryEventStore` replays without copying,
  and without holding its lock while the caller writes each event (issue 20,
  PR 57).
- `connectbridge` moved into the `hybrid` module, at
  `servicekit/hybrid/connectbridge`. `NewConnectStreamBridge` takes any
  `Sender[T]`, which v1's `*connect.ServerStream[T]` still satisfies
  (issue 56, PR 57).
- `auth/` is deleted. goapplib and oneauth cover it (issue 56, PR 57).
- The root `go.mod` no longer requires gorm or Connect.

### Added
- `servicekit/hybrid`, a separate module, serves one proto service over
  grpcws, grpc-gateway JSON and Connect from one handler. `hybrid.ProtoJSON`
  gives every transport the same protojson options: by default the gateway
  emits zero values and Connect and grpcws don't, so the same message came back
  in two shapes. `hybrid.Mux` mounts the gateway under a prefix so it can't
  swallow the other routes. `hybrid/demo` and `make -C hybrid exercise` show
  it end to end (issue 50, PR 54). It's on Connect v2,
  `connectrpc.com/connect/v2` (issue 55, PR 57).

### Changed
- `servicekit/http` and `middleware` no longer import grpc or protobuf. A
  minimal JSON WebSocket server goes from 14.8 MB to 9.5 MB.
  `scripts/check-deps.sh` (also `make check-deps`) fails CI if either package
  picks them up again (issue 17, PR 54).

## [v0.1.12] - 2026-10-24

Lets a grpcws server close the WebSocket when its stream ends, and drop
clients that stop reading. massrelay needs both to evict slow consumers
(issue 47). It also fixes a server connection that outlived a clean client
close by up to the pong timeout, and a TS client bundle that imported nothing
(issue 46). The new options all default to off.

### Added
- `grpcws.ConnOptions`, embedded in all three stream handlers:
  `CloseOnStreamEnd` sends a 1000 close frame after `stream_end` and ends the
  connection, `CloseGracePeriod` (default 2s) bounds how long a stuck client
  can hold the socket after that, and `WriteTimeout` sets a per-write
  deadline (PR 48).
- `http.BaseConn.WriteTimeout` and `http.BaseConn.CloseAfterSend`, plus a
  `Close` variant on `OutgoingMessage` (PR 48).
- TS client: `GRPCWSClient` and `TypedGRPCWSClient` report `streamEnded` in
  `onClose`, so an app can tell a normal end from a dropped connection. The
  mock gains `simulateStreamEnd()` and `simulateClose(code, reason)` (PR 48).

### Changed
- TS client: `onClose` receives `CloseInfo` (`code`, `reason`, `wasClean`).
  Existing `() => {}` handlers still type-check, but code that calls
  `onClose()` directly needs an argument (PR 48).
- A failed write on `BaseConn` now closes the socket. Before, the Writer
  stopped but the read loop kept a connection open that could no longer send
  (PR 48).
- Any close or read error now ends `WSHandleConn`, even when `OnError`
  returns nil. The reader has already stopped by then, so carrying on only
  meant waiting for the pong timeout (PR 48).

### Fixed
- `WSHandleConn` now ends when the client closes cleanly (code 1000) or the
  server closes the socket. Both surfaced as `net.ErrClosed`, which
  `conc.Reader` reports only on `ClosedChan`, so the loop waited for the pong
  timeout (PR 48).
- TS client: a browser bundle of `@panyam/servicekit-client` imported nothing.
  The `browser` field named the IIFE script build, which has no exports, and
  esbuild prefers that field over `module` for a browser, so every named
  import was `undefined`. The package now has an `exports` map whose
  `import`, `browser` and `default` conditions name `dist/index.mjs` and whose
  `require` names `dist/index.js`. The script build moved to the `unpkg` and
  `jsdelivr` fields, and `./dist/*` and `./package.json` stay reachable by
  path. CI now builds the client before its tests (issue 46, PR 49).

## [v0.1.11] - 2026-10-23

Dependency patch release for five Dependabot alerts on the Go module (two
high, three moderate). No API changes.

### Fixed
- grpc v1.83.2 (from v1.82.1), gorilla/websocket v1.5.3 (from v1.5.0), and
  golang.org/x/net v0.58.0 with matching x/sys, x/text and genproto updates
  (PR 45).

## [v0.1.10] - 2026-10-23

Fixes the data race `go test -race` reported on every grpcws WebSocket close,
which kept mcpkit from running its massrelay room tests under `-race`. The fix
changes two exported field types, so callers that read them directly need a
one-line change. CI now runs the Go tests, which it didn't before.

### Changed
- **Breaking:** `grpcws.StreamMetrics.MsgsSent`/`MsgsReceived` and
  `http.BaseConn.PingId` are `atomic.Int64` instead of `int64`. Read them with
  `Load()`, or `StreamMetrics.Sent()`/`Received()`. Neither type may be copied
  after first use (issue 41, PR 42).
- TS client dev dependencies: esbuild 0.28, vite 8.3, postcss 8.5.31, and
  vitest 4.1.12 (PR 35). `npm audit` is clean.

### Fixed
- Data race on every grpcws WebSocket close: `OnClose` logged the message
  counters with plain reads while the stream goroutines were still
  incrementing them (issue 41, PR 42). `BaseConn.DebugInfo` had the same
  race on `PingId` against `SendPing`.

### Added
- CI runs `go vet` and `go test -race` on the Go module, and fails on files
  `gofmt` would change (PR 42, PR 44).

## [v0.1.9] - 2026-10-23

First release of `@panyam/servicekit-client` through CI. v0.1.8's publish
run failed before uploading, so 0.1.8 is not on npm.

### Changed
- grpc v1.82.1 and protobuf v1.36.11 (PR 34), with golang.org/x/net and
  x/sys patch updates.

### Fixed
- The shared `npm-publish.yml` reads npm 12's `npm pack --json` output, an
  object keyed by package name where npm 10/11 printed an array (PR 40).

### Added
- `npm-publish.yml` takes `package-manager` (`npm` or `pnpm`), `pnpm-version`
  and `test-command`, so pnpm repos can call it (PR 40).

## [v0.1.8] - 2026-10-23

The TS client now shares the Go module's version and publishes from CI
(PR 39). No Go changes.

### Changed
- `@panyam/servicekit-client` now carries the Go module's version (it was
  0.0.7 while the module was at v0.1.7), checked by `scripts/check-versions.sh`.
  The next release tag publishes both at the same number.
- The client's npm tarball no longer ships `src/__tests__` or the compiled
  `dist/__tests__`. Its build uses `tsconfig.build.json`, which excludes tests.
- esbuild ^0.27 (was ^0.24) for the client's ESM and browser bundles, and a
  regenerated lockfile, which had drifted from package.json so `npm ci` failed.

### Added
- `.github/workflows/npm-publish.yml`, a reusable workflow that publishes one
  npm package with npm trusted publishing (OIDC, no token). servicekit's own
  `publish-npm.yml` uses it, and so can other repos.
- CI (`ci.yml`) runs the version check and the TS client's type-check and tests.

## [v0.1.7] - 2026-10-23

WebSocket upgrades work behind `RequestLogger` (PR 38).

### Fixed
- WebSocket upgrades work behind `RequestLogger` again. Its `statusRecorder`
  now implements `http.Hijacker`, which gorilla/websocket (through v1.5.3)
  asserts on directly; before this every upgrade failed with "response does
  not implement http.Hijacker" and a 400. A successful hijack is logged as
  status 101. Hijacking a writer that can't be hijacked returns
  `http.ErrNotSupported`.

## [v0.1.6] - 2026-10-21

Graceful shutdown no longer hangs on long-lived requests (PR 37, issue 36).

### Changed
- `ListenAndServeGraceful` cancels every request context right after the
  `OnShutdown` callbacks and before draining, so handlers waiting on
  `r.Context().Done()` (Connect server streams, SSE outside `SSEHub`,
  long-polls) return straight away instead of holding the drain for the full
  timeout. A caller-set `srv.BaseContext` keeps its values. This is on by
  default; pass `WithCancelRequests(false)` if short in-flight requests must
  keep their context until the drain timeout.
- Signal handling stops as soon as shutdown starts, so a second Ctrl-C kills
  the process.
- `OriginChecker.CheckRequest` with no `Origin` header now accepts a `Host`
  that is on the allowlist, as well as localhost. A LAN address listed so a
  phone can reach a dev server now works for Origin-less requests.

### Added
- `WithCancelRequests(bool)` option.
- `ErrDrainTimeout`, returned when the drain times out. The remaining
  connections are closed with `srv.Close()` first. It wraps
  `context.DeadlineExceeded`, so existing `errors.Is` checks still match, and
  it lets callers tell a slow drain apart from a startup failure.
