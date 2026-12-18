package trpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	gohttp "github.com/panyam/servicekit/http"
)

// Subscription registers a subscription at path. wsLink starts it with a
// "subscription" message, and fn runs until it returns, the client sends
// "subscription.stop", or the connection closes. The last two cancel ctx.
//
// fn sends events through s. When fn returns nil the client gets "stopped".
// When it returns an error the client gets that error instead. It panics if
// path is already registered.
func Subscription[I, O any](r *Router, path string, fn func(ctx context.Context, in I, s *Sink[O]) error, opts ...SubscriptionOption[I]) {
	var cfg subConfig[I]
	for _, o := range opts {
		o(&cfg)
	}
	r.add(path, SubscriptionType, nil)
	r.procs[path].subscribe = func(ctx context.Context, raw json.RawMessage, lastEventID string, em emitter) (func() error, error) {
		in, err := decodeInput[I](raw)
		if err != nil {
			return nil, err
		}
		s := &Sink[O]{em: em, lastEventID: lastEventID}
		if cfg.store != nil && lastEventID != "" {
			s.buffering = true
			s.replay = func(emit func(id string, v O) error) error {
				return replay(cfg.store, cfg.streamID(in), lastEventID, emit)
			}
		}
		return func() error {
			err := fn(ctx, in, s)
			if err == nil {
				err = s.Live()
			}
			return err
		}, nil
	}
}

// SubscriptionOption configures a subscription whose input type is I.
type SubscriptionOption[I any] func(*subConfig[I])

type subConfig[I any] struct {
	store    gohttp.EventStore
	streamID func(in I) string
}

// WithResume lets a client that reconnects pick up where it left off. The
// events come from store, the interface SSE resume uses too, under the
// stream streamID picks for the subscription's input. Publishers write each
// event to the store with StoreEvent before they publish it.
//
// When the client resubscribes with lastEventId, the Sink holds back what
// the subscription sends until it calls Sink.Live. Live sends the stored
// events after lastEventId, then the held-back events, and skips any event
// whose id it already sent. A subscription calls Live once it is listening
// to its live source, so an event published in between is neither lost nor
// sent twice. Returning nil also calls Live.
func WithResume[I any](store gohttp.EventStore, streamID func(in I) string) SubscriptionOption[I] {
	return func(c *subConfig[I]) {
		c.store = store
		c.streamID = streamID
	}
}

// StoreEvent stores v under id in streamID's stream, encoded as JSON, for
// a subscription with WithResume to replay.
func StoreEvent[O any](store gohttp.EventStore, streamID, id string, v O) error {
	if err := checkEventID(id); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return store.Store(streamID, gohttp.StoredEvent{ID: id, Data: data})
}

func replay[O any](store gohttp.EventStore, streamID, lastEventID string, emit func(id string, v O) error) error {
	for ev, err := range store.Replay(streamID, lastEventID) {
		if err != nil {
			return err
		}
		var v O
		if err := json.Unmarshal(ev.Data, &v); err != nil {
			return fmt.Errorf("trpc: stored event %q of stream %q: %w", ev.ID, streamID, err)
		}
		if err := emit(ev.ID, v); err != nil {
			return err
		}
	}
	return nil
}

// emitter sends one event of a running subscription to its client. A
// non-empty id makes the event tracked.
type emitter interface {
	emit(id string, data any) error
}

// Sink sends a subscription's events to its client. Its methods are safe
// to call from any goroutine, and each blocks until the connection's writer
// takes the event, so a slow client slows the subscription down.
type Sink[O any] struct {
	em          emitter
	lastEventID string

	mu        sync.Mutex
	buffering bool // resuming, and Live not called yet
	buf       []heldEvent[O]
	replay    func(emit func(id string, v O) error) error
	replayed  map[string]bool
}

type heldEvent[O any] struct {
	id string
	v  O
}

// ErrStopped is returned by Sink methods once the subscription has ended:
// the client stopped it or the connection closed.
var ErrStopped = errors.New("trpc: subscription stopped")

// Send sends an untracked event. The client gets it but can't resume from
// it after a reconnect.
func (s *Sink[O]) Send(v O) error {
	return s.send("", v)
}

// SendTracked sends an event with an id, as tracked(id, data) does in
// @trpc/server. wsLink remembers the last id it got and sends it back as
// lastEventId when it resubscribes after a reconnect. The id can't be
// empty or contain NUL, CR or LF.
func (s *Sink[O]) SendTracked(id string, v O) error {
	if err := checkEventID(id); err != nil {
		return err
	}
	return s.send(id, v)
}

func (s *Sink[O]) send(id string, v O) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.buffering {
		s.buf = append(s.buf, heldEvent[O]{id, v})
		return nil
	}
	if id != "" && s.replayed[id] {
		return nil
	}
	return s.em.emit(id, v)
}

// Live ends the hold a resumed subscription starts in (see WithResume). It
// replays the stored events after lastEventId, then sends the held-back
// events that replay didn't cover. Later calls, and calls on a subscription
// that isn't resuming, do nothing.
func (s *Sink[O]) Live() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.buffering {
		return nil
	}
	s.buffering = false
	s.replayed = map[string]bool{}
	err := s.replay(func(id string, v O) error {
		s.replayed[id] = true
		return s.em.emit(id, v)
	})
	if err != nil {
		return err
	}
	held := s.buf
	s.buf = nil
	for _, h := range held {
		if h.id != "" && s.replayed[h.id] {
			continue
		}
		if err := s.em.emit(h.id, h.v); err != nil {
			return err
		}
	}
	return nil
}

// LastEventID returns the lastEventId the client resubscribed with, or ""
// on a first subscribe.
func (s *Sink[O]) LastEventID() string { return s.lastEventID }

func checkEventID(id string) error {
	if id == "" {
		return fmt.Errorf("trpc: tracked event id must not be empty")
	}
	if strings.ContainsAny(id, "\x00\r\n") {
		return fmt.Errorf("trpc: tracked event id %q contains NUL, CR or LF", id)
	}
	return nil
}
