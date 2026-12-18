package hybrid

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// GRPCStatusInterceptor lets service code written against the gRPC
// interfaces fail with status.Error and get the same code on Connect and
// gRPC-Web as on grpc-gateway. Pass it to connect.NewServer.
//
// Connect sends only a *connect.Error's code and message to the client. Any
// other error goes out as Unknown with no message, so without this
// interceptor status.Errorf(codes.NotFound, ...) becomes 500 {"code":"unknown"}
// on Connect and grpc-status 2 on gRPC-Web.
//
// The interceptor rewrites an error that carries a gRPC status, found with
// status.FromError, into a *connect.Error with the same code, message and
// details. The message matches what grpc-gateway sends: for a wrapped status
// it keeps the wrapping text, as status.Convert does. The original error stays reachable through errors.Is and
// errors.As. It returns a *connect.Error unchanged, even one that wraps a
// status. It also leaves alone errors that carry no status, and a status
// with code OK, so those still reach the client as Unknown. It covers unary
// and streaming procedures alike.
func GRPCStatusInterceptor() connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			return connectErrorFromStatus(next(ctx, spec, stream))
		}
	}
}

func connectErrorFromStatus(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*connect.Error](err); ok {
		return err
	}
	s, ok := status.FromError(err)
	if !ok || s.Code() == codes.OK {
		return err
	}
	ce := connect.NewError(connect.Code(s.Code()), s.Message()).WithCause(err)
	for _, d := range s.Proto().GetDetails() {
		detail, derr := connectproto.NewErrorDetail(d)
		if derr == nil {
			ce = ce.WithDetail(detail)
		}
	}
	return ce
}
