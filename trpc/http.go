package trpc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	gohttp "github.com/panyam/servicekit/http"
)

// WithMaxBodyBytes caps a POST body. A larger body fails with
// PAYLOAD_TOO_LARGE. The default is 1 MiB.
func WithMaxBodyBytes(n int64) Option {
	return func(r *Router) { r.maxBody = n }
}

const defaultMaxBody = 1 << 20

// Handler serves the router under prefix, such as "/trpc", on one route.
// A WebSocket upgrade request is served as wsLink's endpoint, so the client
// can use the same URL for both links.
// Mount it on the prefix and everything below it:
//
//	mux.Handle("/trpc/", r.Handler("/trpc"))
//
// A GET runs queries and a POST runs mutations. The procedure path follows
// the prefix, and ?batch=1 makes it a comma-separated batch. A request with
// trpc-accept: application/jsonl gets the JSON Lines stream that
// httpBatchStreamLink reads.
func (r *Router) Handler(prefix string) http.Handler {
	prefix = strings.TrimSuffix(prefix, "/")
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.serveHTTP(w, req, prefix)
	})
}

// httpCall is one procedure call in an HTTP request.
type httpCall struct {
	path  string
	proc  *procedure
	input json.RawMessage
	err   *Error // set before the call runs: lookup, method or input errors
}

