package trpc

import (
	"errors"
	"reflect"
	"testing"
)

func TestCodeTable(t *testing.T) {
	cases := []struct {
		code      Code
		rpc, http int
	}{
		{ParseError, -32700, 400},
		{BadRequest, -32600, 400},
		{NotFound, -32004, 404},
		{Conflict, -32009, 409},
		{ServiceUnavailable, -32603, 503},
		{ClientClosedRequest, -32099, 499},
		{Code("NOPE"), -32603, 500},
	}
	for _, c := range cases {
		if got := c.code.JSONRPCCode(); got != c.rpc {
			t.Errorf("%s.JSONRPCCode() = %d, want %d", c.code, got, c.rpc)
		}
		if got := c.code.HTTPStatus(); got != c.http {
			t.Errorf("%s.HTTPStatus() = %d, want %d", c.code, got, c.http)
		}
	}
}

func TestErrorShape(t *testing.T) {
	e := NewError(NotFound, "no session").WithData(map[string]any{
		"sessionId":  "s1",
		"code":       "SPOOFED",
		"httpStatus": 200,
		"path":       "spoofed",
	})
	got := e.shape("get-session")
	want := map[string]any{
		"message": "no session",
		"code":    -32004,
		"data": map[string]any{
			"sessionId":  "s1",
			"code":       "NOT_FOUND",
			"httpStatus": 404,
			"path":       "get-session",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("shape = %#v\nwant %#v", got, want)
	}
	if _, ok := NewError(BadRequest, "x").WithData(map[string]any{"path": "p"}).shape("")["data"].(map[string]any)["path"]; ok {
		t.Fatal("shape with no path kept a path from Data")
	}
}

func TestAsErrorHidesPlainErrors(t *testing.T) {
	cause := errors.New("db password is hunter2")
	e := asError(cause)
	if e.Code != InternalServerError || e.Message != "Internal server error" || e.Cause != cause {
		t.Fatalf("asError(plain) = %+v", e)
	}
	wrapped := Errorf(Conflict, "taken: %w", cause)
	if got := asError(wrapped); got != wrapped {
		t.Fatalf("asError(*Error) = %+v, want the same *Error", got)
	}
	if !errors.Is(wrapped, cause) {
		t.Fatal("Errorf with %w lost its cause")
	}
}
