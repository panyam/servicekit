package trpc

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	gohttp "github.com/panyam/servicekit/http"
)

// hub is a live event source. Publish stores the event, then hands it to
// every listener, as WithResume asks publishers to.
type hub struct {
	store gohttp.EventStore
	mu    sync.Mutex
	subs  map[chan tick]bool
}

func newHub() *hub {
	return &hub{store: gohttp.NewMemoryEventStore(100), subs: map[chan tick]bool{}}
}

func (h *hub) publish(stream string, n int) {
	StoreEvent(h.store, stream, "e"+itoa(n), tick{n})
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		ch <- tick{n}
	}
}

func (h *hub) listen() (chan tick, func()) {
	ch := make(chan tick, 100)
	h.mu.Lock()
	h.subs[ch] = true
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

type streamIn struct {
	Stream string `json:"stream"`
}

// resumeRouter's "events" subscription listens to the hub, then calls a
// test hook while it still holds events back, then goes live.
func resumeRouter(h *hub, beforeLive func()) *Router {
	r := NewRouter()
	Subscription(r, "events", func(ctx context.Context, in streamIn, s *Sink[tick]) error {
		ch, stop := h.listen()
		defer stop()
		if beforeLive != nil && s.LastEventID() != "" {
			beforeLive()
			// Drain what arrived during the hook into the held-back buffer.
			for len(ch) > 0 {
				ev := <-ch
				s.SendTracked("e"+itoa(ev.N), ev)
			}
		}
		if err := s.Live(); err != nil {
			return err
		}
		for {
			select {
			case ev := <-ch:
				if err := s.SendTracked("e"+itoa(ev.N), ev); err != nil {
					return err
				}
			case <-ctx.Done():
				return nil
			}
		}
	}, WithResume(h.store, func(in streamIn) string { return in.Stream }))
	return r
}

// readTicks reads data frames for subscription id 1 until it has n events,
// returning their event ids in order.
func readTicks(t *testing.T, c *wsClient, n int) []string {
	t.Helper()
	var ids []string
	for len(ids) < n {
		var msg struct {
			Result struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			} `json:"result"`
		}
		raw := c.next()
		json.Unmarshal([]byte(raw), &msg)
		switch msg.Result.Type {
		case "started":
		case "data":
			ids = append(ids, msg.Result.ID)
		default:
			t.Fatalf("unexpected frame %s", raw)
		}
	}
	return ids
}

func TestResumeAfterReconnect(t *testing.T) {
	h := newHub()
	srv := wsServer(t, resumeRouter(h, func() {
		// Published while the resumed subscription listens but isn't live
		// yet: e5 reaches both the store and the held-back buffer, and must
		// arrive once.
		h.publish("s", 5)
	}))

	c := dialWS(t, srv.URL, "", nil)
	c.send(`{"id":1,"method":"subscription","params":{"path":"events","input":{"stream":"s"}}}`)
	if got := c.next(); !strings.Contains(got, `"started"`) {
		t.Fatalf("got %s", got)
	}
	for n := 1; n <= 3; n++ {
		h.publish("s", n)
	}
	if got := readTicks(t, c, 3); strings.Join(got, ",") != "e1,e2,e3" {
		t.Fatalf("first connection got %v", got)
	}
	c.conn.Close()

	h.publish("s", 4) // missed while away

	c2 := dialWS(t, srv.URL, "", nil)
	c2.send(`{"id":1,"method":"subscription","params":{"path":"events","input":{"stream":"s"},"lastEventId":"e3"}}`)
	got := readTicks(t, c2, 2)
	h.publish("s", 6) // live
	got = append(got, readTicks(t, c2, 1)...)
	if strings.Join(got, ",") != "e4,e5,e6" {
		t.Fatalf("resumed connection got %v, want e4,e5,e6 once each", got)
	}
}

type fakeEmitter struct{ ids []string }

func (f *fakeEmitter) emit(id string, _ any) error {
	f.ids = append(f.ids, id)
	return nil
}

func TestSinkLiveOrder(t *testing.T) {
	store := gohttp.NewMemoryEventStore(10)
	for _, id := range []string{"e1", "e2", "e3", "e4"} {
		StoreEvent(store, "s", id, tick{})
	}
	em := &fakeEmitter{}
	s := &Sink[tick]{em: em, lastEventID: "e2", buffering: true}
	s.replay = func(emit func(string, tick) error) error { return replay(store, "s", "e2", emit) }

	s.SendTracked("e4", tick{}) // held, and replay covers it
	s.SendTracked("e5", tick{}) // held, newer than the store
	s.Send(tick{})              // held, untracked
	if len(em.ids) != 0 {
		t.Fatalf("sent %v before Live", em.ids)
	}
	if err := s.Live(); err != nil {
		t.Fatal(err)
	}
	s.SendTracked("e3", tick{}) // live, already replayed
	s.SendTracked("e6", tick{})
	if got := strings.Join(em.ids, ","); got != "e3,e4,e5,,e6" {
		t.Fatalf("sent %q, want e3,e4,e5,,e6", got)
	}
	if err := s.Live(); err != nil || len(em.ids) != 5 {
		t.Fatal("second Live sent again")
	}
}
