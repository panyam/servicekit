# ServiceKit Architecture

## Overview

ServiceKit is a Go library providing production-grade WebSocket and SSE (Server-Sent Events) infrastructure for real-time applications. It builds on top of the Gorilla WebSocket library with abstractions for concurrent message handling, connection lifecycle management, gRPC streaming integration, and server-push via SSE.

## Core Design Principles

### 1. Separation of Concerns

The architecture separates:
- **Transport** (WebSocket connection handling) from **Encoding** (message serialization)
- **Connection management** (lifecycle, heartbeats) from **Business logic** (message handling)
- **Generic infrastructure** (`BaseConn[I, O]`) from **Protocol-specific implementations** (`grpcws`)

### 2. Generic Type Safety

The library uses Go generics extensively:
- `BaseConn[I, O]` - Input type `I`, Output type `O`
- `Codec[I, O]` - Encoder/decoder for message types
- Stream handlers parameterized by proto message types

### 3. Composable Lifecycle Hooks

Connections implement lifecycle interfaces:
```
OnStart(conn) → HandleMessage(msg) → OnClose()
                     ↓
                OnError(err)
                     ↓
                OnTimeout()
```

## Package Structure

```
servicekit/
├── http/                    # Core WebSocket + SSE infrastructure
│   ├── codec.go            # Codec interface + implementations
│   ├── baseconn.go         # Generic BaseConn[I, O]
│   ├── ws.go               # WebSocket serving, WSConn interface
│   ├── bidir.go            # BiDirStreamConn interface
│   ├── sseconn.go          # SSEConn[O], BaseSSEConn[O], SSEServe
│   ├── ssehub.go           # SSEHub[O] session manager
│   ├── graceful.go         # ListenAndServeGraceful shutdown helper
│   ├── streamable.go       # StreamableServe (POST-that-optionally-streams)
│   ├── observer.go         # ConnObserver, ConnInfo, CloseReason (no metrics deps)
│   ├── utils.go            # HTTP/WS utilities
│   ├── protocodec/         # ProtoJSONCodec, BinaryProtoCodec (imports protobuf)
│   ├── grpcutil/           # gRPC-status → HTTP/WS error helpers (imports grpc)
│   └── webhooks/           # Standard Webhooks signing and verification (stdlib only)
│
├── grpcws/                  # gRPC-over-WebSocket
│   ├── conn.go             # Shared types, GRPCWSCodec
│   ├── server_stream.go    # Server streaming support
│   ├── client_stream.go    # Client streaming support
│   └── bidi_stream.go      # Bidirectional streaming
│
├── middleware/               # HTTP middleware (Guard, rate limit, CORS, etc.)
│
├── prom/                    # Prometheus: ConnMetrics (a ConnObserver), HTTPMetrics
│
├── internal/loadtest/       # WebSocket client driver for load tests and the exercise
├── internal/testcert/       # Self-signed certificate for TLS tests
│
├── hybrid/                  # Separate Go module: grpcws + grpc-gateway + Connect v2
│   ├── hybrid.go           # ProtoJSON (one JSON config for all three), Mux
│   ├── connectbridge/      # ConnectStreamBridge[T]: a Connect server stream (any
│   │                       # Sender[T], v1 or v2) as grpc.ServerStreamingServer[T]
│   ├── demo/               # GameService served three ways, plus interop tests
│   └── cmd/demo/           # `make -C hybrid exercise`
│
├── trpc/                    # Separate Go module: the tRPC v11 wire for @trpc/client
│   ├── http.go, jsonl.go   # httpLink, httpBatchLink, httpBatchStreamLink
│   ├── ws.go               # wsLink on BaseConn: subscriptions, PING/PONG, reconnect
│   ├── subscription.go     # Sink[O], WithResume over http.EventStore
│   ├── superjson.go        # Date as time.Time; other superjson types rejected
│   ├── WIRE.md             # the wire shapes, with their @trpc/server sources
│   └── interop/            # the pinned @trpc/client, run by TestInterop
│
└── cmd/                     # Examples
    ├── timews/             # Basic WebSocket example
    └── grpcws-demo/        # gRPC streaming demo, /metrics, `make exercise`
```

