package trpc

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	gohttp "github.com/panyam/servicekit/http"
)

func TestNotifyReconnect(t *testing.T) {
	r := wsRouter()
	srv := wsServer(t, r)
	a := dialWS(t, srv.URL, "", nil)
	b := dialWS(t, srv.URL, "", nil)
	// A round trip on each makes sure both are registered.
	for _, c := range []*wsClient{a, b} {
		c.send(`PING`)
		c.next()
	}
	r.NotifyReconnect()
	for _, c := range []*wsClient{a, b} {
		c.expect(`{"id":null,"method":"reconnect"}`)
	}
}

func TestReconnectOnGracefulShutdown(t *testing.T) {
	r := wsRouter()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() {
		served <- gohttp.ListenAndServeGraceful(&http.Server{Handler: r.Handler("/trpc")},
			gohttp.WithListener(ln), gohttp.WithContext(ctx),
			gohttp.WithDrainTimeout(time.Second), gohttp.WithOnShutdown(r.NotifyReconnect))
	}()

	c := dialWS(t, "http://"+ln.Addr().String(), "", nil)
	c.send(`{"id":1,"method":"subscription","params":{"path":"count","input":{"forever":true}}}`)
	c.next()
	cancel()
	for {
		got := c.next()
		if strings.Contains(got, `"reconnect"`) {
			sameJSON(t, []byte(got), `{"id":null,"method":"reconnect"}`)
			break
		}
	}
	c.conn.Close()
	if err := <-served; err != nil {
		t.Fatalf("ListenAndServeGraceful: %v", err)
	}
}
