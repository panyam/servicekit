# Upgrading Guide

## v0.2.x → v0.3.0: gorilla types leave the API

Say your connection overrides `OnStart`. It took a gorilla `*websocket.Conn`, so your code depended on our choice of WebSocket library. It now takes a `gohttp.Socket`. gorilla/websocket still does the work underneath, and nothing on the wire changes.

Most apps change one line, or none. If you embed `JSONConn` or `BaseConn`, don't override `OnStart`, and set only `config.Upgrader.CheckOrigin`, your code still compiles.

| Before | After (`gohttp` = `servicekit/http`) |
|---|---|
| `OnStart(conn *websocket.Conn) error` | `OnStart(conn gohttp.Socket) error` |
| `ReadMessage(conn *websocket.Conn) (I, error)` | `ReadMessage(conn gohttp.Socket) (I, error)` |
| `Upgrader: websocket.Upgrader{...}` in a `WSConnConfig` | `Upgrader: gohttp.Upgrader{...}`, with the same field names |
| `upgrader.Upgrade(w, r, nil)`, then `WSHandleConn(conn, ...)` | the same calls, on a `gohttp.Upgrader` |
| `errors.As(err, &ce)` with `*websocket.CloseError`, and `ce.Text` | `*gohttp.CloseError`, and `ce.Reason` |
| `websocket.ErrReadLimit`, `websocket.ErrCloseSent` | `gohttp.ErrReadLimit`, `gohttp.ErrCloseSent` |
| `DialConfig{Dialer: &websocket.Dialer{TLSClientConfig: t}}` | `DialConfig{TLSClientConfig: t}`; `Proxy`, `NetDialContext`, `Subprotocols` and `HandshakeTimeout` move the same way |

`WSConnWriteMessage`, `grpcutil.WSConnWriteError` and `grpcutil.WSConnJSONReaderWriter` take a `Socket` too. The three `grpcws` stream connections have the new `OnStart`.

Watch for these:

- **The compiler finds the old `OnStart`.** An override with the old signature no longer satisfies `WSConn`, so `WSServe` fails to compile. It can't be skipped silently.
- **The compiler doesn't find old error checks.** `errors.As` with a `*websocket.CloseError` still compiles and never matches. Search for `websocket.CloseError`, `websocket.IsCloseError` and `websocket.Err` near servicekit calls.
- **`Socket` is smaller than gorilla's `Conn`.** It has `ReadMessage`, `WriteMessage`, `WriteClose`, `Close`, the two deadlines, `SetReadLimit`, `Subprotocol` and `RemoteAddr`. `WriteJSON`, `NextWriter` and the ping and pong handlers are gone. Send with `SendOutput`.
- **`WriteBufferPool` is gone** from the upgrader, and the cookie jar, compression and buffer settings are gone from the dialer. Open an issue if you used one.
- **A nil `Proxy` now means the environment's proxy.** In a gorilla `Dialer` it meant none.

### Our own dependents

We searched each dependent's default branch on GitHub, and ran `go vet` on local clones of six of them against this version (2027-01-01).

| Repo | What to change |
|---|---|
| demokit | `web/serve.go`: the `ws` field and `OnStart` on `liveConn` take `gohttp.Socket`, and the gorilla import goes. `forceClose` still calls `Close()`. `serve_test.go` keeps its gorilla import |
| massrelay | nothing. Its tests dial with gorilla directly, and that still works |
| mcpkit | nothing. Its massrelay relay client has its own gorilla dialer, and could move to `DialWS` later |
| chakra, protokit | nothing |
| iplane | nothing for this version. It fails to build on any v0.2.x or later until `connectbridge` moves to `servicekit/hybrid/connectbridge` (see v0.2.0 below) |
| agni, blog, declaire, diffpp, eventkit, excaliframe, galore, goapplib, jaala, lilbattle, notation, notations, oneauth, s3gen, sdl, slyds, tlex | nothing found in the search. We didn't build these |


## Trusted proxies: `TrustedProxies` replaces `ClientIPExtractor` (issue #67)

Nothing breaks in this release. Two things change.

1. **Explicit lists walk X-Forwarded-For right to left.** Say you trust `10.0.0.0/8` and a request from `10.0.0.1` carries `X-Forwarded-For: 1.2.3.4, 203.0.113.50`. The client wrote `1.2.3.4` itself, and your proxy appended `203.0.113.50`. `ClientIP` used to return `1.2.3.4`, so any client could pick its own rate-limit key. It now returns `203.0.113.50`. Trusted hops are skipped, and when every entry is trusted the leftmost wins.
2. **The empty-list default is deprecated.** `NewClientIPExtractor(nil)`, `SetTrustedProxies(nil)` and the package default before any call trust every peer, so any client can set its own address. That still works, and still returns the leftmost entry, but a later release will make an empty list trust nobody.

To move now:

