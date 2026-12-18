package trpc

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
)

// streamCalls answers a batch in the JSON Lines form httpBatchStreamLink
// reads (see WIRE.md). The head line gives each call a promise chunk whose
// id is the call's index. Each call then resolves its chunk on its own line
// as soon as it finishes, so a fast query isn't held back by a slow one.
func (r *Router) streamCalls(w http.ResponseWriter, ctx context.Context, calls []*httpCall) {
	head := make(map[string]any, len(calls))
	for i := range calls {
		head[strconv.Itoa(i)] = []any{[]any{0}, []any{nil, 0, i}}
	}
	headLine, err := r.transformer.Serialize(head)
	if err != nil {
		r.writeRequestError(w, ctx, asError(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	writeLine := func(b []byte) {
		w.Write(b)
		w.Write([]byte("\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}
	writeLine(headLine)

	type done struct {
		i    int
		line json.RawMessage
	}
	results := make(chan done)
	for i, c := range calls {
		go func() {
			out, e := r.runHTTPCall(ctx, c)
			select {
			case results <- done{i, r.chunkLine(i, out, e, c.path)}:
			case <-ctx.Done():
			}
		}()
	}
	for range calls {
		select {
		case d := <-results:
			writeLine(d.line)
		case <-ctx.Done():
			return
		}
	}
}

// chunkLine resolves call i's chunk: [i, 0, [[{"result":{"data":out}}]]],
// or the same with {"error":shape}. The transformer serializes the whole
// line, so superjson paths start at the line's root.
func (r *Router) chunkLine(i int, out any, e *Error, path string) json.RawMessage {
	line := func(item map[string]any) (json.RawMessage, error) {
		return r.transformer.Serialize([]any{i, 0, []any{[]any{item}}})
	}
	if e == nil {
		b, err := line(map[string]any{"result": map[string]any{"data": out}})
		if err == nil {
			return b
		}
		e = asError(err)
	}
	b, err := line(map[string]any{"error": e.shape(path)})
	if err != nil {
		b, _ = json.Marshal([]any{i, 0, []any{[]any{map[string]any{"error": asError(err).shape(path)}}}})
	}
	return b
}
