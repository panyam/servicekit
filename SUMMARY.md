# ServiceKit Summary

## Purpose

ServiceKit provides production-grade WebSocket and SSE infrastructure for Go applications, with special focus on:

1. **Real-time communication** - Chat, gaming, live updates
2. **gRPC streaming over WebSocket** - Browser-compatible gRPC streaming
3. **Server-Sent Events (SSE)** - Server-push for notifications, live feeds, streaming responses
4. **Connection robustness** - Heartbeats, timeouts, graceful shutdown

## Architecture

### Layered Design

Both server and client use a two-layer architecture:

```
┌─────────────────────────────────────────────────────────────┐
│                    Transport Layer                          │
│  • WebSocket connection management                          │
│  • Ping/Pong heartbeats (always JSON)                       │
│  • Error messages (always JSON)                             │
│  • Thread-safe writes via OutgoingMessage union type        │
└─────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─────────────────────────────────────────────────────────────┐
│                      Codec Layer                            │
│  • Data message encoding/decoding only                      │
│  • JSON, TypedJSON, ProtoJSON, BinaryProto codecs           │
│  • Client and server must use matching codecs               │
└─────────────────────────────────────────────────────────────┘
```

**Key principle**: Control messages (ping/pong/error) are **always JSON** at the transport layer, regardless of what codec is used for data messages. This ensures consistent communication even with binary protocols.

## Recent Changes (2026-12-23)

### Event storage is out of scope (PR #100)
- servicekit sends event ids and passes on the client's last id. A streaming system or the app stores, orders and fans out the events. ARCHITECTURE.md, "What servicekit leaves out", draws the line. #21, #98 and #99 were closed on it
- Apps bring their own `http.EventStore`. README.md, "Resuming After a Reconnect", lists what each method must do
- `trpc/README.md` shows a subscription that resumes straight from a streaming system, with no `EventStore`. `TestResumeFromEventLogOnAnotherServer` runs it on two servers

## Recent Changes (2026-12-18)

