package trpc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	gohttp "github.com/panyam/servicekit/http"
)

type tick struct {
	N int `json:"n"`
}

func wsRouter(opts ...Option) *Router {
	r := testRouter(opts...)
	Subscription(r, "count", func(ctx context.Context, in struct {
		To      int  `json:"to"`
		Tracked bool `json:"tracked"`
		Forever bool `json:"forever"`
	}, s *Sink[tick]) error {
		for i := 1; in.Forever || i <= in.To; i++ {
			var err error
			if in.Tracked {
				err = s.SendTracked("e"+itoa(i), tick{i})
			} else {
				err = s.Send(tick{i})
			}
			if err != nil {
				return err
			}
			if in.Forever {
				time.Sleep(5 * time.Millisecond)
			}
		}
		return nil
	})
	Subscription(r, "fail", func(ctx context.Context, _ struct{}, s *Sink[tick]) error {
		s.Send(tick{1})
		return NewError(Conflict, "boom")
	})
	return r
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

type wsClient struct {
	t    *testing.T
	conn *websocket.Conn
}

func dialWS(t *testing.T, base string, query string, hdr http.Header) *wsClient {
	t.Helper()
	u := "ws" + strings.TrimPrefix(base, "http") + "/trpc" + query
	conn, _, err := websocket.DefaultDialer.Dial(u, hdr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return &wsClient{t, conn}
}

func (c *wsClient) send(s string) {
	c.t.Helper()
	if err := c.conn.WriteMessage(websocket.TextMessage, []byte(s)); err != nil {
		c.t.Fatal(err)
	}
}

// next reads the next frame that isn't a server PING.
func (c *wsClient) next() string {
	c.t.Helper()
	for {
		c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, b, err := c.conn.ReadMessage()
		if err != nil {
			c.t.Fatal(err)
		}
		if string(b) != "PING" {
			return string(b)
		}
	}
}

func (c *wsClient) expect(want string) {
	c.t.Helper()
	sameJSON(c.t, []byte(c.next()), want)
}

func wsServer(t *testing.T, r *Router) *httptest.Server {
	srv := httptest.NewServer(r.Handler("/trpc"))
	t.Cleanup(srv.Close)
	return srv
}

func TestWSQueriesAndMutations(t *testing.T) {
	c := dialWS(t, wsServer(t, wsRouter()).URL, "", nil)
	c.send(`PING`)
	if got := c.next(); got != "PONG" {
		t.Fatalf("PING got %q, want PONG", got)
	}
	c.send(`{"id":1,"jsonrpc":"2.0","method":"query","params":{"path":"get","input":{"id":"a"}}}`)
	c.expect(`{"id":1,"jsonrpc":"2.0","result":{"type":"data","data":{"id":"a"}}}`)
	c.send(`{"id":"m","method":"mutation","params":{"path":"create","input":{"id":"b"}}}`)
	c.expect(`{"id":"m","result":{"type":"data","data":{"id":"new-b"}}}`)
	c.send(`{"id":2,"method":"query","params":{"path":"get","input":{"id":"missing"}}}`)
	c.expect(`{"id":2,"error":{"message":"no item","code":-32004,"data":{"code":"NOT_FOUND","httpStatus":404,"path":"get","itemId":"missing"}}}`)
	c.send(`{"id":3,"method":"query","params":{"path":"create","input":{}}}`)
	if got := c.next(); !strings.Contains(got, `"NOT_FOUND"`) || !strings.Contains(got, `"id":3`) {
		t.Fatalf("query to a mutation got %s", got)
	}
	c.send(`{"id":null,"method":"query","params":{"path":"get"}}`)
	if got := c.next(); !strings.Contains(got, `"id":null`) || !strings.Contains(got, `"PARSE_ERROR"`) {
		t.Fatalf("null id got %s", got)
	}
	c.send(`not json`)
	if got := c.next(); !strings.Contains(got, `"id":null`) || !strings.Contains(got, `"PARSE_ERROR"`) {
		t.Fatalf("malformed frame got %s", got)
	}

	c.send(`[{"id":10,"method":"query","params":{"path":"get","input":{"id":"x"}}},{"id":11,"method":"query","params":{"path":"get","input":{"id":"y"}}}]`)
	got := map[string]bool{c.next(): true, c.next(): true}
	if !got[`{"id":10,"result":{"data":{"id":"x"},"type":"data"}}`] || !got[`{"id":11,"result":{"data":{"id":"y"},"type":"data"}}`] {
		t.Fatalf("batch frame got %v", got)
	}
}

func TestWSSubscription(t *testing.T) {
	c := dialWS(t, wsServer(t, wsRouter()).URL, "", nil)
	c.send(`{"id":1,"method":"subscription","params":{"path":"count","input":{"to":2}}}`)
	c.expect(`{"id":1,"result":{"type":"started"}}`)
	c.expect(`{"id":1,"result":{"type":"data","data":{"n":1}}}`)
	c.expect(`{"id":1,"result":{"type":"data","data":{"n":2}}}`)
	c.expect(`{"id":1,"result":{"type":"stopped"}}`)

	c.send(`{"id":2,"method":"subscription","params":{"path":"count","input":{"to":1,"tracked":true}}}`)
	c.expect(`{"id":2,"result":{"type":"started"}}`)
	c.expect(`{"id":2,"result":{"type":"data","id":"e1","data":{"id":"e1","data":{"n":1}}}}`)
	c.expect(`{"id":2,"result":{"type":"stopped"}}`)

	c.send(`{"id":3,"method":"subscription","params":{"path":"fail","input":{}}}`)
	c.expect(`{"id":3,"result":{"type":"started"}}`)
	c.expect(`{"id":3,"result":{"type":"data","data":{"n":1}}}`)
	c.expect(`{"id":3,"error":{"message":"boom","code":-32009,"data":{"code":"CONFLICT","httpStatus":409,"path":"fail"}}}`)
	// @trpc/server follows an error after "started" with "stopped" (issue 94).
	c.expect(`{"id":3,"result":{"type":"stopped"}}`)

	// A subscription that fails before "started" gets the error alone, as
	// from @trpc/server. The next frame belongs to id 5.
	c.send(`{"id":4,"method":"subscription","params":{"path":"count","input":"not an object"}}`)
	var bad struct {
		ID    int `json:"id"`
		Error struct {
			Data struct {
				Code string `json:"code"`
			} `json:"data"`
		} `json:"error"`
	}
	got := c.next()
	if err := json.Unmarshal([]byte(got), &bad); err != nil || bad.ID != 4 || bad.Error.Data.Code != "BAD_REQUEST" {
		t.Fatalf("got %s, want a BAD_REQUEST error for id 4", got)
	}
	c.send(`{"id":5,"method":"subscription","params":{"path":"count","input":{"to":0}}}`)
	c.expect(`{"id":5,"result":{"type":"started"}}`)
	c.expect(`{"id":5,"result":{"type":"stopped"}}`)
}

func TestWSSubscriptionStopAndDuplicate(t *testing.T) {
	c := dialWS(t, wsServer(t, wsRouter()).URL, "", nil)
	c.send(`{"id":1,"method":"subscription","params":{"path":"count","input":{"forever":true}}}`)
	c.expect(`{"id":1,"result":{"type":"started"}}`)
	c.next()
	c.send(`{"id":1,"method":"subscription","params":{"path":"count","input":{"forever":true}}}`)
	c.send(`{"id":1,"method":"subscription.stop"}`)
	sawDup := false
	for {
		got := c.next()
		if strings.Contains(got, `"Duplicate id 1"`) {
			sawDup = true
			continue
		}
		if strings.Contains(got, `"stopped"`) {
			break
		}
		if !strings.Contains(got, `"type":"data"`) {
			t.Fatalf("unexpected frame %s", got)
		}
	}
	if !sawDup {
		t.Fatal("second subscribe with a live id got no BAD_REQUEST")
	}
	// The id is free again once stopped.
	c.send(`{"id":1,"method":"subscription","params":{"path":"count","input":{"to":1}}}`)
	c.expect(`{"id":1,"result":{"type":"started"}}`)
}

func TestWSConnectionParamsAndHeaders(t *testing.T) {
	srv := wsServer(t, wsRouter())
	c := dialWS(t, srv.URL, "?connectionParams=1", http.Header{"Authorization": {"Bearer abc"}})
	c.send(`{"method":"connectionParams","data":{"token":"t1"}}`)
	c.send(`{"id":1,"method":"query","params":{"path":"whoami"}}`)
	c.expect(`{"id":1,"result":{"type":"data","data":{"auth":"Bearer abc","params":{"token":"t1"}}}}`)

	bad := dialWS(t, srv.URL, "?connectionParams=1", nil)
	bad.send(`{"method":"connectionParams","data":{"n":1}}`)
	bad.send(`{"id":1,"method":"query","params":{"path":"whoami"}}`)
	if got := bad.next(); !strings.Contains(got, `"PARSE_ERROR"`) {
		t.Fatalf("non-string connectionParams got %s", got)
	}
}

func TestWSServerPings(t *testing.T) {
	cfg := gohttp.DefaultWSConnConfig()
	cfg.PingPeriod = 20 * time.Millisecond
	c := dialWS(t, wsServer(t, wsRouter(WithWSConfig(cfg))).URL, "", nil)
	c.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, b, err := c.conn.ReadMessage()
	if err != nil || string(b) != "PING" {
		t.Fatalf("server sent %q, %v; want PING", b, err)
	}
}
