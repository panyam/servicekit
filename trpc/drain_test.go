package trpc

import (
	"errors"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// registered waits for the router to see n connections.
func registered(t *testing.T, r *Router, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for r.openConns() != n {
		if time.Now().After(deadline) {
			t.Fatalf("router has %d connections, want %d", r.openConns(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDrainClosesClientsThatStay(t *testing.T) {
	r := wsRouter()
	c := dialWS(t, wsServer(t, r).URL, "", nil)
	registered(t, r, 1)

	start := time.Now()
	r.Drain(100 * time.Millisecond)
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("Drain took %v", took)
	}
	c.expect(`{"id":null,"method":"reconnect"}`)
	c.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _, err := c.conn.ReadMessage()
	var ce *websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != websocket.CloseServiceRestart {
		t.Fatalf("client read %v, want a 1012 close", err)
	}
	registered(t, r, 0)
}

func TestDrainReturnsWhenClientsLeave(t *testing.T) {
	r := wsRouter()
	c := dialWS(t, wsServer(t, r).URL, "", nil)
	registered(t, r, 1)
	go func() {
		c.conn.ReadMessage() // the reconnect notification
		c.conn.Close()
	}()
	start := time.Now()
	r.Drain(5 * time.Second)
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Drain waited %v for a client that had left", took)
	}
	if n := r.openConns(); n != 0 {
		t.Fatalf("%d connections left after Drain", n)
	}
}