## Key Components

### SSE (Server-Sent Events)

The `http` package provides SSE support via `SSEConn[O]` and `SSEHub[O]`, mirroring the WebSocket patterns:

**SSEConn[O]** — Write-only counterpart to BaseConn[I, O]:
```
HTTP Request → SSEHandler.Validate() → SSEConn created
    → Set SSE headers (text/event-stream, no-cache)
    → OnStart(w, r) → [keepalive/sends...] → client disconnect → OnClose()
```

- Uses `conc.Writer[SSEOutgoingMessage[O]]` for thread-safe writes (same pattern as BaseConn)
- Uses `Codec.Encode` for serializing typed output to SSE data fields
- Keepalive via SSE comments (`: keepalive\n\n`) at configurable interval
- Context-aware: tied to `r.Context()`, cleans up on client disconnect
- Per WHATWG SSE spec: https://html.spec.whatwg.org/multipage/server-sent-events.html

**SSEHub[O]** — Session manager for SSE connections:
- Instance-based (not global) for testability
- Register/Unregister connections by ConnID
- Send (targeted) and Broadcast (all) with optional event types
- CloseAll for graceful shutdown

| BaseConn[I, O] (WebSocket) | BaseSSEConn[O] (SSE) |
|---|---|
| Read + Write | Write only |
| WebSocket ping/pong frames | `: keepalive` SSE comments |
| `conc.Writer[OutgoingMessage[O]]` | `conc.Writer[SSEOutgoingMessage[O]]` |
| `OnStart(Socket)` | `OnStart(ResponseWriter, *Request)` |
| `WSServe()` handler factory | `SSEServe()` handler factory |

**Important:** SSE endpoints require `http.Server.WriteTimeout = 0` to prevent the server from closing long-lived connections. See `middleware.ApplyDefaults` documentation.

### Graceful Shutdown

`ListenAndServeGraceful` provides signal-aware HTTP server lifecycle management:

```
Start srv.ListenAndServe() (Serve with WithListener, the TLS form with WithTLS/WithTLSConfig) → Block on signal/context
    → signal.Stop (a second Ctrl-C now kills the process)
    → OnShutdown callbacks (SSEHub.CloseAll, etc.)
    → cancel request contexts (WithCancelRequests, default on)
    → srv.Shutdown(drainCtx)
    → on drain timeout: srv.Close(), return ErrDrainTimeout
```

Key design: OnShutdown callbacks run BEFORE `srv.Shutdown()` so they can send goodbye events to SSE/WS clients while connections are still open. SSE connections need explicit close (via `hub.CloseAll()`) to unblock `SSEServe` select loops. WS connections drain automatically when `srv.Shutdown()` closes TCP connections.

Request contexts are cancelled after the callbacks, through a wrapped `srv.BaseContext`, so handlers that block on `r.Context().Done()` (Connect server streams, SSE outside `SSEHub`, long-polls) return instead of holding the drain for the full timeout. `WithCancelRequests(false)` turns this off for servers whose short requests must not see a cancelled context mid-flight.

TLS goes through `srv.ServeTLS` rather than a `tls.NewListener` the caller wraps. `ServeTLS` adds `h2` and `http/1.1` to `NextProtos` from `srv.Protocols`, and gRPC clients need `h2`. `WithTLSConfig` clones the caller's config into `srv.TLSConfig`.

### Streamable HTTP

`StreamableServe` implements the "POST-that-optionally-streams" pattern from MCP 2025-03-26. A single endpoint returns either `application/json` (SingleResponse) or `text/event-stream` (StreamResponse) based on the handler's decision.