func (r *Router) serveHTTP(w http.ResponseWriter, req *http.Request, prefix string) {
	if gohttp.IsWebSocketUpgrade(req) {
		r.serveWS(w, req)
		return
	}
	if req.Method == http.MethodHead {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Vary", "trpc-accept, accept")
	ctx := req.Context()
	q := req.URL.Query()
	batch := q.Get("batch") == "1"

	params, perr := parseConnectionParams(q)
	if perr != nil {
		r.writeRequestError(w, ctx, perr)
		return
	}
	ctx = withRequestInfo(ctx, req.Header, params)

	stream := acceptsJSONL(req.Header)
	if stream && !batch {
		r.writeRequestError(w, ctx, NewError(BadRequest, "Streaming requests must be batched (you can do a batch of 1)"))
		return
	}

	var typ ProcedureType
	switch req.Method {
	case http.MethodGet:
		typ = QueryType
	case http.MethodPost:
		typ = MutationType
		ct, _, _ := strings.Cut(req.Header.Get("Content-Type"), ";")
		if !strings.EqualFold(strings.TrimSpace(ct), "application/json") {
			msg := "Missing content-type header"
			if ct != "" {
				msg = "Unsupported content-type " + strconv.Quote(req.Header.Get("Content-Type"))
			}
			r.writeRequestError(w, ctx, NewError(UnsupportedMediaType, msg))
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		r.writeRequestError(w, ctx, Errorf(MethodNotSupported, "Unsupported %s-request", req.Method))
		return
	}

	calls, err := r.parseCalls(req, prefix, batch, typ)
	if err != nil {
		r.writeRequestError(w, ctx, err)
		return
	}

	if stream {
		r.streamCalls(w, ctx, calls)
		return
	}

	items := make([]json.RawMessage, len(calls))
	statuses := make([]int, len(calls))
	var wg sync.WaitGroup
	for i, c := range calls {
		wg.Go(func() {
			out, e := r.runHTTPCall(ctx, c)
			items[i], statuses[i] = r.envelope(out, e, c.path)
		})
	}
	wg.Wait()

	status := statuses[0]
	for _, s := range statuses[1:] {
		if s != status {
			status = http.StatusMultiStatus
			break
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if batch {
		b, _ := json.Marshal(items)
		w.Write(b)
	} else {
		w.Write(items[0])
	}
}

// parseCalls reads the procedure paths and their inputs. Problems with one
// call (an unknown path, the wrong method, a bad input) are kept on the call
// and answered in its slot. Problems with the whole request are returned.
func (r *Router) parseCalls(req *http.Request, prefix string, batch bool, typ ProcedureType) ([]*httpCall, *Error) {
	path := strings.TrimPrefix(strings.TrimPrefix(req.URL.Path, prefix), "/")
	paths := []string{path}
	if batch {
		paths = strings.Split(path, ",")
		if r.maxBatch > 0 && len(paths) > r.maxBatch {
			return nil, errBatchTooBig()
		}
	}

	var raw []byte
	if typ == QueryType {
		raw = []byte(req.URL.Query().Get("input"))
	} else {
		limit := r.maxBody
		if limit <= 0 {
			limit = defaultMaxBody
		}
		body, err := io.ReadAll(http.MaxBytesReader(nil, req.Body, limit))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				return nil, Errorf(PayloadTooLarge, "Request body exceeds %d bytes", limit)
			}
			return nil, Errorf(BadRequest, "reading body: %v", err)
		}
		raw = body
	}

	inputs := make([]json.RawMessage, len(paths))
	var inputErr *Error
	if len(raw) > 0 {
		if !batch {
			if !json.Valid(raw) {
				inputErr = NewError(BadRequest, "input is not valid JSON")
			} else {
				inputs[0] = raw
			}
		} else {
			var byIndex map[string]json.RawMessage
			if err := json.Unmarshal(raw, &byIndex); err != nil || byIndex == nil {
				inputErr = NewError(BadRequest, `"input" needs to be an object when doing a batch call`)
			}
			for i := range paths {
				inputs[i] = byIndex[strconv.Itoa(i)]
			}
		}
	}

	calls := make([]*httpCall, len(paths))
	types := map[ProcedureType]bool{}
	for i, p := range paths {
		c := &httpCall{path: p, input: inputs[i], err: inputErr}
		proc, e := r.lookup(p)
		if e != nil {
			c.err = e
		} else {
			c.proc = proc
			types[proc.typ] = true
			switch {
			case proc.typ == SubscriptionType:
				c.err = Errorf(MethodNotSupported, "Subscription %q is served over WebSocket only", p)
			case proc.typ != typ:
				c.err = Errorf(MethodNotSupported, "Unsupported %s-request to %s procedure at path %q", req.Method, proc.typ, p)
			}
		}
		calls[i] = c
	}
	if len(types) > 1 {
		return nil, NewError(BadRequest, "Cannot mix procedure types in call")
	}
	return calls, nil
}

func (r *Router) runHTTPCall(ctx context.Context, c *httpCall) (any, *Error) {
	if c.err != nil {
		return nil, r.fail(ctx, c.path, c.err)
	}
	out, err := r.invoke(ctx, c.proc, c.input)
	if err != nil {
		return nil, r.fail(ctx, c.path, err)
	}
	return out, nil
}

// envelope serializes {"result":{"data":out}} or {"error":shape} and
// returns it with the call's HTTP status.
func (r *Router) envelope(out any, e *Error, path string) (json.RawMessage, int) {
	if e == nil {
		data, err := r.transformer.Serialize(out)
		if err == nil {
			b, _ := json.Marshal(map[string]any{"result": map[string]json.RawMessage{"data": data}})
			return b, http.StatusOK
		}
		e = asError(err)
	}
	b, _ := json.Marshal(map[string]json.RawMessage{"error": r.errorBody(e, path)})
	return b, e.Code.HTTPStatus()
}

// writeRequestError answers a request that failed as a whole with a single
// error envelope, even for a batch, as @trpc/server does. httpBatchLink
// gives it to every call in the batch.
func (r *Router) writeRequestError(w http.ResponseWriter, ctx context.Context, err *Error) {
	e := r.fail(ctx, "", err)
	b, status := r.envelope(nil, e, "")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(b)
}

func errBatchTooBig() *Error {
	return NewError(BadRequest, "Batch call exceeds maximum size")
}

func acceptsJSONL(h http.Header) bool {
	if v := h.Get("trpc-accept"); v != "" {
		return v == "application/jsonl"
	}
	for _, part := range strings.Split(h.Get("Accept"), ",") {
		if strings.TrimSpace(part) == "application/jsonl" {
			return true
		}
	}
	return false
}

// parseConnectionParams reads ?connectionParams=, which must be a JSON
// object of strings, or null.
func parseConnectionParams(q map[string][]string) (map[string]string, *Error) {
	vals, ok := q["connectionParams"]
	if !ok || len(vals) == 0 {
		return nil, nil
	}
	return decodeConnectionParams(json.RawMessage(vals[0]))
}

func decodeConnectionParams(raw json.RawMessage) (map[string]string, *Error) {
	var anyVals map[string]any
	if err := json.Unmarshal(raw, &anyVals); err != nil {
		return nil, Errorf(ParseError, "Invalid connection params shape: %v", err)
	}
	if anyVals == nil {
		return nil, nil
	}
	out := make(map[string]string, len(anyVals))
	for k, v := range anyVals {
		s, ok := v.(string)
		if !ok {
			return nil, Errorf(ParseError, "Invalid connection params shape: %s is not a string", k)
		}
		out[k] = s
	}
	return out, nil
}
