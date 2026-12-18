package trpc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	gohttp "github.com/panyam/servicekit/http"
)

// WithWSConfig sets the WebSocket settings: the upgrader (check its
// CheckOrigin), the ping period and the pong timeout. The default is
// gohttp.DefaultWSConnConfig. The server pings with tRPC's text "PING",
// which wsLink answers with "PONG".
func WithWSConfig(c *gohttp.WSConnConfig) Option {
	return func(r *Router) { r.wsConfig = c }
}

func (r *Router) serveWS(w http.ResponseWriter, req *http.Request) {
	r.wsOnce.Do(func() {
		cfg := r.wsConfig
		if cfg == nil {
			cfg = gohttp.DefaultWSConnConfig()
		}
		r.wsServe = gohttp.WSServe[wsIn, *wsConn](wsHandler{r}, cfg)
	})
	r.wsServe(w, req)
}

type wsHandler struct{ r *Router }

func (h wsHandler) Validate(_ http.ResponseWriter, req *http.Request) (*wsConn, bool) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(req.Context()))
	c := &wsConn{
		r:           h.r,
		ctx:         withRequestInfo(ctx, req.Header, nil),
		cancel:      cancel,
		header:      req.Header,
		awaitParams: req.URL.Query().Get("connectionParams") == "1",
		subs:        map[string]context.CancelFunc{},
	}
	c.Codec = wsCodec{}
	c.NameStr = "trpc"
	return c, true
}

// wsIn is one frame from the client: tRPC's text PING or PONG, or JSON.
type wsIn struct {
	ping, pong bool
	raw        []byte
}

// wsFrame is one text frame to the client.
type wsFrame []byte

type wsCodec struct{}

func (wsCodec) Decode(data []byte, _ gohttp.MessageType) (wsIn, error) {
	switch string(data) {
	case "PING":
		return wsIn{ping: true}, nil
	case "PONG":
		return wsIn{pong: true}, nil
	}
	return wsIn{raw: bytes.Clone(data)}, nil
}

func (wsCodec) Encode(f wsFrame) ([]byte, gohttp.MessageType, error) {
	return f, gohttp.TextMessage, nil
}

// wsConn is one wsLink connection. Each query and mutation runs on its own
// goroutine, and so does each subscription until it ends. They all write
// through BaseConn's Writer.
type wsConn struct {
	gohttp.BaseConn[wsIn, wsFrame]
	r      *Router
	ctx    context.Context // carries headers and, once sent, connectionParams
	cancel context.CancelFunc
	header http.Header

	// awaitParams is set while the first message must be connectionParams.
	// Only the read loop touches it, and paramsErr.
	awaitParams bool
	paramsErr   *Error

	mu   sync.Mutex
	subs map[string]context.CancelFunc // by the id's JSON text
}

func (c *wsConn) String() string { return "trpc.wsConn " + c.ConnID() }

// SendPing pings with tRPC's text frame instead of servicekit's JSON ping,
// which wsLink can't decode. The client's PONG counts as a read, which keeps
// the connection past the pong timeout.
func (c *wsConn) SendPing() error {
	c.SendOutput(wsFrame("PING"))
	return nil
}

// OnStart registers the connection for NotifyReconnect.
func (c *wsConn) OnStart(conn *websocket.Conn) error {
	if err := c.BaseConn.OnStart(conn); err != nil {
		return err
	}
	c.r.connsMu.Lock()
	if c.r.conns == nil {
		c.r.conns = map[*wsConn]struct{}{}
	}
	c.r.conns[c] = struct{}{}
	c.r.connsMu.Unlock()
	return nil
}

// OnClose cancels every running call and subscription.
func (c *wsConn) OnClose() {
	c.r.connsMu.Lock()
	delete(c.r.conns, c)
	c.r.connsMu.Unlock()
	c.cancel()
	c.BaseConn.OnClose()
}

// reconnectWait caps how long NotifyReconnect waits for each connection's
// writer, so a client that stopped reading can't hold up a shutdown.
const reconnectWait = time.Second

