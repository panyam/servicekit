// Package trpc serves the tRPC v11 wire from Go, so a TypeScript frontend
// built on @trpc/client can talk to a Go server unchanged.
//
// Register procedures on a Router with Query, Mutation and Subscription,
// then mount Router.Handler. It serves httpLink, httpBatchLink and
// httpBatchStreamLink over HTTP, and wsLink over WebSocket on the same path.
// Pick the Transformer the client uses: JSON, or SuperJSON for
// `transformer: superjson`.
//
// tRPC has no written wire spec, and its TypeScript implementation defines
// it. WIRE.md records the shapes this package follows, and the interop suite
// in interop/ runs the pinned @trpc/client against it.
package trpc
