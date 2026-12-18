package trpc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	gohttp "github.com/panyam/servicekit/http"
)

// ProcedureType is the kind of a procedure: query, mutation or subscription.
// Over HTTP it decides the method (GET for queries, POST for mutations).
// Over WebSocket it is the message's method.
type ProcedureType string

// The three procedure types, spelled as tRPC spells them on the wire.
const (
	QueryType        ProcedureType = "query"
	MutationType     ProcedureType = "mutation"
	SubscriptionType ProcedureType = "subscription"
)

// Router holds the procedures one tRPC endpoint serves. Register them with
// Query, Mutation and Subscription before serving.
type Router struct {
	procs       map[string]*procedure
	transformer Transformer
	onError     func(ctx context.Context, path string, err error)
	maxBody     int64
	maxBatch    int

	wsConfig *gohttp.WSConnConfig
	wsOnce   sync.Once
	wsServe  http.HandlerFunc

	connsMu sync.Mutex
	conns   map[*wsConn]struct{}
}

type procedure struct {
	typ  ProcedureType
	call func(ctx context.Context, input json.RawMessage) (any, error)
	// subscribe decodes a subscription's input and returns the function
	// that runs it, so a bad input fails before "started" is sent.
	subscribe func(ctx context.Context, input json.RawMessage, lastEventID string, em emitter) (func() error, error)
}

// Option configures a Router.
type Option func(*Router)

// WithTransformer sets the transformer, which must match the client's.
// The default is JSON.
func WithTransformer(t Transformer) Option {
	return func(r *Router) { r.transformer = t }
}

// WithOnError sets a hook that sees every error the router sends to a
// client, before it is shaped. path is empty for an error outside any
// procedure, such as a malformed batch. Use it to log the cause of an
// internal error, which the client only sees as "Internal server error".
func WithOnError(fn func(ctx context.Context, path string, err error)) Option {
	return func(r *Router) { r.onError = fn }
}

// WithMaxBatchSize caps the calls in one batch, as @trpc/server's
// maxBatchSize does. An HTTP batch with more paths fails as a whole with
// BAD_REQUEST, and none of its calls run. A WebSocket frame holding a
// larger array runs none of its requests either: each one with a number or
// string id gets the error under that id, and a frame with no such id gets
// a single error with a null id. A request sent on its own is never
// limited. n <= 0, the default, means no limit.
func WithMaxBatchSize(n int) Option {
	return func(r *Router) { r.maxBatch = n }
}

// NewRouter returns an empty Router.
func NewRouter(opts ...Option) *Router {
	r := &Router{procs: map[string]*procedure{}, transformer: JSON}
	for _, o := range opts {
		o(r)
	}
	return r
}

// Query registers a query at path, such as "get-session" or "post.byId".
// The input is decoded from JSON into I, and the output encoded from O.
// It panics if path is already registered.
func Query[I, O any](r *Router, path string, fn func(ctx context.Context, in I) (O, error)) {
	r.add(path, QueryType, unary(fn))
}

// Mutation registers a mutation at path. It is Query for calls that change
// state, which the client sends with POST. It panics if path is already
// registered.
func Mutation[I, O any](r *Router, path string, fn func(ctx context.Context, in I) (O, error)) {
	r.add(path, MutationType, unary(fn))
}

func unary[I, O any](fn func(ctx context.Context, in I) (O, error)) func(context.Context, json.RawMessage) (any, error) {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		in, err := decodeInput[I](raw)
		if err != nil {
			return nil, err
		}
		return fn(ctx, in)
	}
}

func (r *Router) add(path string, typ ProcedureType, call func(context.Context, json.RawMessage) (any, error)) {
	if _, dup := r.procs[path]; dup {
		panic(fmt.Sprintf("trpc: procedure %q registered twice", path))
	}
	r.procs[path] = &procedure{typ: typ, call: call}
}

// decodeInput decodes plain JSON into I. No input leaves I at its zero
// value, as an undefined input does in tRPC.
func decodeInput[I any](raw json.RawMessage) (I, error) {
	var in I
	if len(raw) == 0 {
		return in, nil
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return in, Errorf(BadRequest, "invalid input: %v", err)
	}
	return in, nil
}

// lookup finds the procedure at path.
func (r *Router) lookup(path string) (*procedure, *Error) {
	p, ok := r.procs[path]
	if !ok {
		return nil, Errorf(NotFound, "No procedure found on path %q", path)
	}
	return p, nil
}

// invoke runs a query or mutation with a raw input as the client sent it,
// before the transformer. A panic in the procedure becomes an internal
// error.
func (r *Router) invoke(ctx context.Context, p *procedure, raw json.RawMessage) (out any, err error) {
	input, err := r.transformer.Deserialize(raw)
	if err != nil {
		return nil, asBadRequest(err)
	}
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("trpc: procedure panicked: %v", rec)
		}
	}()
	return p.call(ctx, input)
}

// asBadRequest keeps a transformer's *Error and makes anything else a
// BAD_REQUEST, since the input is at fault.
func asBadRequest(err error) *Error {
	if te, ok := err.(*Error); ok {
		return te
	}
	return &Error{Code: BadRequest, Message: err.Error(), Cause: err}
}

// fail reports err to the OnError hook and returns its tRPC form.
func (r *Router) fail(ctx context.Context, path string, err error) *Error {
	if r.onError != nil {
		r.onError(ctx, path, err)
	}
	return asError(err)
}

// errorBody serializes the error shape for path through the transformer.
func (r *Router) errorBody(e *Error, path string) json.RawMessage {
	b, err := r.transformer.Serialize(e.shape(path))
	if err != nil {
		b, _ = json.Marshal(asError(err).shape(path))
	}
	return b
}
