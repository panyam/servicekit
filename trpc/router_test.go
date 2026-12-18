package trpc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type echoIn struct {
	Name string `json:"name"`
}

func TestRegisterTwicePanics(t *testing.T) {
	r := NewRouter()
	Query(r, "a", func(context.Context, echoIn) (string, error) { return "", nil })
	defer func() {
		if recover() == nil {
			t.Fatal("second registration of \"a\" did not panic")
		}
	}()
	Mutation(r, "a", func(context.Context, echoIn) (string, error) { return "", nil })
}

func TestInvoke(t *testing.T) {
	r := NewRouter()
	Query(r, "hello", func(_ context.Context, in echoIn) (string, error) { return "hi " + in.Name, nil })
	Query(r, "boom", func(context.Context, echoIn) (string, error) { panic("kaboom") })
	ctx := context.Background()

	p, _ := r.lookup("hello")
	out, err := r.invoke(ctx, p, json.RawMessage(`{"name":"ann"}`))
	if err != nil || out != "hi ann" {
		t.Fatalf("hello = %v, %v", out, err)
	}
	out, err = r.invoke(ctx, p, nil)
	if err != nil || out != "hi " {
		t.Fatalf("hello with no input = %v, %v", out, err)
	}
	_, err = r.invoke(ctx, p, json.RawMessage(`{"name":5}`))
	var te *Error
	if !errors.As(err, &te) || te.Code != BadRequest {
		t.Fatalf("bad input gave %v, want BAD_REQUEST", err)
	}

	p, _ = r.lookup("boom")
	_, err = r.invoke(ctx, p, nil)
	if err == nil || asError(err).Code != InternalServerError {
		t.Fatalf("panicking procedure gave %v, want an internal error", err)
	}

	if _, e := r.lookup("missing"); e == nil || e.Code != NotFound {
		t.Fatalf("lookup(missing) = %v, want NOT_FOUND", e)
	}
}

func TestOnErrorSeesCause(t *testing.T) {
	var seen error
	r := NewRouter(WithOnError(func(_ context.Context, path string, err error) { seen = err }))
	cause := errors.New("disk full")
	e := r.fail(context.Background(), "save", cause)
	if seen != cause || e.Code != InternalServerError {
		t.Fatalf("fail: hook saw %v, returned %+v", seen, e)
	}
}
