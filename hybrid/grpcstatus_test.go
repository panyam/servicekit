package hybrid

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func runIntercepted(err error) error {
	next := func(context.Context, connect.Spec, connect.ServerStream) error { return err }
	return GRPCStatusInterceptor()(next)(context.Background(), connect.Spec{}, nil)
}

func TestGRPCStatusInterceptorMapsStatusCodes(t *testing.T) {
	orig := fmt.Errorf("lookup: %w", status.Error(codes.NotFound, "no game \"nope\""))
	got := runIntercepted(orig)
	ce, ok := errors.AsType[*connect.Error](got)
	if !ok {
		t.Fatalf("got %T %v, want *connect.Error", got, got)
	}
	// grpc-gateway answers with status.Convert's message, which keeps the
	// wrapping text, so Connect should send the same.
	want := status.Convert(orig).Message()
	if ce.Code() != connect.CodeNotFound || ce.Message() != want {
		t.Errorf("got %v %q, want not_found %q", ce.Code(), ce.Message(), want)
	}
	if !errors.Is(got, orig) {
		t.Error("the original error should stay reachable as the cause")
	}
}

func TestGRPCStatusInterceptorKeepsDetails(t *testing.T) {
	s, err := status.New(codes.InvalidArgument, "bad id").WithDetails(&errdetails.BadRequest{
		FieldViolations: []*errdetails.BadRequest_FieldViolation{{Field: "game_id"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ce, ok := errors.AsType[*connect.Error](runIntercepted(s.Err()))
	if !ok {
		t.Fatal("want *connect.Error")
	}
	if d := ce.Details(); len(d) != 1 || d[0].Type != "google.rpc.BadRequest" {
		t.Errorf("details = %+v, want one google.rpc.BadRequest", d)
	}
}

func TestGRPCStatusInterceptorLeavesOtherErrors(t *testing.T) {
	own := connect.NewError(connect.CodeAlreadyExists, "taken")
	plain := errors.New("disk full")
	for name, err := range map[string]error{
		"nil":            nil,
		"connect error":  own,
		"plain error":    plain,
		"connect status": connect.NewError(connect.CodeAborted, "x").WithCause(status.Error(codes.NotFound, "y")),
	} {
		if got := runIntercepted(err); got != err {
			t.Errorf("%s: got %v, want it unchanged", name, got)
		}
	}
}