The streaming path is request-scoped (not a long-lived connection like SSEConn), using a channel-based `StreamResponse` for backpressure control. The handler creates a channel, spawns a goroutine to write events, and closes the channel when done.

### Transport/Codec Separation

The architecture cleanly separates **transport concerns** from **encoding concerns**:

**Transport Layer** (BaseConn, grpcws):
- WebSocket connection management
- Ping/pong heartbeats (always JSON)
- Error messages (always JSON)
- Thread-safe writes via OutgoingMessage union type

**Codec Layer** (Codec interface):
- Data message encoding/decoding only
- No knowledge of control messages

This separation ensures control messages work consistently even with binary protocols.

### Codec System

The `Codec[I, O]` interface handles **data messages only**:

```go
type Codec[I any, O any] interface {
    Decode(data []byte, msgType MessageType) (I, error)
    Encode(msg O) ([]byte, MessageType, error)
}
```

**Built-in implementations:**
| Codec | Use Case |
|-------|----------|
| `JSONCodec` | Dynamic JSON messages |
| `TypedJSONCodec[I, O]` | Typed Go structs |
| `protocodec.ProtoJSONCodec[I, O]` | Protobuf with JSON wire format |
| `protocodec.BinaryProtoCodec[I, O]` | Protobuf with binary wire format |

`servicekit/http` and `middleware/` import nothing from grpc, protobuf, Connect or gorm. The proto codecs live in `http/protocodec` and the gRPC-status helpers in `http/grpcutil`, so a JSON-only server stays lean (9.5 MB against 14.8 MB for a minimal WebSocket server at v0.1.12). `scripts/check-deps.sh` enforces this in CI.

### BaseConn[I, O]

Generic connection type that handles:
- WebSocket read/write with codec
- Thread-safe writes via `OutgoingMessage[O]` union type
- Ping-pong heartbeat mechanism (transport-level, always JSON)
- Connection identification (`Name()`, `ConnID()`)

```go
type BaseConn[I any, O any] struct {
    Codec     Codec[I, O]
    Writer    *conc.Writer[OutgoingMessage[O]]
    NameStr   string
    ConnIDStr string
    PingID    atomic.Int64
    WriteTimeout time.Duration // per-write deadline; 0 = none
}

// OutgoingMessage is a union type for all outgoing messages
type OutgoingMessage[O any] struct {
    Data  *O         // Data message (uses codec)
    Ping  *PingData  // Ping message (always JSON)
    Error error      // Error message (always JSON)
    Close *CloseData // WebSocket close frame (queued by CloseAfterSend)
}
```

A failed write closes the socket, so the read loop exits and `OnClose` runs. `CloseAfterSend` queues final messages and a close frame. It arms a hard-close timer first, because the Writer's input is unbuffered and a stuck client blocks the queueing itself.

All writes go through the Writer with this union type, ensuring:
- Thread-safe concurrent writes
- Consistent handling of all message types
- No direct WebSocket writes that could cause race conditions

### gRPC-WebSocket Bridge

The `grpcws` package wraps gRPC client streams for WebSocket transport:

```
Browser → WebSocket → grpcws Handler → gRPC Stream → gRPC Server
                ↓
         JSON Envelope Protocol
         {"type": "data", "data": {...}}
```

**Stream interfaces:**
- `ServerStream[Resp]` - `Recv() (Resp, error)`
- `ClientStream[Req, Resp]` - `Send(Req)`, `CloseAndRecv()`
- `BidiStream[Req, Resp]` - `Send(Req)`, `Recv()`, `CloseSend()`

### Middleware Package

The `middleware` package provides composable HTTP middleware with no application-specific imports.

**Key design decisions:**

