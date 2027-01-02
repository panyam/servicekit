package http

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// pipeSocket is a Socket with no WebSocket library behind it.
type pipeSocket struct {
	in   chan string
	out  chan string
	done chan struct{}
	once sync.Once
}

func (p *pipeSocket) ReadMessage() (MessageType, []byte, error) {
	select {
	case m, ok := <-p.in:
		if !ok {
			return 0, nil, &CloseError{Code: CloseCodeNormal}
		}
		return TextMessage, []byte(m), nil
	case <-p.done:
		return 0, nil, net.ErrClosed
	}
}

func (p *pipeSocket) WriteMessage(_ MessageType, data []byte) error {
	p.out <- string(data)
	return nil
}
func (p *pipeSocket) WriteClose(int, string, time.Time) error { return nil }
func (p *pipeSocket) SetReadDeadline(time.Time) error         { return nil }
func (p *pipeSocket) SetWriteDeadline(time.Time) error        { return nil }
func (p *pipeSocket) SetReadLimit(int64)                      {}
func (p *pipeSocket) Subprotocol() string                     { return "" }
func (p *pipeSocket) RemoteAddr() net.Addr                    { return &net.TCPAddr{} }
func (p *pipeSocket) Close() error                            { p.once.Do(func() { close(p.done) }); return nil }

// A connection runs on any Socket, so the library underneath can change.
func TestWSHandleConnRunsOnAnySocket(t *testing.T) {
	s := &pipeSocket{in: make(chan string), out: make(chan string, 1), done: make(chan struct{})}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		WSHandleConn(s, &echoConn{BaseConn[note, note]{Codec: noteCodec}}, nil)
	}()
	s.in <- `{"n":3}`
	select {
	case got := <-s.out:
		if !strings.Contains(got, `"n":3`) {
			t.Errorf("got %s", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no echo")
	}
	close(s.in)
	within(t, "WSHandleConn", func() error { <-ended; return nil })
}

// upgraded runs serve on a Socket for each request, and returns the URL.
func upgraded(t *testing.T, up *Upgrader, serve func(Socket)) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer s.Close()
		serve(s)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSocketErrorsAreThisPackages(t *testing.T) {
	read, write := make(chan error, 1), make(chan error, 1)
	srv := upgraded(t, &Upgrader{}, func(s Socket) {
		_, _, err := s.ReadMessage()
		read <- err
		write <- s.WriteMessage(TextMessage, []byte("late"))
	})
	srv.Start()
	dialNote(t, t.Context(), srv.URL, nil).Close()
	var ce *CloseError
	if err := <-read; !errors.As(err, &ce) || ce.Code != CloseCodeNormal {
		t.Errorf("read: %v", err)
	}
	if err := <-write; !errors.Is(err, ErrCloseSent) {
		t.Errorf("write: %v", err)
	}
}

func TestSocketReadLimit(t *testing.T) {
	read := make(chan error, 1)
	srv := upgraded(t, &Upgrader{}, func(s Socket) {
		s.SetReadLimit(10)
		_, _, err := s.ReadMessage()
		read <- err
	})
	srv.Start()
	if err := dialNote(t, t.Context(), srv.URL, nil).Send(note{From: strings.Repeat("x", 100)}); err != nil {
		t.Fatal(err)
	}
	if err := <-read; !errors.Is(err, ErrReadLimit) {
		t.Errorf("got %v", err)
	}
}

// The zero Upgrader keeps the same-origin check.
func TestUpgraderChecksOrigin(t *testing.T) {
	for name, c := range map[string]struct {
		up   *Upgrader
		want bool
	}{
		"zero value": {&Upgrader{}, false},
		"allow all":  {&Upgrader{CheckOrigin: func(*http.Request) bool { return true }}, true},
	} {
		srv := upgraded(t, c.up, func(s Socket) { s.ReadMessage() })
		srv.Start()
		cl, err := DialWS(t.Context(), srv.URL, Codec[note, note](noteCodec), &DialConfig{Header: http.Header{"Origin": {"http://evil.example"}}})
		if cl != nil {
			cl.Close()
		}
		var de *DialError
		if errors.Is(err, websocket.ErrBadHandshake) {
			t.Errorf("%s: DialWS returned gorilla's error", name)
		}
		if c.want != (err == nil) || !c.want && (!errors.As(err, &de) || de.StatusCode != http.StatusForbidden) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// DialConfig's handshake fields all reach the dialer.
func TestDialWSHandshakeFields(t *testing.T) {
	server := make(chan string, 1)
	srv := upgraded(t, &Upgrader{Subprotocols: []string{"b", "a"}}, func(s Socket) {
		server <- s.Subprotocol()
		s.ReadMessage()
	})
	srv.StartTLS()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	dialed := ""
	c := dialNote(t, t.Context(), "wss://example.com/ws", &DialConfig{
		TLSClientConfig: &tls.Config{RootCAs: roots},
		Subprotocols:    []string{"a", "b"},
		NetDialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialed = addr
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
	})
	if s := <-server; s != "a" || c.Subprotocol() != "a" {
		t.Errorf("subprotocols: server %q, client %q", s, c.Subprotocol())
	}
	if dialed != "example.com:443" {
		t.Errorf("dialed %q", dialed)
	}
}

// Upgrade and the Error hook give errors of no gorilla type.
func TestUpgradeErrors(t *testing.T) {
	var hook error
	up := &Upgrader{Error: func(w http.ResponseWriter, _ *http.Request, status int, reason error) {
		hook = reason
		w.WriteHeader(status)
	}}
	rec := httptest.NewRecorder()
	_, err := up.Upgrade(rec, httptest.NewRequest("GET", "/", nil), nil)
	var he websocket.HandshakeError
	if err == nil || hook == nil || errors.As(err, &he) || errors.As(hook, &he) || rec.Code != http.StatusBadRequest {
		t.Errorf("err %T, hook %T, status %d", err, hook, rec.Code)
	}
}

func TestDialWSHandshakeTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0") // accepts, and never answers
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	err = within(t, "DialWS", func() error {
		_, err := DialWS(t.Context(), "ws://"+ln.Addr().String(), Codec[note, note](noteCodec), &DialConfig{HandshakeTimeout: 50 * time.Millisecond})
		return err
	})
	if err == nil {
		t.Error("no error")
	}
}