// NotifyReconnect tells every open wsLink connection to reconnect, as
// @trpc/server's broadcastReconnectNotification does. The client opens a
// new connection and resubscribes, with lastEventId for tracked
// subscriptions. It doesn't close anything, so a client that ignores the
// message keeps its connection. For a shutdown, use Drain, which sends this
// and then closes the connections that stay.
//
// It returns once every connection has taken the message or a second has
// passed.
func (r *Router) NotifyReconnect() {
	r.connsMu.Lock()
	conns := make([]*wsConn, 0, len(r.conns))
	for c := range r.conns {
		conns = append(conns, c)
	}
	r.connsMu.Unlock()

	msg := wsFrame(`{"id":null,"method":"reconnect"}`)
	var wg sync.WaitGroup
	for _, c := range conns {
		wg.Go(func() {
			done := make(chan struct{})
			go func() {
				c.Writer.Send(gohttp.OutgoingMessage[wsFrame]{Data: &msg})
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(reconnectWait):
			}
		})
	}
	wg.Wait()
}

// wsRequest is one message from the client (rpc/parseTRPCMessage.ts).
type wsRequest struct {
	ID      json.RawMessage `json:"id"`
	JSONRPC string          `json:"jsonrpc,omitempty"`
	Method  string          `json:"method"`
	Params  *struct {
		Path        string          `json:"path"`
		Input       json.RawMessage `json:"input"`
		LastEventID *string         `json:"lastEventId"`
	} `json:"params"`
	Data json.RawMessage `json:"data"` // connectionParams only
}

func (c *wsConn) HandleMessage(in wsIn) error {
	switch {
	case in.ping:
		c.SendOutput(wsFrame("PONG"))
		return nil
	case in.pong:
		return nil
	}
	if c.awaitParams {
		c.awaitParams = false
		c.setConnectionParams(in.raw)
		return nil
	}

	var msgs []wsRequest
	trimmed := bytes.TrimSpace(in.raw)
	var err error
	if len(trimmed) > 0 && trimmed[0] == '[' {
		err = json.Unmarshal(trimmed, &msgs)
		if err == nil && c.r.maxBatch > 0 && len(msgs) > c.r.maxBatch {
			c.rejectBatch(msgs)
			return nil
		}
	} else {
		var one wsRequest
		err = json.Unmarshal(trimmed, &one)
		msgs = []wsRequest{one}
	}
	if err != nil {
		c.respondError(nil, "", "", Errorf(ParseError, "malformed message: %v", err))
		return nil
	}
	for _, m := range msgs {
		c.handleRequest(m)
	}
	return nil
}

// rejectBatch answers an array frame over the batch cap without running any
// of it. Each request with a usable id gets the error, so no client call
// waits forever, as in @trpc/server's ws adapter.
func (c *wsConn) rejectBatch(msgs []wsRequest) {
	answered := false
	for _, m := range msgs {
		if m.Method != "subscription.stop" && validID(m.ID) {
			c.respondError(m.ID, m.JSONRPC, "", errBatchTooBig())
			answered = true
		}
	}
	if !answered {
		c.respondError(nil, "", "", errBatchTooBig())
	}
}

func (c *wsConn) setConnectionParams(raw []byte) {
	var m wsRequest
	if err := json.Unmarshal(raw, &m); err != nil || m.Method != "connectionParams" {
		c.paramsErr = NewError(ParseError, "Malformed TRPCConnectionParamsMessage")
		return
	}
	params, perr := decodeConnectionParams(m.Data)
	if perr != nil {
		c.paramsErr = perr
		return
	}
	c.ctx = withRequestInfo(c.ctx, c.header, params)
}

func validID(id json.RawMessage) bool {
	if len(id) == 0 {
		return false
	}
	switch id[0] {
	case '"':
		var s string
		return json.Unmarshal(id, &s) == nil
	case 'n', 't', 'f', '{', '[':
		return false
	}
	var n float64
	return json.Unmarshal(id, &n) == nil
}

func (c *wsConn) handleRequest(m wsRequest) {
	ctx := c.ctx
	if !validID(m.ID) {
		c.respondError(nil, m.JSONRPC, "", NewError(ParseError, "`id` is required"))
		return
	}
	if m.Method == "subscription.stop" {
		c.mu.Lock()
		stop := c.subs[string(m.ID)]
		c.mu.Unlock()
		if stop != nil {
			stop()
		}
		return
	}
	typ := ProcedureType(m.Method)
	if (typ != QueryType && typ != MutationType && typ != SubscriptionType) || m.Params == nil {
		c.respondError(nil, m.JSONRPC, "", NewError(ParseError, "Invalid procedure type or params"))
		return
	}
	path := m.Params.Path
	if c.paramsErr != nil {
		c.respondError(m.ID, m.JSONRPC, path, c.paramsErr)
		return
	}
	p, perr := c.r.lookup(path)
	if perr == nil && p.typ != typ {
		perr = Errorf(NotFound, "No %q-procedure on path %q", typ, path)
	}
	if perr != nil {
		c.respondError(m.ID, m.JSONRPC, path, perr)
		return
	}

	if typ != SubscriptionType {
		go func() {
			out, err := c.r.invoke(ctx, p, m.Params.Input)
			if err != nil {
				c.respondError(m.ID, m.JSONRPC, path, err)
				return
			}
			c.respondData(m.ID, m.JSONRPC, path, "", out)
		}()
		return
	}

	key := string(m.ID)
	c.mu.Lock()
	if _, dup := c.subs[key]; dup {
		c.mu.Unlock()
		c.respondError(m.ID, m.JSONRPC, path, Errorf(BadRequest, "Duplicate id %s", m.ID))
		return
	}
	subCtx, stop := context.WithCancel(ctx)
	c.subs[key] = stop
	c.mu.Unlock()

	lastEventID := ""
	if m.Params.LastEventID != nil {
		lastEventID = *m.Params.LastEventID
	}
	go c.runSubscription(subCtx, stop, m, p, lastEventID)
}

