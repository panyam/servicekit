package trpc

import (
	"context"
	"net/http"
)

type ctxKey int

const (
	headersKey ctxKey = iota
	connParamsKey
)

// Headers returns the request headers of the call in ctx. Over HTTP they
// are the call's own request headers. Over WebSocket they are the headers
// of the upgrade request, shared by every call on the connection. It
// returns nil outside a procedure.
func Headers(ctx context.Context) http.Header {
	h, _ := ctx.Value(headersKey).(http.Header)
	return h
}

// ConnectionParams returns the connectionParams the client sent, or nil
// when it sent none. A wsLink client sends them as its first message. Over
// HTTP they come from the ?connectionParams= query parameter. tRPC only
// allows string values.
func ConnectionParams(ctx context.Context) map[string]string {
	p, _ := ctx.Value(connParamsKey).(map[string]string)
	return p
}

func withRequestInfo(ctx context.Context, h http.Header, params map[string]string) context.Context {
	ctx = context.WithValue(ctx, headersKey, h)
	if params != nil {
		ctx = context.WithValue(ctx, connParamsKey, params)
	}
	return ctx
}
