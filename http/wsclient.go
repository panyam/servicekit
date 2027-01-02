package http

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

// DialConfig configures DialWS. The zero value works.
type DialConfig struct {
	// Header is sent with the upgrade request, for an Authorization header
	// say.
	Header http.Header

	// TLSClientConfig is for wss URLs. Nil means the defaults.
	TLSClientConfig *tls.Config

	// Proxy picks the proxy for the upgrade request. Nil means
	// http.ProxyFromEnvironment. For no proxy at all, return a nil URL.
	Proxy func(*http.Request) (*url.URL, error)

	// NetDialContext opens the network connection, for a Unix socket say.
	// Nil means a net.Dialer.
	NetDialContext func(ctx context.Context, network, addr string) (net.Conn, error)

	// Subprotocols are the ones to ask the server for, best first. See
	// WSClient.Subprotocol.
	Subprotocols []string

	// HandshakeTimeout bounds the connect and upgrade. Zero means 45 seconds,
	// and a negative value means no limit.
	HandshakeTimeout time.Duration

	// PingPeriod is how often the client sends a WebSocket ping frame. A
	// server answers those without its application seeing them. Zero means 30
	// seconds, and a negative value turns pings off.
	PingPeriod time.Duration

	// ReadTimeout is how long one Receive waits with nothing from the
	// server, pongs included, before it gives up on the connection. It must
	// be longer than PingPeriod. Zero means three ping periods, or no limit
	// when pings are off.
	ReadTimeout time.Duration

	// WriteTimeout bounds each Send. A server that stops reading fills the
	// socket, and then Send fails and the connection ends. Zero means 10
	// seconds, and a negative value means no limit.
	WriteTimeout time.Duration

	// MaxMessageSize is the largest message Receive accepts, in bytes. Zero
	// means no limit.
	MaxMessageSize int64
}

// DialError is a handshake that the server answered with something other than
// an upgrade, such as a 401.
type DialError struct {
	// StatusCode is the server's HTTP status.
	StatusCode int
	// Body is the start of the response body, at most 1 KB of it.
	Body string
	// Err is the dialer's error.
	Err error
}

func (e *DialError) Error() string {
	msg := fmt.Sprintf("websocket dial: %v (HTTP %d)", e.Err, e.StatusCode)
	if e.Body != "" {
		msg += ": " + e.Body
	}
	return msg
}

// Unwrap returns Err.
func (e *DialError) Unwrap() error { return e.Err }

// WSClient is the client end of a WebSocket, with typed messages. I is what
// the server sends, and O is what this end sends. Get one from DialWS.
//
// Any number of goroutines may call Send and Close. Only one at a time may
// call Receive.
type WSClient[I any, O any] struct {
	conn  *socket
	codec Codec[I, O]
	ctx   context.Context
	stop  context.CancelFunc

	readTimeout  time.Duration
	writeTimeout time.Duration

	writeMu sync.Mutex
	closed  atomic.Bool
}

// DialWS connects to a WebSocket server. rawURL is a ws or wss URL, and http
// and https mean the same two. A nil cfg is the zero DialConfig.
//
// ctx covers the whole connection and not only the handshake. When it ends, a
// blocked Send or Receive returns its cause and the socket closes. To limit
// the handshake alone, set HandshakeTimeout.
//
// A server that refuses the upgrade gives a *DialError.
func DialWS[I any, O any](ctx context.Context, rawURL string, codec Codec[I, O], cfg *DialConfig) (*WSClient[I, O], error) {
	if codec == nil {
		return nil, errors.New("websocket dial: no codec")
	}
	var c DialConfig
	if cfg != nil {
		c = *cfg
	}
	switch {
	case c.PingPeriod == 0:
		c.PingPeriod = 30 * time.Second
	case c.PingPeriod < 0:
		c.PingPeriod = 0
	}
	if c.ReadTimeout == 0 {
		c.ReadTimeout = 3 * c.PingPeriod
	}
	if c.ReadTimeout < 0 || c.ReadTimeout > 0 && c.ReadTimeout <= c.PingPeriod {
		return nil, fmt.Errorf("websocket dial: ReadTimeout %v must be longer than PingPeriod %v", c.ReadTimeout, c.PingPeriod)
	}
	if c.WriteTimeout == 0 {
		c.WriteTimeout = 10 * time.Second
	}
	if c.Proxy == nil {
		c.Proxy = http.ProxyFromEnvironment
	}
	switch {
	case c.HandshakeTimeout == 0:
		c.HandshakeTimeout = 45 * time.Second
	case c.HandshakeTimeout < 0:
		c.HandshakeTimeout = 0
	}
	target, err := wsURL(rawURL)
	if err != nil {
		return nil, err
	}

	conn, resp, err := dialSocket(ctx, target, dialOptions{
		header:       c.Header,
		tls:          c.TLSClientConfig,
		proxy:        c.Proxy,
		netDial:      c.NetDialContext,
		subprotocols: c.Subprotocols,
		timeout:      c.HandshakeTimeout,
	})
	if err != nil {
		if resp != nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
			return nil, &DialError{StatusCode: resp.StatusCode, Body: string(body), Err: err}
		}
		return nil, fmt.Errorf("websocket dial: %w", err)
	}
	if c.MaxMessageSize > 0 {
		conn.SetReadLimit(c.MaxMessageSize)
	}

	life, stop := context.WithCancel(ctx)
	w := &WSClient[I, O]{conn: conn, codec: codec, ctx: ctx, stop: stop, readTimeout: c.ReadTimeout, writeTimeout: c.WriteTimeout}
	conn.onPong(w.extendRead)
	context.AfterFunc(life, func() { conn.Close() })
	if c.PingPeriod > 0 {
		go w.ping(life, c.PingPeriod)
	}
	return w, nil
}

func wsURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("websocket dial: %w", err)
	}
	switch u.Scheme {
	case "ws", "wss":
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return "", fmt.Errorf("websocket dial: scheme %q, want ws, wss, http or https", u.Scheme)
	}
	return u.String(), nil
}

// Subprotocol is the one the server picked from DialConfig.Subprotocols, or "".
func (c *WSClient[I, O]) Subprotocol() string { return c.conn.Subprotocol() }

// Send writes one message. Messages from one goroutine arrive in the order
// it sent them.
//
// A codec error leaves the connection open. Any other error ends it.
func (c *WSClient[I, O]) Send(msg O) error {
	data, kind, err := c.codec.Encode(msg)
	if err != nil {
		return fmt.Errorf("websocket send: %w", err)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.writeTimeout > 0 {
		_ = c.conn.SetWriteDeadline(time.Now().Add(c.writeTimeout))
	}
	if err := c.conn.WriteMessage(kind, data); err != nil {
		err = c.why(err)
		c.stop()
		return err
	}
	return nil
}

// Receive waits for the server's next message.
//
// It returns io.EOF once the server closes the connection normally, and
// net.ErrClosed after Close. Any other close gives a *CloseError
// with the server's code and reason. Those errors are final. A codec error is
// not, and the next Receive reads the message after it.
//
// The client handles ping, pong and close frames inside Receive, so keep
// calling it even when no message is expected. A server built on this package
// also sends its own pings as JSON messages, and those come out of Receive.
func (c *WSClient[I, O]) Receive() (I, error) {
	var zero I
	if err := c.extendRead(); err != nil {
		return zero, c.why(err)
	}
	kind, data, err := c.conn.ReadMessage()
	if err != nil {
		err = c.why(err)
		c.stop()
		return zero, err
	}
	msg, err := c.codec.Decode(data, kind)
	if err != nil {
		return zero, fmt.Errorf("websocket receive: %w", err)
	}
	return msg, nil
}

// Close tells the server that this end is done, and closes the socket. It
// doesn't wait for the server's answer. Calls after the first do nothing.
func (c *WSClient[I, O]) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	_ = c.conn.WriteClose(CloseCodeNormal, "", time.Now().Add(time.Second))
	c.stop()
	return nil
}

// extendRead restarts the wait for the server. Each Receive calls it first, so
// a caller that is slow between two of them doesn't time out.
func (c *WSClient[I, O]) extendRead() error {
	if c.readTimeout == 0 {
		return nil
	}
	return c.conn.SetReadDeadline(time.Now().Add(c.readTimeout))
}

func (c *WSClient[I, O]) ping(life context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-life.Done():
			return
		case <-tick.C:
			// A dead connection shows up in Send and Receive.
			_ = c.conn.writePing(time.Now().Add(every))
		}
	}
}

// why turns a socket error into the reason the connection ended.
func (c *WSClient[I, O]) why(err error) error {
	var ce *CloseError
	switch {
	case c.closed.Load():
		return net.ErrClosed
	case c.ctx.Err() != nil:
		return context.Cause(c.ctx)
	case errors.As(err, &ce) && ce.Code == CloseCodeNormal:
		return io.EOF
	}
	return fmt.Errorf("websocket: %w", err)
}