```go
proxies, err := middleware.ParseTrustedProxies(cfg.TrustedProxies) // errors on a bad entry
if err != nil {
    log.Fatal(err)
}
middleware.SetDefaultTrustedProxies(proxies) // replaces SetTrustedProxies; empty trusts nobody
rl.Middleware(proxies.ClientIP)              // or nil to use the default above
secure := proxies.IsHTTPS(r)                 // new: X-Forwarded-Proto / Forwarded proto=
```

If you relied on trust-everyone because only your proxy can reach the port, say so explicitly with `[]string{"0.0.0.0/0", "::/0"}`.

Services that accept credentials can call `middleware.CheckPlaintext(addr, tlsOn, proxies)` at startup. It refuses plain HTTP on a non-loopback address unless trusted proxies are named.


## v0.1.x → v0.2.0

v0.2.0 batches every breaking change we had queued. In order of how likely you are to hit it:

1. **Initialisms.** `ConnId()` is now `ConnID()` on `WSConn`, `BiDirStreamConn` and `SSEConn`, so an embedder that overrides it renames its method, and every call site changes. Wire JSON (`"connId"`, `"pingId"`) is unchanged.
2. **Proto codecs and gRPC helpers moved** out of `servicekit/http` (table below).
3. **`EventStore.Replay` returns an iterator**, `iter.Seq2[StoredEvent, error]`. Loop over it with `for ev, err := range store.Replay(id, last)`, or call `gohttp.ReplayAll(store, id, last)` for the old slice. A custom store implements `Replay` as an iterator, and must not hold a lock its `Store` needs while it yields.
4. **`connectbridge` moved** to `github.com/panyam/servicekit/hybrid/connectbridge` (a separate module). `NewConnectStreamBridge` now takes any `Sender[T]` (`Send(*T) error`). A Connect v1 `*connect.ServerStream[T]` still fits, so v1 callers change only the import.
5. **`auth/` is deleted.** Use goapplib's `WithAuth` mixin and its oneauth-backed `AuthService`, or oneauth directly.
6. **`hybrid` is on Connect v2** (`connectrpc.com/connect/v2`). See `hybrid/README.md`.

| Before | After |
|---|---|
| `ConnId()`, `ConnIdStr`, `PingId` | `ConnID()`, `ConnIDStr`, `PingID` |
| `gohttp.JsonGet`, `JsonToQueryString`, `NewJsonRequest` | `gohttp.JSONGet`, `JSONToQueryString`, `NewJSONRequest` |
| `gohttp.MakeUrl`, `NormalizeWsUrl` | `gohttp.MakeURL`, `NormalizeWSURL` |
| `gohttp.DefaultHttpClient`, `LowQPSHttpClient`, `MediumQPSHttpClient`, `HighQPSHttpClient` | `…HTTPClient` |
| `events, err := store.Replay(id, last)` | `events, err := gohttp.ReplayAll(store, id, last)` |
| `github.com/panyam/servicekit/connectbridge` | `github.com/panyam/servicekit/hybrid/connectbridge` |
| `github.com/panyam/servicekit/auth` | removed |

There are no deprecated wrappers: we checked mcpkit, massrelay, chakra, declaire, demokit, goapplib, oneauth and lilbattle, and only `ConnId` (7 call sites) and `Replay` (2, in mcpkit) have outside callers.

### Proto codecs and gRPC helpers moved

`servicekit/http` no longer imports grpc or protobuf, so a JSON-only server stops linking them (a minimal WebSocket server goes from 14.8 MB to 9.5 MB). Six exported names moved to two sub-packages, and their behaviour is unchanged:

| Before (`gohttp` = `servicekit/http`) | After |
|---|---|
| `gohttp.ProtoJSONCodec` | `protocodec.ProtoJSONCodec` (`servicekit/http/protocodec`) |
| `gohttp.BinaryProtoCodec` | `protocodec.BinaryProtoCodec` |
| `gohttp.SendJsonResponse` | `grpcutil.SendJSONResponse` (`servicekit/http/grpcutil`) |
| `gohttp.ErrorToHttpCode` | `grpcutil.ErrorToHTTPCode` |
| `gohttp.WSConnWriteError` | `grpcutil.WSConnWriteError` |
| `gohttp.WSConnJSONReaderWriter` | `grpcutil.WSConnJSONReaderWriter` |

There are no deprecated aliases. An alias left in `servicekit/http` would have to import the new package, which would pull protobuf straight back in. The fix is an import line and a package prefix:

```go
import "github.com/panyam/servicekit/http/protocodec"

conn.Codec = &protocodec.ProtoJSONCodec[*pb.Action, *pb.State]{NewInput: newAction}
```

`grpcws`, `middleware` and everything else in `servicekit/http` keep their import paths.

## JSONConn → Typed BaseConn (Optional)

`JSONConn` (alias for `BaseConn[any, any]`) works well for dynamic JSON and is **not deprecated**. But if you want compile-time type safety, you can upgrade to typed messages with minimal changes.

