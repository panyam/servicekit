package http

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	conc "github.com/panyam/gocurrent"
)

// WSConn represents a bidirectional WebSocket connection that can handle
// typed messages of type I. It extends BiDirStreamConn with WebSocket-specific
// functionality for reading messages and connection initialization.
//
// Implementations typically embed BaseConn[I, O] and override HandleMessage.
// The type parameter I represents the input message type received from clients.
type WSConn[I any] interface {
	BiDirStreamConn[I]

	// ReadMessage reads and decodes the next message from the WebSocket connection.
	// This is called in a loop by WSHandleConn to process incoming messages.
	// Returns the decoded message or an error (including io.EOF on close).
	ReadMessage(conn Socket) (I, error)

	// OnStart is called when the WebSocket connection is established.
	// Use this to initialize the connection (e.g., set up writers, start goroutines).
	// Return an error to reject and close the connection.
	OnStart(conn Socket) error
}

// WSHandler validates HTTP requests and creates WebSocket connections.
// It acts as a factory for WSConn instances, typically performing authentication
// and authorization before allowing the upgrade.
//
// Type parameters:
//   - I: The input message type that the connection will handle
//   - S: The specific WSConn implementation type (must implement WSConn[I])
type WSHandler[I any, S WSConn[I]] interface {
	// Validate checks if the HTTP request should be upgraded to a WebSocket.
	// Return (connection, true) to proceed with the upgrade.
	// Return (nil, false) to reject (the handler should write the error response).
	Validate(w http.ResponseWriter, r *http.Request) (S, bool)
}

// WSConnConfig combines BiDirStreamConfig with WebSocket-specific settings.
// It controls connection upgrade behavior and lifecycle timing.
type WSConnConfig struct {
	*BiDirStreamConfig
	// Upgrader handles the HTTP to WebSocket protocol upgrade.
	// Configure ReadBufferSize, WriteBufferSize, and CheckOrigin as needed.
	Upgrader Upgrader

	// Observer is given to every connection that embeds BaseConn and has no
	// Observer of its own. See ConnObserver.
	Observer ConnObserver

	// Logger receives connection logs: starts, closes and client-caused
	// failures at debug level, server-side failures at warn. It is given to
	// every connection that embeds BaseConn and has no Logger of its own.
	// Nil means slog.Default(), which drops the debug records unless the
	// program lowers its level.
	Logger *slog.Logger
}

// DefaultWSConnConfig returns a WSConnConfig with sensible defaults:
//   - ReadBufferSize: 1024 bytes
//   - WriteBufferSize: 1024 bytes
//   - CheckOrigin: allows all origins (configure for production!)
//   - PingPeriod: 30 seconds
//   - PongPeriod: 300 seconds (5 minutes)
func DefaultWSConnConfig() *WSConnConfig {
	return &WSConnConfig{
		Upgrader: Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin:     func(r *http.Request) bool { return true },
		},
		BiDirStreamConfig: DefaultBiDirStreamConfig(),
	}
}

// WSServe creates an http.HandlerFunc that upgrades HTTP requests to WebSocket
// connections and manages their lifecycle. This is the primary entry point for
// creating WebSocket endpoints.
//
// The handler validates incoming requests and creates connection instances.
// The config controls upgrade behavior and timing; if nil, DefaultWSConnConfig is used.
//
// Example:
//
//	router.HandleFunc("/ws", gohttp.WSServe(&MyHandler{}, nil))
//
// The lifecycle is:
//  1. handler.Validate() is called to check the request
//  2. If valid, the connection is upgraded to WebSocket
//  3. conn.OnStart() is called to initialize the connection
//  4. Messages are read and passed to conn.HandleMessage()
//  5. On close, conn.OnClose() is called for cleanup
func WSServe[I any, S WSConn[I]](handler WSHandler[I, S], config *WSConnConfig) http.HandlerFunc {
	if config == nil {
		config = DefaultWSConnConfig()
	}
	return func(rw http.ResponseWriter, req *http.Request) {
		ctx, isValid := handler.Validate(rw, req)
		if !isValid {
			return
		}

		// Standard upgrade to WS .....
		conn, err := config.Upgrader.Upgrade(rw, req, nil)
		if err != nil {
			http.Error(rw, "WS Upgrade failed", 400)
			orDefault(config.Logger).Debug("websocket upgrade failed", "component", "ws", "err", err)
			return
		}
		defer conn.Close()

		WSHandleConn(conn, ctx, config)
	}
}

