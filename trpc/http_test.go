package trpc

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type getIn struct {
	ID string `json:"id"`
}

type item struct {
	ID string `json:"id"`
}

func testRouter(opts ...Option) *Router {
	r := NewRouter(opts...)
	Query(r, "get", func(_ context.Context, in getIn) (item, error) {
		if in.ID == "missing" {
			return item{}, NewError(NotFound, "no item").WithData(map[string]any{"itemId": in.ID})
		}
		return item{ID: in.ID}, nil
	})
	Query(r, "slow", func(ctx context.Context, in getIn) (item, error) {
		select {
		case <-time.After(200 * time.Millisecond):
		case <-ctx.Done():
		}
		return item{ID: "slow"}, nil
	})
	Query(r, "whoami", func(ctx context.Context, _ struct{}) (map[string]any, error) {
		return map[string]any{"auth": Headers(ctx).Get("Authorization"), "params": ConnectionParams(ctx)}, nil
	})
	Query(r, "now", func(context.Context, struct{}) (map[string]time.Time, error) {
		return map[string]time.Time{"at": at}, nil
	})
	Mutation(r, "create", func(_ context.Context, in getIn) (item, error) { return item{ID: "new-" + in.ID}, nil })
	return r
}

func do(t *testing.T, h http.Handler, method, target, body string, hdr map[string]string) (int, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rd)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func q(s string) string { return url.QueryEscape(s) }

var jsonCT = map[string]string{"Content-Type": "application/json"}

func TestHTTPSingleCalls(t *testing.T) {
	h := testRouter().Handler("/trpc")
	cases := []struct {
		name, method, target, body string
		hdr                        map[string]string
		status                     int
		want                       string
	}{
		{"query", "GET", "/trpc/get?input=" + q(`{"id":"a"}`), "", nil, 200,
			`{"result":{"data":{"id":"a"}}}`},
		{"query with no input", "GET", "/trpc/get", "", nil, 200,
			`{"result":{"data":{"id":""}}}`},
		{"error with data", "GET", "/trpc/get?input=" + q(`{"id":"missing"}`), "", nil, 404,
			`{"error":{"message":"no item","code":-32004,"data":{"code":"NOT_FOUND","httpStatus":404,"path":"get","itemId":"missing"}}}`},
		{"unknown path", "GET", "/trpc/nope", "", nil, 404,
			`{"error":{"message":"No procedure found on path \"nope\"","code":-32004,"data":{"code":"NOT_FOUND","httpStatus":404,"path":"nope"}}}`},
		{"bad input", "GET", "/trpc/get?input=" + q(`{"id":5}`), "", nil, 400, ``},
		{"mutation", "POST", "/trpc/create", `{"id":"b"}`, jsonCT, 200,
			`{"result":{"data":{"id":"new-b"}}}`},
		{"mutation over GET", "GET", "/trpc/create", "", nil, 405, ``},
		{"query over POST", "POST", "/trpc/get", `{}`, jsonCT, 405, ``},
		{"POST without content-type", "POST", "/trpc/create", `{}`, nil, 415,
			`{"error":{"message":"Missing content-type header","code":-32015,"data":{"code":"UNSUPPORTED_MEDIA_TYPE","httpStatus":415}}}`},
		{"stream without batch", "GET", "/trpc/get", "", map[string]string{"trpc-accept": "application/jsonl"}, 400, ``},
		{"headers and connectionParams", "GET", "/trpc/whoami?connectionParams=" + q(`{"token":"t1"}`), "",
			map[string]string{"Authorization": "Bearer xyz"}, 200,
			`{"result":{"data":{"auth":"Bearer xyz","params":{"token":"t1"}}}}`},
		{"connectionParams must be strings", "GET", "/trpc/whoami?connectionParams=" + q(`{"n":1}`), "", nil, 400, ``},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			status, body := do(t, h, c.method, c.target, c.body, c.hdr)
			if status != c.status {
				t.Fatalf("status %d, want %d; body %s", status, c.status, body)
			}
			if c.want != "" {
				sameJSON(t, []byte(body), c.want)
			}
		})
	}
}

