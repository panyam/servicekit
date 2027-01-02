package http

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/gorilla/websocket"
)

// gorilla/websocket implements the sockets. This file is the only non-test
// code in the module's public packages that imports it, and no exported
// signature or error mentions it.

// Socket is one established WebSocket connection. WSServe gives it to OnStart
// and ReadMessage, and Upgrader.Upgrade returns one.
//
// One goroutine at a time may read, and one at a time may call WriteMessage.
// WriteClose and Close may run beside either. In a connection that embeds
// BaseConn, the Writer does the writing, so send through SendOutput and not
// through the Socket.
type Socket interface {
	// ReadMessage returns the next text or binary message. Once the peer
	// closes, it returns a *CloseError. A read error is final.
	ReadMessage() (MessageType, []byte, error)

	// WriteMessage sends one message. After a close frame has gone out, it
	// returns ErrCloseSent.
	WriteMessage(kind MessageType, data []byte) error

	// WriteClose sends a close frame, and leaves the connection open for the
	// peer's answer. CloseCodeNoStatus sends a frame with no code.
	WriteClose(code int, reason string, deadline time.Time) error

	// SetReadDeadline and SetWriteDeadline bound reads and writes. A zero
	// time means no limit.
	SetReadDeadline(t time.Time) error
	SetWriteDeadline(t time.Time) error

	// SetReadLimit caps the size of a message, in bytes. A larger one fails
	// the read with ErrReadLimit.
	SetReadLimit(limit int64)

	// Subprotocol is the one the handshake agreed on, or "".
	Subprotocol() string

	// RemoteAddr is the peer's network address.
	RemoteAddr() net.Addr

	// Close drops the connection without a close frame.
	Close() error
}

// WebSocket close codes, from RFC 6455 and the IANA registry. BaseConn's
// CloseAfterSend takes one, and CloseError has one.
const (
	CloseCodeNormal          = 1000
	CloseCodeGoingAway       = 1001
	CloseCodeProtocolError   = 1002
	CloseCodeUnsupportedData = 1003
	CloseCodeNoStatus        = 1005 // the peer's close frame had no code
	CloseCodeAbnormal        = 1006 // the connection dropped with no close frame
	CloseCodeInvalidPayload  = 1007
	CloseCodePolicyViolation = 1008
	CloseCodeMessageTooBig   = 1009
	CloseCodeInternalError   = 1011
	CloseCodeServiceRestart  = 1012
	CloseCodeTryAgainLater   = 1013
)

// CloseError says how the peer ended the connection.
type CloseError struct {
	// Code is the peer's close code, or CloseCodeAbnormal when the
	// connection dropped with no close frame.
	Code int
	// Reason is the peer's text, often empty.
	Reason string
}

func (e *CloseError) Error() string {
	if e.Reason == "" {
		return fmt.Sprintf("websocket: close %d", e.Code)
	}
	return fmt.Sprintf("websocket: close %d: %s", e.Code, e.Reason)
}

var (
	// ErrCloseSent is a write after this end sent its close frame. Answering
	// the peer's close counts.
	ErrCloseSent = errors.New("websocket: close sent")

	// ErrReadLimit is a message larger than the read limit.
	ErrReadLimit = errors.New("websocket: read limit exceeded")
)

// IsWebSocketUpgrade reports whether r asks for a WebSocket.
func IsWebSocketUpgrade(r *http.Request) bool { return websocket.IsWebSocketUpgrade(r) }

// Upgrader turns an HTTP request into a WebSocket. The zero value works, and
// refuses requests from other origins.
type Upgrader struct {
	// HandshakeTimeout bounds the handshake. Zero means no limit.
	HandshakeTimeout time.Duration

	// ReadBufferSize and WriteBufferSize are I/O buffer sizes in bytes. They
	// don't limit message sizes. Zero uses the HTTP server's buffers.
	ReadBufferSize, WriteBufferSize int

	// Subprotocols are the ones the server speaks. The handshake picks the
	// client's first choice among them. See Socket.Subprotocol.
	Subprotocols []string

	// Error writes the response to a failed handshake. Nil means http.Error.
	Error func(w http.ResponseWriter, r *http.Request, status int, reason error)

	// CheckOrigin decides whether to accept the request's Origin. Nil refuses
	// an Origin whose host differs from the request's Host header.
	CheckOrigin func(r *http.Request) bool

	// EnableCompression offers per-message compression (RFC 7692).
	EnableCompression bool
}

