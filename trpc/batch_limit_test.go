package trpc

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
)

func countingRouter(runs *atomic.Int32, opts ...Option) *Router {
	r := NewRouter(opts...)
	Query(r, "n", func(context.Context, struct{}) (int, error) {
		return int(runs.Add(1)), nil
	})
	return r
}

const overCap = `{"error":{"message":"Batch call exceeds maximum size","code":-32600,"data":{"code":"BAD_REQUEST","httpStatus":400}}}`

func TestHTTPMaxBatchSize(t *testing.T) {
	var runs atomic.Int32
	h := countingRouter(&runs, WithMaxBatchSize(2)).Handler("/trpc")

	if status, body := do(t, h, "GET", "/trpc/n,n?batch=1", "", nil); status != 200 {
		t.Fatalf("batch at the cap: %d %s", status, body)
	}
	runs.Store(0)
	for _, hdr := range []map[string]string{nil, {"trpc-accept": "application/jsonl"}} {
		status, body := do(t, h, "GET", "/trpc/n,n,n?batch=1", "", hdr)
		if status != 400 {
			t.Fatalf("batch over the cap (headers %v): %d %s", hdr, status, body)
		}
		sameJSON(t, []byte(body), overCap)
	}
	if n := runs.Load(); n != 0 {
		t.Fatalf("%d calls ran from batches over the cap", n)
	}
}

func TestWSMaxBatchSize(t *testing.T) {
	var runs atomic.Int32
	c := dialWS(t, wsServer(t, countingRouter(&runs, WithMaxBatchSize(2))).URL, "", nil)

	c.send(`[{"id":1,"method":"query","params":{"path":"n"}},{"id":"x","method":"query","params":{"path":"n"}},{"id":9,"method":"subscription.stop"}]`)
	byID := map[string]string{}
	for range 2 {
		msg := c.next()
		var env struct {
			ID json.RawMessage `json:"id"`
		}
		json.Unmarshal([]byte(msg), &env)
		byID[string(env.ID)] = msg
	}
	for _, id := range []string{`1`, `"x"`} {
		sameJSON(t, []byte(byID[id]), `{"id":`+id+`,`+strings.TrimPrefix(overCap, "{"))
	}

	c.send(`[{"id":1,"method":"subscription.stop"},{"id":2,"method":"subscription.stop"},{"id":3,"method":"subscription.stop"}]`)
	c.expect(`{"id":null,` + strings.TrimPrefix(overCap, "{"))

	c.send(`{"id":5,"method":"query","params":{"path":"n"}}`)
	c.expect(`{"id":5,"result":{"type":"data","data":1}}`)
	if n := runs.Load(); n != 1 {
		t.Fatalf("%d calls ran, want only the single request's", n)
	}
}
