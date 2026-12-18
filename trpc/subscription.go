package trpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Subscription registers a subscription at path. wsLink starts it with a
// "subscription" message, and fn runs until it returns, the client sends
// "subscription.stop", or the connection closes. The last two cancel ctx.
//
// fn sends events through s. When fn returns nil the client gets "stopped".
// When it returns an error the client gets that error instead. It panics if
// path is already registered.
func Subscription[I, O any](r *Router, path string, fn func(ctx context.Context, in I, s *Sink[O]) error, opts ...SubscriptionOption) {
	var cfg subConfig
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
		return func() error { return fn(ctx, in, s) }, nil
	}
}

// SubscriptionOption configures a subscription.
type SubscriptionOption func(*subConfig)

type subConfig struct{}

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
}

// ErrStopped is returned by Sink methods once the subscription has ended:
// the client stopped it or the connection closed.
var ErrStopped = errors.New("trpc: subscription stopped")

// Send sends an untracked event. The client gets it but can't resume from
// it after a reconnect.
func (s *Sink[O]) Send(v O) error {
	return s.em.emit("", v)
}

// SendTracked sends an event with an id, as tracked(id, data) does in
// @trpc/server. wsLink remembers the last id it got and sends it back as
// lastEventId when it resubscribes after a reconnect. The id can't be
// empty or contain NUL, CR or LF.
func (s *Sink[O]) SendTracked(id string, v O) error {
	if err := checkEventID(id); err != nil {
		return err
	}
	return s.em.emit(id, v)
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