// Upgrade does the handshake. header is added to the response, and may be nil.
// On an error, Upgrade has already answered the request.
func (u *Upgrader) Upgrade(w http.ResponseWriter, r *http.Request, header http.Header) (Socket, error) {
	up := websocket.Upgrader{
		HandshakeTimeout:  u.HandshakeTimeout,
		ReadBufferSize:    u.ReadBufferSize,
		WriteBufferSize:   u.WriteBufferSize,
		Subprotocols:      u.Subprotocols,
		CheckOrigin:       u.CheckOrigin,
		EnableCompression: u.EnableCompression,
	}
	if u.Error != nil {
		up.Error = func(w http.ResponseWriter, r *http.Request, status int, reason error) {
			u.Error(w, r, status, socketError(reason))
		}
	}
	conn, err := up.Upgrade(w, r, header)
	if err != nil {
		return nil, socketError(err)
	}
	return &socket{conn}, nil
}

// socket is the gorilla implementation of Socket.
type socket struct{ conn *websocket.Conn }

func (s *socket) ReadMessage() (MessageType, []byte, error) {
	kind, data, err := s.conn.ReadMessage()
	return MessageType(kind), data, socketError(err)
}

func (s *socket) WriteMessage(kind MessageType, data []byte) error {
	return socketError(s.conn.WriteMessage(int(kind), data))
}

func (s *socket) WriteClose(code int, reason string, deadline time.Time) error {
	return socketError(s.conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(code, reason), deadline))
}

func (s *socket) SetReadDeadline(t time.Time) error  { return s.conn.SetReadDeadline(t) }
func (s *socket) SetWriteDeadline(t time.Time) error { return s.conn.SetWriteDeadline(t) }
func (s *socket) SetReadLimit(limit int64)           { s.conn.SetReadLimit(limit) }
func (s *socket) Subprotocol() string                { return s.conn.Subprotocol() }
func (s *socket) RemoteAddr() net.Addr               { return s.conn.RemoteAddr() }
func (s *socket) Close() error                       { return s.conn.Close() }

// writePing and onPong are for WSClient, which pings with control frames.
// writePing may run beside WriteMessage.
func (s *socket) writePing(deadline time.Time) error {
	return socketError(s.conn.WriteControl(websocket.PingMessage, nil, deadline))
}

func (s *socket) onPong(f func() error) {
	s.conn.SetPongHandler(func(string) error { return f() })
}

// socketError replaces gorilla's errors with this package's. Network errors,
// timeouts included, pass through.
func socketError(err error) error {
	var ce *websocket.CloseError
	var he websocket.HandshakeError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce):
		return &CloseError{Code: ce.Code, Reason: ce.Text}
	case errors.Is(err, websocket.ErrCloseSent):
		return ErrCloseSent
	case errors.Is(err, websocket.ErrReadLimit):
		return ErrReadLimit
	case errors.Is(err, websocket.ErrBadHandshake), errors.As(err, &he):
		return errors.New(err.Error())
	}
	return err
}

// dialOptions are the handshake fields of DialConfig.
type dialOptions struct {
	header       http.Header
	tls          *tls.Config
	proxy        func(*http.Request) (*url.URL, error)
	netDial      func(ctx context.Context, network, addr string) (net.Conn, error)
	subprotocols []string
	timeout      time.Duration
}

// dialSocket connects to a ws or wss URL. The response is non-nil when the
// server answered without upgrading.
func dialSocket(ctx context.Context, target string, o dialOptions) (*socket, *http.Response, error) {
	d := websocket.Dialer{
		TLSClientConfig:  o.tls,
		Proxy:            o.proxy,
		NetDialContext:   o.netDial,
		Subprotocols:     o.subprotocols,
		HandshakeTimeout: o.timeout,
	}
	conn, resp, err := d.DialContext(ctx, target, o.header)
	if err != nil {
		return nil, resp, socketError(err)
	}
	return &socket{conn}, resp, nil
}
