package trpc

import (
	"time"

	gohttp "github.com/panyam/servicekit/http"
)

// hardClose bounds how long Drain waits for a close frame to go out before
// it drops the socket.
const hardClose = time.Second

// Drain empties the router's WebSocket connections before a shutdown. It
// sends the reconnect notification, as NotifyReconnect does, then waits up
// to grace for clients to leave. wsLink leaves on its own once it has moved
// to a new connection. Drain then closes any connection still open with
// code 1012 (service restart), and returns once they are gone or after
// another second.
//
// ListenAndServeGraceful's srv.Shutdown doesn't close connections that were
// upgraded to WebSocket, so call Drain from WithOnShutdown:
//
//	gohttp.WithOnShutdown(func() { r.Drain(5 * time.Second) })
func (r *Router) Drain(grace time.Duration) {
	r.NotifyReconnect()
	waitFor(func() bool { return r.openConns() == 0 }, grace)

	r.connsMu.Lock()
	for c := range r.conns {
		go c.CloseAfterSend(gohttp.CloseCodeServiceRestart, "service restart", hardClose)
	}
	r.connsMu.Unlock()
	waitFor(func() bool { return r.openConns() == 0 }, hardClose+100*time.Millisecond)
}

func (r *Router) openConns() int {
	r.connsMu.Lock()
	defer r.connsMu.Unlock()
	return len(r.conns)
}

func waitFor(done func() bool, limit time.Duration) {
	deadline := time.Now().Add(limit)
	for !done() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
}
