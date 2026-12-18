# The tRPC v11 wire, as this package serves it

tRPC has no written wire spec. Its TypeScript implementation defines it. This file records the shapes `trpc` follows. I read them from `@trpc/server` and `@trpc/client` 11.37.1 and `superjson` 2.2.7, and the interop suite in `interop/` checks them against those versions. Source paths below are relative to `@trpc/server/src/unstable-core-do-not-import/` unless they name another package.

## Error shape

Every error goes out in tRPC's default shape (`error/formatter.ts`):

```json
{"message": "no session", "code": -32004,
 "data": {"code": "NOT_FOUND", "httpStatus": 404, "path": "get-session", "sessionId": "s1"}}
```

`code` holds the JSON-RPC number from `rpc/codes.ts`. Five codes share `-32603`, so clients read `data.code`. `data.httpStatus` comes from `http/getHTTPStatusCode.ts`. `data.path` is left out for errors outside a procedure. Any extra `data` fields come from `Error.Data`. In TypeScript a custom `errorFormatter` would add them.

The transformer serializes the whole error shape, as it does a result's `data` (`transformer.ts`, `transformTRPCResponseItem`).

## HTTP

The path after the prefix names the procedure. `?batch=1` makes it a comma-separated list (`/trpc/a,b?batch=1`).

| Call | Request | Input |
|---|---|---|
| query | `GET` | `?input=` holds JSON. For a batch it holds an object keyed by call index: `{"0":…,"1":…}` |
| mutation | `POST`, `content-type: application/json` | the body, with the same batch keying. An empty body means no input |

Each input goes through the transformer's input side on its own. A batch can't mix procedure types, and `httpBatchLink` keeps queries and mutations in separate batches. A `HEAD` gets `204`.

With `maxBatchSize` set, a batch with more paths fails as a whole with `BAD_REQUEST`, "Batch call exceeds maximum size" (`http/contentType.ts`). Over WebSocket, an array frame that is too long runs nothing. Each request in it that has a number or string id and isn't `subscription.stop` gets that error under its id. A frame with none of those gets one error with `"id":null` (`adapters/ws.ts`).

**httpLink and httpBatchLink.** A single call answers `{"result":{"data":…}}` or `{"error":shape}`. A batch answers an array of those, in call order. The status is the shared status of every item, or `207` when they differ (`getHTTPStatusCode`).

**httpBatchStreamLink.** This link sends `trpc-accept: application/jsonl` (or `accept: application/jsonl`) and always batches. The response has status 200 and `content-type: application/json`, and its body is JSON Lines (`stream/jsonl.ts`). Each line is serialized whole by the transformer. The first line is the head. Each call index maps to a promise placeholder there:

```
{"0":[[0],[null,0,0]],"1":[[0],[null,0,1]]}
```

`[[0],[null,0,K]]` means "the value is a promise (type `0`) at chunk K". As each call settles, a line resolves its chunk with status `0` (fulfilled):

```
[1,0,[[{"result":{"data":{"id":"b"}}}]]]
[0,0,[[{"error":{"message":"…","code":-32004,"data":{…}}}]]]
```

`@trpc/server` wraps `result` and `data` in further promises. The client awaits each level with `Promise.resolve`, so it reads plain values the same way (`httpBatchStreamLink.ts`). Lines come in completion order. An error still resolves its chunk as fulfilled, with an `error` object, as `@trpc/server` does.

Subscriptions over HTTP use `httpSubscriptionLink` (SSE). This package doesn't serve it and answers `METHOD_NOT_SUPPORTED`.

## WebSocket

The same handler upgrades a WebSocket request. The text frames `PING` and `PONG` bypass JSON. The server answers `PING` with `PONG`, and pings an idle client with `PING`, which `wsLink` answers (`@trpc/client` `wsConnection.ts`).

If the URL has `?connectionParams=1`, the first message is `{"method":"connectionParams","data":{…}}`. Its values must be strings (`http/parseConnectionParams.ts`).

A client message is one request or a JSON array of them (`rpc/parseTRPCMessage.ts`):

```json
{"id": 1, "jsonrpc": "2.0", "method": "subscription",
 "params": {"path": "events", "input": {…}, "lastEventId": "e3"}}
{"id": 1, "method": "subscription.stop"}
```

`id` is a number or string, and never null, even on `subscription.stop`. Responses echo `id` and `jsonrpc`:

| When | Message |
|---|---|
| query or mutation result | `{"id":1,"result":{"type":"data","data":…}}` |
| subscription accepted | `{"id":1,"result":{"type":"started"}}` |
| subscription event | `{"id":1,"result":{"type":"data","data":…}}` |
| tracked event | `{"id":1,"result":{"type":"data","id":"e4","data":{"id":"e4","data":…}}}` |
| subscription ended | `{"id":1,"result":{"type":"stopped"}}` |
| error | `{"id":1,"error":shape}`. A frame that doesn't parse gets `"id":null` |
| server restarting | `{"id":null,"method":"reconnect"}` |

A subscription that fails after `started` gets its error and then `stopped`, without waiting for the client. One that fails before `started` (bad input, a resume store that refuses) gets the error alone. `@trpc/server` does the same: it sends `stopped` after any run that got past `started`, and returns early when setup fails (`adapters/ws.ts`). `wsLink` ends the subscription on the error and ignores the `stopped`.

After the reconnect notification, wsLink closes its old socket on its own once its subscriptions have moved. `Drain` closes any socket still open after its grace period with code 1012.

A tracked event repeats its id inside `data`, and the transformer serializes that `{id, data}` object (`adapters/ws.ts`). `wsLink` keeps the last `result.id`. It sends that id back as `params.lastEventId` when it resubscribes after a reconnect. A duplicate subscription id gets `BAD_REQUEST`.

## superjson

`superjson.serialize` gives `{"json":…,"meta":{"values":…,"v":1}}`. `meta` appears only when something needed annotating. `values` maps a path to the value's type, with keys joined by `.`, and `.` and `\` escaped with `\`. A root value gets an array instead of a map:

```json
{"json":{"at":"1970-01-01T00:00:00.000Z"},"meta":{"values":{"at":["Date"]},"v":1}}
{"json":"1970-01-01T00:00:00.000Z","meta":{"values":["Date"],"v":1}}
```

Dates are `toISOString()`: UTC with milliseconds. `undefined` becomes `null` with the type `undefined`, at the root too (`{"json":null,"meta":{"values":["undefined"],"v":1}}`). `JSON.stringify` drops a `json` key that is `undefined`, so the decoder also accepts an envelope with no `json`. `meta.referentialEqualities` lists repeated references. Without `dedupe`, `json` still holds every copy, so this package ignores it.