func TestHTTPBatch(t *testing.T) {
	h := testRouter().Handler("/trpc")

	status, body := do(t, h, "GET", "/trpc/get,get?batch=1&input="+q(`{"0":{"id":"a"},"1":{"id":"b"}}`), "", nil)
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	sameJSON(t, []byte(body), `[{"result":{"data":{"id":"a"}}},{"result":{"data":{"id":"b"}}}]`)

	status, body = do(t, h, "GET", "/trpc/get,get?batch=1&input="+q(`{"0":{"id":"a"},"1":{"id":"missing"}}`), "", nil)
	if status != 207 {
		t.Fatalf("mixed batch status %d, want 207: %s", status, body)
	}

	status, body = do(t, h, "POST", "/trpc/create,create?batch=1", `{"0":{"id":"x"},"1":{"id":"y"}}`, jsonCT)
	if status != 200 {
		t.Fatalf("mutation batch status %d: %s", status, body)
	}
	sameJSON(t, []byte(body), `[{"result":{"data":{"id":"new-x"}}},{"result":{"data":{"id":"new-y"}}}]`)

	status, _ = do(t, h, "GET", "/trpc/get,get?batch=1&input="+q(`[1,2]`), "", nil)
	if status != 400 {
		t.Fatalf("array batch input gave %d, want 400", status)
	}

	status, _ = do(t, h, "POST", "/trpc/get,create?batch=1", `{}`, jsonCT)
	if status != 400 {
		t.Fatalf("mixed-type batch gave %d, want 400", status)
	}
}

func TestHTTPSuperJSON(t *testing.T) {
	h := testRouter(WithTransformer(SuperJSON)).Handler("/trpc")
	status, body := do(t, h, "GET", "/trpc/now,get?batch=1&input="+q(`{"1":{"json":{"id":"a"}}}`), "", nil)
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	sameJSON(t, []byte(body), `[
		{"result":{"data":{"json":{"at":"2026-01-02T03:04:05.678Z"},"meta":{"values":{"at":["Date"]},"v":1}}}},
		{"result":{"data":{"json":{"id":"a"}}}}]`)

	_, body = do(t, h, "GET", "/trpc/get?input="+q(`{"json":{"id":"missing"}}`), "", nil)
	sameJSON(t, []byte(body), `{"error":{"json":{"message":"no item","code":-32004,"data":{"code":"NOT_FOUND","httpStatus":404,"path":"get","itemId":"missing"}}}}`)
}

func TestHTTPBatchStream(t *testing.T) {
	srv := httptest.NewServer(testRouter(WithTransformer(SuperJSON)).Handler("/trpc"))
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/trpc/slow,get,now?batch=1&input="+q(`{"1":{"json":{"id":"missing"}}}`), nil)
	req.Header.Set("trpc-accept", "application/jsonl")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	var lines []string
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if len(lines) != 4 {
		t.Fatalf("got %d lines, want head + 3:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	sameJSON(t, []byte(lines[0]), `{"json":{"0":[[0],[null,0,0]],"1":[[0],[null,0,1]],"2":[[0],[null,0,2]]}}`)

	byChunk := map[float64]string{}
	for _, l := range lines[1:] {
		var env struct {
			JSON []any `json:"json"`
		}
		if err := json.Unmarshal([]byte(l), &env); err != nil {
			t.Fatal(err)
		}
		byChunk[env.JSON[0].(float64)] = l
	}
	if !strings.Contains(lines[3], `"slow"`) {
		t.Errorf("the slow call did not finish last:\n%s", strings.Join(lines, "\n"))
	}
	sameJSON(t, []byte(byChunk[1]), `{"json":[1,0,[[{"error":{"message":"no item","code":-32004,"data":{"code":"NOT_FOUND","httpStatus":404,"path":"get","itemId":"missing"}}}]]]}`)
	sameJSON(t, []byte(byChunk[2]), `{"json":[2,0,[[{"result":{"data":{"at":"2026-01-02T03:04:05.678Z"}}}]]],"meta":{"values":{"2.0.0.result.data.at":["Date"]},"v":1}}`)
	sameJSON(t, []byte(byChunk[0]), `{"json":[0,0,[[{"result":{"data":{"id":"slow"}}}]]]}`)
}