// runSubscription sends "started", runs the subscription, then sends
// "stopped". A subscription that fails after "started" gets its error and
// then "stopped", and one that fails before gets only the error, as from
// @trpc/server (adapters/ws.ts). Its id is freed before the last message,
// so the client can reuse it.
func (c *wsConn) runSubscription(ctx context.Context, stop context.CancelFunc, m wsRequest, p *procedure, lastEventID string) {
	path := m.Params.Path
	defer stop()
	release := func() {
		c.mu.Lock()
		delete(c.subs, string(m.ID))
		c.mu.Unlock()
	}

	em := &wsEmitter{c: c, ctx: ctx, id: m.ID, jsonrpc: m.JSONRPC, path: path}
	started := false
	err := func() (err error) {
		input, err := c.r.transformer.Deserialize(m.Params.Input)
		if err != nil {
			return asBadRequest(err)
		}
		run, err := p.subscribe(ctx, input, lastEventID, em)
		if err != nil {
			return err
		}
		c.respond(m.ID, m.JSONRPC, map[string]any{"result": map[string]string{"type": "started"}})
		started = true
		defer func() {
			if rec := recover(); rec != nil {
				err = fmt.Errorf("trpc: subscription panicked: %v", rec)
			}
		}()
		return run()
	}()
	release()
	if c.ctx.Err() != nil {
		return // the connection is gone
	}
	if err != nil && ctx.Err() == nil {
		c.respondError(m.ID, m.JSONRPC, path, err)
		if !started {
			return
		}
	}
	c.respond(m.ID, m.JSONRPC, map[string]any{"result": map[string]string{"type": "stopped"}})
}

type wsEmitter struct {
	c       *wsConn
	ctx     context.Context
	id      json.RawMessage
	jsonrpc string
	path    string
}

func (e *wsEmitter) emit(id string, data any) error {
	if e.ctx.Err() != nil {
		return ErrStopped
	}
	if id != "" {
		data = map[string]any{"id": id, "data": data}
	}
	if !e.c.respondData(e.id, e.jsonrpc, e.path, id, data) {
		return ErrStopped
	}
	return nil
}

// respondData sends {"id","result":{"type":"data","data"}} with an event id
// when tracked. It reports false when the frame could not be queued.
func (c *wsConn) respondData(id json.RawMessage, jsonrpc, path, eventID string, out any) bool {
	data, err := c.r.transformer.Serialize(out)
	if err != nil {
		c.respondError(id, jsonrpc, path, err)
		return true
	}
	result := map[string]any{"type": "data", "data": data}
	if eventID != "" {
		result["id"] = eventID
	}
	return c.respond(id, jsonrpc, map[string]any{"result": result})
}

func (c *wsConn) respondError(id json.RawMessage, jsonrpc, path string, err error) {
	e := c.r.fail(c.ctx, path, err)
	c.respond(id, jsonrpc, map[string]any{"error": c.r.errorBody(e, path)})
}

// respond queues one message. A nil id is sent as null.
func (c *wsConn) respond(id json.RawMessage, jsonrpc string, body map[string]any) bool {
	if id == nil {
		id = json.RawMessage("null")
	}
	body["id"] = id
	if jsonrpc != "" {
		body["jsonrpc"] = jsonrpc
	}
	b, err := json.Marshal(body)
	if err != nil {
		return false
	}
	if c.Writer == nil {
		return false
	}
	return c.Writer.Send(gohttp.OutgoingMessage[wsFrame]{Data: (*wsFrame)(&b)})
}
