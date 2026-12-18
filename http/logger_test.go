package http

import (
	"bytes"
	"context"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// syncBuffer is a bytes.Buffer that handlers on server goroutines can write
// while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureStdLog sends the standard logger, and so slog.Default(), to a
// buffer for the rest of the test.
func captureStdLog(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev, flags := log.Writer(), log.Flags()
	log.SetOutput(buf)
	t.Cleanup(func() { log.SetOutput(prev); log.SetFlags(flags) })
	return buf
}

// openCloseWS opens one WebSocket connection to a room served with config,
// closes it from the client, and waits for the server to report the close.
func openCloseWS(t *testing.T, config *WSConnConfig) {
	t.Helper()
	obs := newRecordingObserver()
	r := newRoom()
	r.observer = obs
	server := httptest.NewServer(WSServe(r, config))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	<-r.joined
	conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	conn.Close()
	obs.waitClose(t)
	time.Sleep(20 * time.Millisecond) // OnClose logs after the observer hears
}

// openCloseSSE opens one SSE connection served with config, drops it from
// the client, and waits for the server to report the close.
func openCloseSSE(t *testing.T, config *SSEConnConfig) {
	t.Helper()
	obs := newRecordingObserver()
	config.Observer = obs
	handler := &typedSSEHandler[any]{codec: &JSONCodec{}}
	server := httptest.NewServer(SSEServe[any](handler, config))
	defer server.Close()
	resp := connectSSE(t, server.URL)
	resp.Body.Close()
	obs.waitClose(t)
	time.Sleep(20 * time.Millisecond)
}

// A server that sets no logger gets no per-connection lines on stderr
// (issue 93). trpc and grpcws reach these through WSServe too.
func TestConnLifecycleStaysOffTheStandardLogger(t *testing.T) {
	out := captureStdLog(t)
	openCloseWS(t, nil)
	openCloseSSE(t, DefaultSSEConnConfig())
	if s := out.String(); s != "" {
		t.Errorf("standard logger got:\n%s", s)
	}
}

func debugLogger(buf *syncBuffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func wantLines(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("log is missing %q:\n%s", w, got)
		}
	}
}

// A server that passes a logger gets the lifecycle lines there, at debug
// level, and none on the standard logger.
func TestConnLifecycleGoesToConfiguredLogger(t *testing.T) {
	std := captureStdLog(t)

	wsLog := &syncBuffer{}
	wsConfig := DefaultWSConnConfig()
	wsConfig.Logger = debugLogger(wsLog)
	openCloseWS(t, wsConfig)
	wantLines(t, wsLog.String(),
		`level=DEBUG msg="connection started" component=ws conn=BaseConn`,
		`level=DEBUG msg="connection closed" component=ws conn=BaseConn`)

	sseLog := &syncBuffer{}
	sseConfig := DefaultSSEConnConfig()
	sseConfig.Logger = debugLogger(sseLog)
	openCloseSSE(t, sseConfig)
	wantLines(t, sseLog.String(),
		`level=DEBUG msg="connection started" component=sse conn=TypedSSEConn`,
		`level=DEBUG msg="connection closed" component=sse conn=TypedSSEConn`)

	if s := std.String(); s != "" {
		t.Errorf("standard logger got:\n%s", s)
	}
}

// A connection's own Logger wins over WSConnConfig.Logger.
func TestConnLoggerOverridesConfig(t *testing.T) {
	own, fromConfig := &syncBuffer{}, &syncBuffer{}
	conn := &BaseConn[any, any]{Logger: debugLogger(own)}
	conn.defaultLogger(debugLogger(fromConfig))
	conn.Log().Debug("hello")
	if !strings.Contains(own.String(), "hello") || fromConfig.String() != "" {
		t.Errorf("own = %q, config = %q; want the line on the connection's own logger", own.String(), fromConfig.String())
	}
}

func TestGracefulShutdownLogsToConfiguredLogger(t *testing.T) {
	buf := &syncBuffer{}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- ListenAndServeGraceful(&http.Server{Handler: http.NotFoundHandler()},
			WithListener(lis), WithContext(ctx), WithLogger(debugLogger(buf)))
	}()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	wantLines(t, buf.String(),
		`level=INFO msg="context cancelled, shutting down" component=graceful`,
		`level=INFO msg="server shut down gracefully" component=graceful`)
}
