# servicekit/trpc

Serve a TypeScript frontend built on `@trpc/client` from Go, with the frontend unchanged. This module is a stopgap for apps moving off a Node tRPC server. If your client isn't tRPC, use servicekit's own transports.

This is its own Go module, so only servers that import it pull it in:

```
go get github.com/panyam/servicekit/trpc
```

## Versions covered

tRPC has no written wire spec. The TypeScript implementation defines it, so this package follows one pinned version and checks against it. `TestInterop` runs these versions against the Go server in CI (`interop/package.json`):

| Package | Version |
|---|---|
| `@trpc/client` | 11.37.1 |
| `@trpc/server` | 11.37.1 (the client imports its shared code) |
| `superjson` | 2.2.7 |

The legacy v10 wire isn't served. [WIRE.md](WIRE.md) records the shapes the package follows, each with the `@trpc/server` source it came from.

| Link | Served |
|---|---|
| `httpLink`, `httpBatchLink` | yes |
| `httpBatchStreamLink` | yes, as JSON Lines. Each call's line goes out as the call finishes |
| `wsLink` | yes: queries, mutations, subscriptions, `connectionParams`, `PING`/`PONG`, resume, reconnect |
| `httpSubscriptionLink` (SSE) | no. A subscription over HTTP gets `METHOD_NOT_SUPPORTED` |

## Usage

```go
r := trpc.NewRouter(trpc.WithTransformer(trpc.SuperJSON))

trpc.Query(r, "get-session", func(ctx context.Context, in GetSessionIn) (*Session, error) {
	token := trpc.Headers(ctx).Get("Authorization") // HTTP, or the WebSocket upgrade request
	s, ok := sessions[in.ID]
	if !ok {
		return nil, trpc.NewError(trpc.NotFound, "no session").WithData(map[string]any{"sessionId": in.ID})
	}
	return s, nil
})
trpc.Mutation(r, "rename", func(ctx context.Context, in RenameIn) (*Session, error) { ... })

store := gohttp.NewMemoryEventStore(1000)
trpc.Subscription(r, "events", func(ctx context.Context, in EventsIn, s *trpc.Sink[Event]) error {
	ch := hub.Listen(in.SessionID) // start listening first
	defer hub.Unlisten(ch)
	if err := s.Live(); err != nil { // then replay what the client missed
		return err
	}
	for {
		select {
		case ev := <-ch:
			if err := s.SendTracked(ev.ID, ev); err != nil {
				return err
			}
		case <-ctx.Done():
			return nil
		}
	}
}, trpc.WithResume(store, func(in EventsIn) string { return in.SessionID }))

mux.Handle("/trpc/", r.Handler("/trpc")) // HTTP links, and wsLink on the same URL
gohttp.ListenAndServeGraceful(srv, gohttp.WithOnShutdown(func() { r.Drain(5 * time.Second) }))
```

The client points every link at `/trpc`. For wsLink it uses `ws://host/trpc`:

```ts
const client = createTRPCClient<AppRouter>({
  links: [splitLink({
    condition: (op) => op.type === 'subscription',
    true: wsLink({ client: createWSClient({ url: 'ws://host/trpc', connectionParams: { token } }), transformer: superjson }),
    false: httpBatchLink({ url: 'http://host/trpc', transformer: superjson }),
  })],
});
```

## How the pieces behave

- **Inputs and outputs** decode from JSON into the input type, and encode from the output type with `encoding/json` rules. Missing input leaves the input at its zero value.
- **Errors.** A `*trpc.Error` reaches the client with its code, message and `Data`, as tRPC's default error formatter shapes it. Any other error reaches the client as `INTERNAL_SERVER_ERROR` with the message "Internal server error". `WithOnError` sees the original.
- **superjson.** `time.Time` goes out as a `Date`. A `Date` in the input decodes into a `time.Time` field. Any other superjson type in an input (`Map`, `Set`, `bigint`, ...) fails with `BAD_REQUEST` naming the type and its path.
- **Context.** `trpc.Headers(ctx)` returns the HTTP request headers, or the upgrade request's headers on WebSocket. `trpc.ConnectionParams(ctx)` returns wsLink's `connectionParams`.
- **Resume.** Publishers write each event with `trpc.StoreEvent` before they publish it. A client that reconnects with `lastEventId` gets the stored events after it, then the live ones, each exactly once. The subscription must call `Sink.Live` after it starts listening. Until then the Sink holds back what it sends.
- **Shutdown.** `Drain(grace)` sends tRPC's reconnect notification to every WebSocket client. wsLink then opens a new connection, possibly to another instance, and resubscribes with `lastEventId`. Drain waits up to `grace` for clients to leave, then closes the rest with 1012 (service restart). `srv.Shutdown` never closes upgraded connections, so Drain has to. `NotifyReconnect` sends only the notification.
- **Batch size.** `WithMaxBatchSize(n)` caps the calls in one HTTP batch or one WebSocket array frame. A batch over the cap runs nothing and gets `BAD_REQUEST`. There is no limit by default, as in `@trpc/server`.
- **Heartbeats** use tRPC's text `PING`. `WithWSConfig` sets the period, the pong timeout and the upgrader. The default upgrader allows every origin, so set `CheckOrigin` in production.

## Testing

`go test ./...` runs the unit tests. `TestInterop` skips until you run `pnpm install` in `interop/`, and `make ci-trpc` at the repo root runs it the way CI does.

To move to a newer tRPC, bump the pins in `interop/package.json` and run `pnpm install` there. pnpm 12 refuses a release younger than its minimum age, so it lists a fresh version under `minimumReleaseAgeExclude` in `interop/pnpm-workspace.yaml`. Then run `make ci-trpc`, check any changed shapes against `@trpc/server`'s source, and update WIRE.md and the table above.

Releases are tagged `trpc/vX.Y.Z`, with the X.Y.Z of the root release it was tested against, as `hybrid` does. The module requires a released servicekit, never a `replace`.