### Before: JSONConn (untyped)

```go
type MyConn struct {
    gohttp.JSONConn
}

func (c *MyConn) HandleMessage(msg any) error {
    // Must type-assert at runtime
    m := msg.(map[string]any)
    action := m["action"].(string)
    // ...
    c.SendOutput(map[string]any{"status": "ok"})
    return nil
}

type MyHandler struct{}

func (h *MyHandler) Validate(w http.ResponseWriter, r *http.Request) (*MyConn, bool) {
    return &MyConn{
        JSONConn: gohttp.JSONConn{Codec: &gohttp.JSONCodec{}, NameStr: "MyConn"},
    }, true
}
```

### After: BaseConn with TypedJSONCodec (typed)

```go
type Command struct {
    Action string `json:"action"`
    Data   any    `json:"data"`
}

type Response struct {
    Status string `json:"status"`
    Error  string `json:"error,omitempty"`
}

type MyConn struct {
    gohttp.BaseConn[Command, Response]
}

func (c *MyConn) HandleMessage(msg Command) error {
    // msg is already typed — no assertion needed
    switch msg.Action {
    case "join":
        c.SendOutput(Response{Status: "ok"})
    default:
        c.SendOutput(Response{Status: "error", Error: "unknown action"})
    }
    return nil
}

type MyHandler struct{}

func (h *MyHandler) Validate(w http.ResponseWriter, r *http.Request) (*MyConn, bool) {
    return &MyConn{
        BaseConn: gohttp.BaseConn[Command, Response]{
            Codec:   &gohttp.TypedJSONCodec[Command, Response]{},
            NameStr: "MyConn",
        },
    }, true
}
```

### What changes

| | JSONConn (untyped) | BaseConn[I, O] (typed) |
|---|---|---|
| **Embed** | `gohttp.JSONConn` | `gohttp.BaseConn[Input, Output]` |
| **Codec** | `&gohttp.JSONCodec{}` | `&gohttp.TypedJSONCodec[I, O]{}` |
| **HandleMessage** | `msg any` — type-assert at runtime | `msg Input` — typed at compile time |
| **SendOutput** | `any` — pass `map[string]any` | `Output` — pass typed struct |
| **Wire format** | JSON (unchanged) | JSON (unchanged) |

### When to upgrade

- **Stay with JSONConn** if: messages have variable structure, you're prototyping, or you handle many different message types in one connection
- **Upgrade to typed** if: you have well-defined request/response types, want IDE autocomplete, or want the compiler to catch type mismatches

The wire format is identical — both use JSON text frames. Clients don't need to change.

## http.Call: generic signature, options, secure TLS default (issue #28)

`http.Call` was reworked to address five gaps: no context propagation, no typed destination, 204 No Content failed, error body/headers were lost, and TLS verification was disabled on the default clients. This is a breaking change.

### Signature change

Before:
```go
func Call(req *http.Request, client *http.Client) (any, error)
```

After:
```go
func Call[T any](ctx context.Context, req *http.Request, opts ...CallOption) (T, error)
func CallVoid(ctx context.Context, req *http.Request, opts ...CallOption) error
```

- `ctx` is explicit — cancel mid-call by canceling the context.
- `T` is the decoded type. No more `any` round-trip-via-map.
- `CallVoid` for endpoints whose response body you don't need (DELETE 204, ack-style POST).
- Empty 2xx bodies (204 No Content) now succeed: `Call[T]` returns the zero value, `CallVoid` returns nil.

### Call-site migration

| Use | Before | After |
|---|---|---|
| Typed JSON response | `r, err := Call(req, c)` then re-decode | `u, err := Call[User](ctx, req, WithClient(c))` |
| Map/dynamic response | `r, err := Call(req, c)` | `m, err := Call[map[string]any](ctx, req, WithClient(c))` |
| 204 / void response | (errored) | `err := CallVoid(ctx, req)` |
| Custom client | second positional arg | `Call[T](ctx, req, WithClient(c))` |

### HTTPError now preserves body and headers

Before:
```go
type HTTPError struct {
    Code    int
    Message string
}
```

After:
```go
type HTTPError struct {
    Code   int
    Body   []byte       // raw response body
    Header http.Header  // response headers (Retry-After, rate-limit, etc.)
}
```

If you previously read `Message`, switch to `string(err.Body)`. `HTTPErrorCode(err)` is unchanged.

### TLS default flipped to secure

`DefaultHttpClient`, `LowQPSHttpClient`, `MediumQPSHttpClient`, and `HighQPSHttpClient` no longer set `InsecureSkipVerify: true`. Calls to public APIs now verify certificates by default.

For internal endpoints with self-signed certificates, use `WithInsecureTLS()`:

```go
data, err := Call[Response](ctx, req, WithInsecureTLS())
```

Or pass a custom `*http.Client` whose transport you control via `WithClient`.
