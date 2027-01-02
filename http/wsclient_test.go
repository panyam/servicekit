package http

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type note struct {
	From string `json:"from"`
	N    int    `json:"n"`
}

var noteCodec = &TypedJSONCodec[note, note]{}

// rawServer runs serve on each upgraded connection.
func rawServer(t *testing.T, serve func(*websocket.Conn)) string {
	t.Helper()
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		serve(c)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// drain reads until the connection ends, so the server answers control frames.
func drain(c *websocket.Conn) {
	for {
		if _, _, err := c.ReadMessage(); err != nil {
			return
		}
	}
}

func dialNote(t *testing.T, ctx context.Context, url string, cfg *DialConfig) *WSClient[note, note] {
	t.Helper()
	c, err := DialWS(ctx, url, Codec[note, note](noteCodec), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// within fails the test when f takes longer than a few seconds, and returns
// its error.
func within(t *testing.T, what string, f func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("%s is still blocked", what)
		return nil
	}
}

func receive(c *WSClient[note, note]) func() error {
	return func() error { _, err := c.Receive(); return err }
}

type echoConn struct{ BaseConn[note, note] }

func (e *echoConn) HandleMessage(m note) error { e.SendOutput(m); return nil }

type echoHandler struct{ auth chan string }

func (h echoHandler) Validate(w http.ResponseWriter, r *http.Request) (*echoConn, bool) {
	h.auth <- r.Header.Get("Authorization")
	return &echoConn{BaseConn[note, note]{Codec: noteCodec}}, true
}

// The client and this package's own server, with many senders at once.
func TestDialWSTalksToWSServe(t *testing.T) {
	h := echoHandler{auth: make(chan string, 1)}
	srv := httptest.NewServer(WSServe(h, nil))
	defer srv.Close()
	c := dialNote(t, t.Context(), srv.URL, &DialConfig{Header: http.Header{"Authorization": {"Bearer x"}}})
	if got := <-h.auth; got != "Bearer x" {
		t.Errorf("the server saw Authorization %q", got)
	}

	const senders, each = 8, 50
	var wg sync.WaitGroup
	for s := range senders {
		wg.Go(func() {
			for n := range each {
				if err := c.Send(note{From: fmt.Sprint(s), N: n}); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	next := map[string]int{}
	for range senders * each {
		m, err := c.Receive()
		if err != nil {
			t.Fatal(err)
		}
		if m.N != next[m.From] {
			t.Fatalf("sender %s: got %d, want %d", m.From, m.N, next[m.From])
		}
		next[m.From]++
	}
	wg.Wait()
}

func TestDialWSReportsARefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad key", http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, err := DialWS(t.Context(), srv.URL, Codec[note, note](noteCodec), nil)
	var de *DialError
	if !errors.As(err, &de) || de.StatusCode != 401 || !strings.Contains(err.Error(), "bad key") || !errors.Is(err, websocket.ErrBadHandshake) {
		t.Errorf("got %v", err)
	}
}

func TestDialWSRefusesABadConfig(t *testing.T) {
	for name, c := range map[string]struct {
		url string
		cfg *DialConfig
	}{
		"scheme":             {"ftp://x", nil},
		"read before a ping": {"ws://x", &DialConfig{PingPeriod: time.Second, ReadTimeout: time.Second}},
	} {
		if _, err := DialWS(t.Context(), c.url, Codec[note, note](noteCodec), c.cfg); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := DialWS[note, note](t.Context(), "ws://x", nil, nil); err == nil {
		t.Error("no codec: no error")
	}
}

func TestReceiveSaysHowTheServerClosed(t *testing.T) {
	for code, check := range map[int]func(error) bool{
		websocket.CloseNormalClosure: func(err error) bool { return err == io.EOF },
		websocket.ClosePolicyViolation: func(err error) bool {
			var ce *websocket.CloseError
			return errors.As(err, &ce) && ce.Code == websocket.ClosePolicyViolation && ce.Text == "why"
		},
	} {
		url := rawServer(t, func(c *websocket.Conn) {
			c.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(code, "why"))
			drain(c)
		})
		if err := within(t, "Receive", receive(dialNote(t, t.Context(), url, nil))); !check(err) {
			t.Errorf("code %d: got %v", code, err)
		}
	}
}

func TestTheContextEndsTheConnection(t *testing.T) {
	gone := make(chan struct{})
	url := rawServer(t, func(c *websocket.Conn) { drain(c); close(gone) })
	why := errors.New("the call is over")
	ctx, cancel := context.WithCancelCause(t.Context())
	c := dialNote(t, ctx, url, nil)
	time.AfterFunc(20*time.Millisecond, func() { cancel(why) })
	if err := within(t, "Receive", receive(c)); !errors.Is(err, why) {
		t.Errorf("Receive: %v", err)
	}
	if err := c.Send(note{}); !errors.Is(err, why) {
		t.Errorf("Send: %v", err)
	}
	within(t, "the server", func() error { <-gone; return nil })
}

func TestCloseTellsTheServerAndEndsReceive(t *testing.T) {
	saw := make(chan error, 1)
	url := rawServer(t, func(c *websocket.Conn) { _, _, err := c.ReadMessage(); saw <- err })
	c := dialNote(t, t.Context(), url, nil)
	time.AfterFunc(20*time.Millisecond, func() { c.Close(); c.Close() })
	if err := within(t, "Receive", receive(c)); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Receive: %v", err)
	}
	if err := c.Send(note{}); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Send: %v", err)
	}
	if err := <-saw; !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Errorf("the server saw %v", err)
	}
}

func TestACodecErrorLeavesTheConnectionOpen(t *testing.T) {
	url := rawServer(t, func(c *websocket.Conn) {
		c.WriteMessage(websocket.TextMessage, []byte("not json"))
		c.WriteMessage(websocket.TextMessage, []byte(`{"n":7}`))
		drain(c)
	})
	c := dialNote(t, t.Context(), url, nil)
	if _, err := c.Receive(); err == nil {
		t.Error("no error for a bad message")
	}
	if m, err := c.Receive(); err != nil || m.N != 7 {
		t.Errorf("got %+v, %v", m, err)
	}
}

// A server that reads answers pings, so a quiet connection lasts. One that
// stopped reading answers nothing, and Receive gives up on it.
func TestPingsTellAQuietServerFromADeadOne(t *testing.T) {
	t.Parallel()
	cfg := &DialConfig{PingPeriod: 50 * time.Millisecond, ReadTimeout: time.Second}
	quiet := rawServer(t, func(c *websocket.Conn) {
		time.AfterFunc(2*time.Second, func() { c.WriteMessage(websocket.TextMessage, []byte(`{"n":1}`)) })
		drain(c)
	})
	if m, err := dialNote(t, t.Context(), quiet, cfg).Receive(); err != nil || m.N != 1 {
		t.Errorf("quiet server: %+v, %v", m, err)
	}

	stop := make(chan struct{})
	dead := rawServer(t, func(*websocket.Conn) { <-stop })
	defer close(stop)
	err := within(t, "Receive", receive(dialNote(t, t.Context(), dead, cfg)))
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Errorf("dead server: %v", err)
	}
}

// A caller that is busy for longer than ReadTimeout still gets its messages.
func TestASlowCallerDoesNotTimeOut(t *testing.T) {
	t.Parallel()
	url := rawServer(t, func(c *websocket.Conn) {
		c.WriteMessage(websocket.TextMessage, []byte(`{"n":1}`))
		c.WriteMessage(websocket.TextMessage, []byte(`{"n":2}`))
		drain(c)
	})
	c := dialNote(t, t.Context(), url, &DialConfig{PingPeriod: 50 * time.Millisecond, ReadTimeout: 500 * time.Millisecond})
	for n := 1; n <= 2; n++ {
		if m, err := c.Receive(); err != nil || m.N != n {
			t.Fatalf("got %+v, %v, want %d", m, err, n)
		}
		time.Sleep(700 * time.Millisecond)
	}
}

func TestSendGivesUpOnAServerThatStoppedReading(t *testing.T) {
	stop := make(chan struct{})
	url := rawServer(t, func(*websocket.Conn) { <-stop })
	defer close(stop)
	c := dialNote(t, t.Context(), url, &DialConfig{WriteTimeout: 100 * time.Millisecond})
	big := note{From: strings.Repeat("x", 1<<20)}
	err := within(t, "Send", func() error {
		for range 200 {
			if err := c.Send(big); err != nil {
				return err
			}
		}
		return nil
	})
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Errorf("got %v", err)
	}
}

func TestMaxMessageSize(t *testing.T) {
	url := rawServer(t, func(c *websocket.Conn) {
		c.WriteJSON(note{From: strings.Repeat("x", 2000)})
		drain(c)
	})
	c := dialNote(t, t.Context(), url, &DialConfig{MaxMessageSize: 1000})
	if _, err := c.Receive(); !errors.Is(err, websocket.ErrReadLimit) {
		t.Errorf("got %v", err)
	}
}
