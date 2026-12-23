package trpc

import (
	"context"
	"strings"
	"sync"
	"testing"
)

// eventLog stands in for a streaming system such as Redis Streams: ordered
// entries, and a read that blocks until there is something after an id.
type eventLog struct {
	mu      sync.Mutex
	entries []logEntry
	grew    chan struct{} // closed and replaced on every append
}

type logEntry struct {
	id string
	ev tick
}

func newEventLog() *eventLog { return &eventLog{grew: make(chan struct{})} }

func (l *eventLog) append(n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, logEntry{"e" + itoa(n), tick{n}})
	close(l.grew)
	l.grew = make(chan struct{})
}

// readAfter returns the entries after id, or all of them for an empty id.
func (l *eventLog) readAfter(ctx context.Context, id string) ([]logEntry, error) {
	for {
		l.mu.Lock()
		start := 0
		for i, e := range l.entries {
			if e.id == id {
				start = i + 1
			}
		}
		out, grew := l.entries[start:], l.grew
		l.mu.Unlock()
		if len(out) > 0 {
			return out, nil
		}
		select {
		case <-grew:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// logRouter's "events" is the README's "Resuming from a streaming system"
// handler.
func logRouter(l *eventLog) *Router {
	r := NewRouter()
	Subscription(r, "events", func(ctx context.Context, _ struct{}, s *Sink[tick]) error {
		after := s.LastEventID()
		for {
			entries, err := l.readAfter(ctx, after)
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				return err
			}
			for _, e := range entries {
				if err := s.SendTracked(e.id, e.ev); err != nil {
					return err
				}
				after = e.id
			}
		}
	})
	return r
}

// The client reconnects to a second server that shares only the log, while
// events are still being appended.
func TestResumeFromEventLogOnAnotherServer(t *testing.T) {
	l := newEventLog()
	a, b := wsServer(t, logRouter(l)), wsServer(t, logRouter(l))

	c := dialWS(t, a.URL, "", nil)
	c.send(`{"id":1,"method":"subscription","params":{"path":"events"}}`)
	for n := 1; n <= 3; n++ {
		l.append(n)
	}
	if got := strings.Join(readTicks(t, c, 3), ","); got != "e1,e2,e3" {
		t.Fatalf("first connection got %s", got)
	}
	c.conn.Close()
	l.append(4) // missed while away

	var want []string
	for n := 4; n <= 50; n++ {
		want = append(want, "e"+itoa(n))
	}
	go func() {
		for n := 5; n <= 50; n++ {
			l.append(n)
		}
	}()
	c2 := dialWS(t, b.URL, "", nil)
	c2.send(`{"id":1,"method":"subscription","params":{"path":"events","lastEventId":"e3"}}`)
	if got := readTicks(t, c2, len(want)); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("resumed connection got %v, want e4 to e50 once each, in order", got)
	}
}