### Logging, Connect error codes and fixes (PR #95)
- Connection logs go through `log/slog` (#93). `WSConnConfig.Logger` and `SSEConnConfig.Logger` reach every connection, and nil means `slog.Default()`, which drops the debug-level lifecycle lines
- `hybrid.GRPCStatusInterceptor` gives Connect and gRPC-Web clients the gRPC status code and message from service code (#69)
- `trpc` sends `stopped` after a subscription's error, as `@trpc/server` does (#94)
- `JSONGet` returns decode errors instead of exiting the process through goutils' `JsonDecodeBytes` (panyam/goutils#16)
- x/net v0.65.0 for GO-2026-7051 (#84). `TestWSLoad_SlowConsumer` measures against a baseline run and no longer flakes (#72)

### tRPC v11 wire (Issue #88, PR #89)
- New module `github.com/panyam/servicekit/trpc` serves a `@trpc/client` frontend from Go: `httpLink`, `httpBatchLink`, `httpBatchStreamLink` and `wsLink` on one handler. It's a stopgap for apps moving off a Node tRPC server
- Procedures register with `trpc.Query`, `trpc.Mutation` and `trpc.Subscription`. `trpc.SuperJSON` maps `Date` to `time.Time`
- `WithResume` replays from an `http.EventStore` after `lastEventId`. `Sink.Live` closes the gap between listening and replaying. `NotifyReconnect` plugs into `WithOnShutdown`
- `TestInterop` runs `@trpc/client` 11.37.1 against two Go servers in the `trpc` CI group. `trpc/WIRE.md` records the wire
- `WithMaxBatchSize` caps HTTP batches and WebSocket array frames. `Router.Drain` notifies, waits for clients to leave, then closes the rest with 1012 (Issue #90, PR #91)

## Recent Changes (2026-11-22)

### Trusted proxies (Issue #67, PR #68)
- `middleware.TrustedProxies` answers `ClientIP(r)` and `IsHTTPS(r)` behind a proxy that ends TLS. An empty list trusts nobody. X-Forwarded-For is walked right to left, skipping trusted hops. `IsHTTPS` reads the first X-Forwarded-Proto, or `Forwarded` `proto=`
- `CheckPlaintext(addr, tls, proxies)` refuses plain HTTP on a non-loopback address with no proxies named. `SetDefaultTrustedProxies` points the package-level `ClientIP` at a list
- `ClientIPExtractor` wraps it. Its empty-list trust-everyone default is deprecated (UPGRADING.md). Mirrors oneauth's `core.TrustedProxies`

### Hybrid exercise over TLS (Issue #61, PR #70)
- `make -C hybrid exercise` runs `cmd/demo -check` in cleartext and again with `-tls` (`gohttp.WithTLS`, throwaway cert). Each run compares gateway JSON, Connect, gRPC-Web and grpcws. gRPC-Web over TLS uses HTTP/2
- `hybrid` requires servicekit v0.2.4. CI uses panyam/ci-actions v0.1.4

## Recent Changes (2026-10-24)

### Standard Webhooks signing (`mcpkit#1578`, PR #59, v0.2.2)
- `servicekit/http/webhooks`: `Sign`, `Verify`, `TimestampWithinTolerance`, `GenerateSecret`, `ValidateSecret` and the `webhook-*` header constants, stdlib only. Moved out of mcpkit's `experimental/ext/events`, which now wraps it (mcpkit v0.8.12)
- The HMAC key is the base64-decoded bytes after `whsec_`, not the string. The spec's published vector is the first test, and a one-off run against the reference Go library agreed 400 of 400

### Connection metrics and load tests (Issues #11, #13, mission #51)
- `http.ConnObserver`, set on `BaseConn`/`BaseSSEConn`, `WSConnConfig`/`SSEConnConfig`, or `grpcws.ConnOptions`, hears every open, close (with a `CloseReason`) and frame. No metrics dependency
- `servicekit/prom`: `ConnMetrics` and `HTTPMetrics` (route-template labels, passes `Hijack` through)
- `internal/loadtest` drives N clients, k of them never reading. `http/load_test.go`, `http/sse_load_test.go`, and `make exercise` (300 grpcws subscribers against `cmd/grpcws-demo`, checked against `/metrics`)

### Server-side close and slow clients (Issue #47, PR #48)
- `grpcws.ConnOptions` (embedded in all three stream handlers): `CloseOnStreamEnd` sends a 1000 close frame after `stream_end`, `CloseGracePeriod` (default 2s) caps how long a stuck client holds the socket after that, `WriteTimeout` drops a client that stops reading mid-stream
- `http.BaseConn.WriteTimeout` and `CloseAfterSend(code, reason, grace, last...)`. A failed write now closes the socket
- `WSHandleConn` fix: a clean client close or a server-side `conn.Close()` used to hang until the pong timeout (the Reader reports `net.ErrClosed` only on `ClosedChan`)
- TS client: `onClose(info)` gets `{code, reason, wasClean}`, plus `streamEnded` on the grpcws clients. Driven by massrelay evicting slow consumers

### TS client exports map (Issue #46, PR #49)
- `@panyam/servicekit-client` resolves to the ES build for bundlers via an `exports` map. The IIFE build moved to `unpkg`/`jsdelivr`

## Recent Changes (2026-05-20)

### Connect → gRPC Stream Bridge (Issue #30)
Added `connectbridge` package with `ConnectStreamBridge[T]`:
- Wraps `*connect.ServerStream[T]` so it satisfies `grpc.ServerStreamingServer[T]`
- Lets a Connect handler delegate a server-streaming RPC to a gRPC-shape service impl
- Pushdown from lilbattle (origin) and iplane (copied); both now consume servicekit
- Metadata methods are no-ops in v1; header/trailer propagation deferred until needed

## Recent Changes (2026-04-02)

### SSE Connection Support (Issue #6)
Added `SSEConn[O]` and `SSEHub[O]` for server-sent events:
- **`BaseSSEConn[O]`**: Write-only counterpart to `BaseConn[I, O]`, uses `conc.Writer` for thread-safe writes
- **`SSEServe[O, S]`**: HTTP handler factory, mirrors `WSServe` pattern
- **`SSEHub[O]`**: Session manager with Register/Unregister/Send/Broadcast/CloseAll
- SSE comment keepalive (`: keepalive\n\n`) at configurable interval
- Context-aware lifecycle tied to `http.Request.Context()`
- Uses existing `Codec.Encode` for data serialization
- Per WHATWG SSE spec: supports `event:`, `data:`, `id:` fields

### Graceful Shutdown (Issue #7)
- **`ListenAndServeGraceful`**: Signal-aware HTTP server lifecycle with functional options
- `WithDrainTimeout`, `WithOnShutdown`, `WithSignals`, `WithContext`, `WithListener`, `WithTLS`, `WithTLSConfig`
- OnShutdown callbacks run before drain (SSEHub.CloseAll, goodbye messages, etc.)
- WS connections drain automatically; SSE needs explicit hub close

### Streamable HTTP (Issue #8)
- **`StreamableServe`**: POST-that-optionally-streams handler factory (MCP 2025-03-26 pattern)
- Handler returns `SingleResponse` (JSON) or `StreamResponse` (SSE channel)
- Channel-based streaming for backpressure control
- Request-scoped streams (not long-lived like SSEConn)

## Previous Changes (2025-12-31)

### Transport/Codec Separation
- Removed ping handling from Codec interface (pings are transport-level)
- Added `OutgoingMessage[O]` union type for thread-safe writes
- All writes (data, pings, errors) go through serialized Writer
- Fixed concurrent write panic in WebSocket connections

### Codec System
Added pluggable message encoding via `Codec[I, O]` interface:
- Decouples encoding from transport
- Four built-in codecs: JSON, TypedJSON, ProtoJSON, BinaryProto
- Easy to add custom codecs

### Generic BaseConn
Refactored to `BaseConn[I, O]` for type-safe message handling:
- `JSONConn` is now an alias for `BaseConn[any, any]`
- Uses `OutgoingMessage[O]` for all outgoing messages
- Full backward compatibility maintained

### grpcws Package
New package for gRPC-over-WebSocket:
- Server streaming, client streaming, bidirectional streaming
- JSON envelope protocol with protojson payloads
- Full lifecycle management (heartbeats, cancellation, graceful close)

### TypeScript Client (`clients/typescript/`)
New TypeScript client library (`@panyam/servicekit-client`):
- **BaseWSClient<I, O>**: Low-level WebSocket with auto ping/pong and configurable codec
- **GRPCWSClient**: gRPC-style streaming with envelope protocol (for grpcws)
- **TypedGRPCWSClient<TIn, TOut>**: Type-safe wrapper for protobuf types
- **JSONCodec**: Default, matches server JSONCodec
- **BinaryCodec**: For binary protobuf, matches server BinaryProtoCodec
- Works with any TS protoc plugin (@bufbuild/protobuf, ts-proto, protobuf-ts)
- **Mock utilities** for testing without real WebSocket connections:
  - `createMockWSPair()`: Reusable mock WebSocket for any client
  - `GRPCWSClient.createMock()`: Envelope-aware mock with `MockController`

### Multiplayer Demo (`cmd/grpcws-demo/`)
GameHub-based multiplayer demo showing real-time sync:
- **GameHub**: Manages game rooms by gameId
- **GameRoom**: Tracks players, broadcasts events to all in room
- **Routes**: `/ws/v1/{gameId}/subscribe`, `/ws/v1/{gameId}/commands`, `/ws/v1/{gameId}/sync`
- Server streaming broadcasts player join/leave/action events
- Bidi streaming shares game state across all connected players
- Client streaming remains per-connection (by design)

## Key Patterns

### Embedding BaseConn
```go
type MyConn struct {
    gohttp.BaseConn[any, any]  // or gohttp.JSONConn
    // custom fields
}

func (c *MyConn) HandleMessage(msg any) error {
    // business logic
}
```

### Creating Handlers
```go
type MyHandler struct{}

func (h *MyHandler) Validate(w http.ResponseWriter, r *http.Request) (*MyConn, bool) {
    // auth, validation
    return &MyConn{...}, true
}
```

### Serving WebSocket
```go
router.HandleFunc("/ws", gohttp.WSServe(&MyHandler{}, config))
```

## Middleware Package (`middleware/`)

Production-grade HTTP/WebSocket middleware components lifted from massrelay. All middleware is nil-safe (disabled when nil) and has zero app-specific imports.

| Middleware | Purpose |
|------------|---------|
| **TrustedProxies** | Client IP and HTTPS answers from forwarding headers, only from listed proxies; empty trusts nobody |
| **ClientIPExtractor** | Older wrapper over `TrustedProxies` (empty list trusts everyone, deprecated) |
| **RateLimiter** | Token-bucket rate limiting with global + per-key support and configurable `KeyFunc` |
| **ConnLimiter** | Concurrent connection limiting via atomic counter (503 when full) |
| **OriginChecker** | WebSocket origin allowlist (exact, wildcard subdomain, localhost) |
| **CORS** | Origin-aware CORS headers, reuses `OriginChecker` for consistency |
| **Recovery** | Panic recovery with structured logging and 500 response |
| **RequestLogger** | Structured HTTP request logging via `slog` (includes request ID when available) |
| **RequestID** | X-Request-Id generation, propagation, and context injection |
| **BodyLimiter** | Request body size limiting via `http.MaxBytesReader` (413 on exceed) |
| **HealthCheck** | Health/readiness endpoint handler (`http.Handler`, not middleware) |
| **Guard** | Composable middleware chain (`Use(mw...)` + `Wrap(h)`) |

**Helpers:**

| Helper | Purpose |
|--------|---------|
| **ApplyDefaults** | Sets sensible `http.Server` timeout defaults (only overwrites zero-valued fields) |

## Files Overview

| File | Purpose |
|------|---------|
| `http/codec.go` | Codec interface + 4 implementations (data only) |
| `http/baseconn.go` | Generic BaseConn[I, O], OutgoingMessage union type |
| `http/ws.go` | WSServe, WSConn interface, JSONConn alias |
| `http/sseconn.go` | SSEConn[O] interface, BaseSSEConn[O], SSEServe handler factory |
| `http/ssehub.go` | SSEHub[O] session manager (register/broadcast/close) |
| `http/observer.go` | ConnObserver, ConnInfo, CloseReason |
| `http/webhooks/` | Standard Webhooks v1 signing, verification, `whsec_` secrets |
| `prom/` | Prometheus ConnMetrics and HTTPMetrics |
| `internal/loadtest/` | WebSocket client pool for load tests and the exercise |
| `internal/testcert/` | Self-signed certificate for TLS tests in `http/` and `grpcws/` |
| `http/graceful.go` | ListenAndServeGraceful with signal handling and drain timeout |
| `http/streamable.go` | StreamableServe for POST-that-optionally-streams (MCP 2025-03-26) |
| `grpcws/*.go` | gRPC streaming over WebSocket |
| `hybrid/connectbridge/bridge.go` | ConnectStreamBridge[T] — Connect server stream (any `Sender[T]`) → gRPC ServerStreamingServer adapter |
| `middleware/*.go` | HTTP/WebSocket middleware (Guard, rate limit, CORS, etc.) |
| `clients/typescript/` | TypeScript client library with codec support and mock utilities |
| `cmd/grpcws-demo/` | Multiplayer game demo with GameHub, `/metrics`, and the `-exercise` driver |