// WSHandleConn manages the lifecycle of an established WebSocket connection.
// It handles:
//   - Periodic ping messages for connection health checks
//   - Timeout detection when no data is received within PongPeriod
//   - Message reading and dispatching to ctx.HandleMessage()
//   - Error handling via ctx.OnError()
//   - Clean shutdown via ctx.OnClose()
//
// This function is called automatically by WSServe, but can also be used directly
// with a Socket from Upgrader.Upgrade, or with your own implementation.
//
// The function blocks until the connection is closed or an unrecoverable error occurs.
func WSHandleConn[I any, S WSConn[I]](conn Socket, ctx S, config *WSConnConfig) {
	if config == nil {
		config = DefaultWSConnConfig()
	}
	// Before the Reader starts, since ReadMessage reports to the observer.
	if d, ok := any(ctx).(observerDefaulter); ok && config.Observer != nil {
		d.defaultObserver(config.Observer)
	}
	if d, ok := any(ctx).(loggerDefaulter); ok && config.Logger != nil {
		d.defaultLogger(config.Logger)
	}
	logger := orDefault(config.Logger).With("component", "ws")
	if l, ok := any(ctx).(interface{ Log() *slog.Logger }); ok {
		logger = l.Log()
	}
	reader := conc.NewReader(func() (I, error) {
		res, err := ctx.ReadMessage(conn)
		if closedWithCode(err) {
			return res, net.ErrClosed
		}
		return res, err
	})
	defer reader.Stop()

	lastReadAt := time.Now()
	pingTimer := time.NewTicker(config.PingPeriod)
	pongChecker := time.NewTicker(config.PongPeriod)
	defer pingTimer.Stop()
	defer pongChecker.Stop()

	defer ctx.OnClose()
	// Runs before OnClose. Whatever ended the loop sets reason; a server
	// close or write failure noted earlier outranks the default.
	reason := CloseClient
	defer func() { settleClose(ctx, reason) }()
	err := ctx.OnStart(conn)
	if err != nil {
		reason = CloseStartFailed
		return
	}

	conn.SetReadDeadline(time.Now().Add(config.PongPeriod))
	for {
		select {
		case <-pingTimer.C:
			ctx.SendPing()
			break
		case <-pongChecker.C:
			hb_delta := time.Now().Sub(lastReadAt).Seconds()
			if hb_delta > config.PongPeriod.Seconds() {
				// Lost connection with conn so can drop off?
				if ctx.OnTimeout() {
					reason = ClosePongTimeout
					logger.Debug("no data from client, closing", "since", time.Duration(hb_delta*float64(time.Second)))
					return
				}
			}
			break
		case err := <-reader.ClosedChan():
			// The Reader reports net.ErrClosed here and not on OutputChan.
			// That covers a clean close from the client (see the read
			// wrapper above) and a server-side conn.Close.
			logger.Debug("websocket reader stopped", "err", err)
			return
		case result := <-reader.OutputChan():
			conn.SetReadDeadline(time.Now().Add(config.PongPeriod))
			lastReadAt = time.Now()
			if result.Error != nil {
				if result.Error != io.EOF {
					// A closed socket has nothing more to read, so OnError
					// can't keep it alive.
					var ce *CloseError
					if errors.As(result.Error, &ce) {
						logger.Debug("websocket closed by client", "err", ce)
						return
					}
					if ctx.OnError(result.Error) != nil {
						reason = CloseReadError
						logger.Debug("closing after read error", "err", result.Error)
						return
					}
				}
			} else {
				// we have an actual message being sent on this channel - typically
				// dont need to do anything as we are using these for outbound connections
				// only to write to a listening agent FE so can just log and drop any
				// thing sent by agent FE here - this can change later
				ctx.HandleMessage(result.Value)
			}
			break
		}
	}
}

// closedWithCode reports whether the peer sent a close code other than going
// away (1001). Those closes end the read loop as net.ErrClosed.
func closedWithCode(err error) bool {
	var ce *CloseError
	return errors.As(err, &ce) &&
		ce.Code != CloseCodeGoingAway && ce.Code != CloseCodeNoStatus && ce.Code != CloseCodeAbnormal
}

// JSONConn is an alias for BaseConn with untyped JSON messages.
// This provides a simple way to handle dynamic JSON messages.
//
// For typed messages, use BaseConn[YourInputType, YourOutputType] directly
// with an appropriate codec.
type JSONConn = BaseConn[any, any]

// NewJSONConn creates a new JSONConn with the default JSON codec.
func NewJSONConn() *JSONConn {
	return &JSONConn{
		Codec:   &JSONCodec{},
		NameStr: "JSONConn",
	}
}

// JSONHandler is a simple handler that creates JSONConn instances.
// All connections are accepted (no validation).
type JSONHandler struct{}

// Validate implements WSHandler. Accepts all connections.
func (j *JSONHandler) Validate(w http.ResponseWriter, r *http.Request) (*JSONConn, bool) {
	return NewJSONConn(), true
}