1. **`TrustedProxies` for forwarding headers**: X-Forwarded-For, X-Real-IP, X-Forwarded-Proto and Forwarded count only when the TCP peer is a listed proxy, and an empty list trusts nobody (#67). `ClientIP` walks X-Forwarded-For right to left, because each trusted hop vouches for the entry to its left. `ClientIPExtractor` wraps it for compatibility, and the package-level `ClientIP(r)` uses a default set by `SetDefaultTrustedProxies`.

2. **Generalized `RateLimiter` with `KeyFunc`**: The `Middleware(keyFunc)` method accepts a `func(*http.Request) string` that extracts the rate limit key. `nil` defaults to `ClientIP`. This generalizes per-IP limiting to per-anything (per-user, per-tenant, per-API-key).

3. **`Guard` as middleware chain**: `Use(mw...)` adds middleware functions; `Wrap(h)` applies them. The first `Use`'d middleware is outermost. Nil middleware are silently skipped. Applications compose their own chain order.

4. **`RequestID` injects into context**: The `RequestID` middleware stores the ID in the request context. `RequestLogger` automatically includes `request_id` in log output when present, so placing `RequestID` before `RequestLogger` in the Guard chain gives correlated logs for free.

5. **`HealthCheck` is an `http.Handler`, not middleware**: It gets mounted directly on a mux (`mux.Handle(hc.Path(), hc)`), not chained via Guard. This avoids health probes triggering auth, rate limiting, or logging.

6. **`ApplyDefaults` is a helper function, not middleware**: It mutates zero-valued timeout fields on `*http.Server`. SSE/streaming callers must set `WriteTimeout = 0` separately.

```
servicekit/middleware/
├── trustedproxies.go  # TrustedProxies (ClientIP, IsHTTPS), CheckPlaintext
├── clientip.go        # ClientIPExtractor, wrapper over TrustedProxies
├── ratelimit.go       # RateLimiter (global + per-key, KeyFunc)
├── connlimit.go       # ConnLimiter (atomic counter)
├── bodylimit.go       # BodyLimiter (request body size via MaxBytesReader)
├── origin.go          # OriginChecker (WebSocket origin allowlist)
├── cors.go            # CORS (origin-aware, reuses OriginChecker)
├── requestid.go       # RequestID (X-Request-Id generation/propagation)
├── logging.go         # RequestLogger (slog structured logging, includes request ID)
├── recovery.go        # Recovery (panic → 500 + stack trace)
├── health.go          # HealthCheck (health/readiness endpoint handler)
├── servertimeouts.go  # ApplyDefaults (http.Server timeout defaults)
├── guard.go           # Guard (composable middleware chain)
└── doc.go             # Package godoc
```

## What servicekit leaves out

servicekit moves messages over a connection. Storing an ordered stream of events is a streaming system's job, and Redis Streams, NATS JetStream and Kafka already do it. An app or a separate library connects one to a servicekit handler.

| servicekit does | A streaming system or the app does |
|---|---|
| Sends an id with each event | Assigns ids and order |
| Gives the handler the client's last id on reconnect | Stores events, with retention and TTL |
| Joins a replay to a live source (`trpc.WithResume`) | Fans out to subscribers and catches up slow ones |
| | Delivers events across replicas |

Only SSE and tRPC subscriptions have a last-event id in their protocol. WebSocket, gRPC and grpcws have none, so an app that resumes over those puts the id in its own request message.

`http.EventStore` is the interface between the two sides, and apps bring their own implementation ([README.md](README.md#resuming-after-a-reconnect) lists what it must do). mcpkit's SSE resume and `trpc.WithResume` both take one. `MemoryEventStore` is here for tests and single-process servers. Other stores and hubs don't go in this repo. [trpc/README.md](trpc/README.md#resuming-from-a-streaming-system) shows a handler that resumes straight from a stream.

## Message Flow

### Standard WebSocket

```
1. HTTP Request → WSHandler.Validate() → WSConn created
2. Upgrade to WebSocket
3. WSConn.OnStart(conn) → Initialize writer, start ping timer
4. Loop: ReadMessage() → HandleMessage(msg)
5. On error/close: OnClose() cleanup
```

### gRPC-WebSocket

```
1. HTTP Request → grpcws.Handler.Validate()
2. Create gRPC stream via CreateStream()
3. Upgrade to WebSocket
4. Start response forwarding goroutine
5. Handle incoming messages: data → gRPC Send, control → handle locally
6. On stream end: send stream_end (with ConnOptions.CloseOnStreamEnd, then a 1000 close frame and a hard close after CloseGracePeriod), cleanup
```

## Concurrency Model

**WebSocket:**
- **Reader**: Single goroutine reads from WebSocket
- **Writer**: `conc.Writer` handles concurrent sends safely
- **gRPC forwarding**: Separate goroutine for stream responses
- **Ping timer**: Background timer for heartbeats
- **Close timer**: armed by `CloseAfterSend`; closes the socket if the client never answers the close frame

**SSE:**
- **Writer**: `conc.Writer` handles concurrent sends (same as WebSocket)
- **Keepalive ticker**: Background timer sends SSE comments
- **No reader**: SSE is unidirectional (server → client)
- **Context**: `r.Context().Done()` detects client disconnect

## Configuration

### WSConnConfig

```go
type WSConnConfig struct {
    BiDirStreamConfig *BiDirStreamConfig
    Upgrader          Upgrader     // origin check, buffer sizes, subprotocols
    Observer          ConnObserver // default for conns that set none
}

type BiDirStreamConfig struct {
    PingPeriod time.Duration  // How often to send pings
    PongPeriod time.Duration  // Timeout for pong response
}
```

## Extension Points

1. **Custom Codec**: Implement `Codec[I, O]` for new serialization formats
2. **Custom WS Connection**: Embed `BaseConn` and override lifecycle methods
3. **Custom SSE Connection**: Embed `BaseSSEConn` and override `OnStart`/`OnClose`
4. **Custom Handler**: Implement `WSHandler` or `SSEHandler` for request validation/auth
5. **SSE Hub**: Use `SSEHub[O]` for session management, or build custom on top of `BaseSSEConn`
6. **Streamable Handler**: Use `StreamableServe` for POST-that-optionally-streams endpoints
7. **Stream Wrappers**: Implement stream interfaces for custom gRPC patterns
8. **Connection metrics**: Implement `ConnObserver`, or use `prom.ConnMetrics`

### The WebSocket library

gorilla/websocket does the WebSocket work, and no exported signature or error
in `http/`, `grpcws/` or `trpc/` mentions it. Connections see `http.Socket`,
and `http/socket.go` has the gorilla implementation. To try another library,
change that file. `make check-api` fails CI when another file imports
gorilla, or `http/` exports one of its types. Tests and `internal/loadtest` still dial with gorilla.

### Connection observer

`http.ConnObserver` is how servicekit reports connections without importing a
metrics library. `BaseConn` and `BaseSSEConn` call it: `ConnOpened` in
`OnStart`, `MessageSent` from the Writer after each frame, `MessageReceived`
after each decoded read, and `ConnClosed` once from `OnClose` with the
lifetime and a `CloseReason`.

The reason comes from two places. The Writer records `write_timeout` or
`write_error` when a write fails, and `CloseAfterSend` records
`server_close`. When the read loop ends, `WSHandleConn` settles the reason
(`client_close` by default, or `pong_timeout`, `read_error`,
`start_failed`), keeping a write failure or server close that was recorded
earlier. Anything recorded after that is ignored, because tearing a
connection down sets off more closes: cancelling a grpcws stream ends it,
which calls `CloseAfterSend`. A write that fails with
`http.ErrCloseSent` records nothing, since the socket answers a client's
close frame from inside `ReadMessage` and every later write fails that way.

`servicekit/prom` implements it for Prometheus, and lives in the root module.
`http/` and `middleware/` don't import it (`make check-deps` enforces this),
so a server that doesn't use it links no Prometheus code.
