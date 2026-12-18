package trpc

import (
	"errors"
	"fmt"
)

// Code is a tRPC error code, such as NotFound. The client reads it from
// error.data.code. Each code also fixes the HTTP status of the response and
// the JSON-RPC number in error.code.
type Code string

// The tRPC v11 error codes. Their HTTP statuses and JSON-RPC numbers follow
// @trpc/server's rpc/codes.ts and http/getHTTPStatusCode.ts.
const (
	ParseError           Code = "PARSE_ERROR"
	BadRequest           Code = "BAD_REQUEST"
	InternalServerError  Code = "INTERNAL_SERVER_ERROR"
	NotImplemented       Code = "NOT_IMPLEMENTED"
	BadGateway           Code = "BAD_GATEWAY"
	ServiceUnavailable   Code = "SERVICE_UNAVAILABLE"
	GatewayTimeout       Code = "GATEWAY_TIMEOUT"
	Unauthorized         Code = "UNAUTHORIZED"
	PaymentRequired      Code = "PAYMENT_REQUIRED"
	Forbidden            Code = "FORBIDDEN"
	NotFound             Code = "NOT_FOUND"
	MethodNotSupported   Code = "METHOD_NOT_SUPPORTED"
	Timeout              Code = "TIMEOUT"
	Conflict             Code = "CONFLICT"
	PreconditionFailed   Code = "PRECONDITION_FAILED"
	PayloadTooLarge      Code = "PAYLOAD_TOO_LARGE"
	UnsupportedMediaType Code = "UNSUPPORTED_MEDIA_TYPE"
	UnprocessableContent Code = "UNPROCESSABLE_CONTENT"
	PreconditionRequired Code = "PRECONDITION_REQUIRED"
	TooManyRequests      Code = "TOO_MANY_REQUESTS"
	ClientClosedRequest  Code = "CLIENT_CLOSED_REQUEST"
)

var codeTable = map[Code]struct{ rpc, http int }{
	ParseError:           {-32700, 400},
	BadRequest:           {-32600, 400},
	InternalServerError:  {-32603, 500},
	NotImplemented:       {-32603, 501},
	BadGateway:           {-32603, 502},
	ServiceUnavailable:   {-32603, 503},
	GatewayTimeout:       {-32603, 504},
	Unauthorized:         {-32001, 401},
	PaymentRequired:      {-32002, 402},
	Forbidden:            {-32003, 403},
	NotFound:             {-32004, 404},
	MethodNotSupported:   {-32005, 405},
	Timeout:              {-32008, 408},
	Conflict:             {-32009, 409},
	PreconditionFailed:   {-32012, 412},
	PayloadTooLarge:      {-32013, 413},
	UnsupportedMediaType: {-32015, 415},
	UnprocessableContent: {-32022, 422},
	PreconditionRequired: {-32028, 428},
	TooManyRequests:      {-32029, 429},
	ClientClosedRequest:  {-32099, 499},
}

// HTTPStatus is the HTTP status tRPC sends for the code. An unknown code
// gets 500, as in @trpc/server.
func (c Code) HTTPStatus() int {
	if e, ok := codeTable[c]; ok {
		return e.http
	}
	return 500
}

// JSONRPCCode is the number tRPC puts in error.code. Several codes share
// -32603, so the client reads the tRPC code from error.data.code instead.
// An unknown code gets -32603.
func (c Code) JSONRPCCode() int {
	if e, ok := codeTable[c]; ok {
		return e.rpc
	}
	return -32603
}

// Error is an error a procedure returns to send the client a tRPC code and
// message. Any other error reaches the client as INTERNAL_SERVER_ERROR with
// the message "Internal server error". The router's OnError hook still sees
// the original.
//
// Data adds fields to error.data next to code, httpStatus and path. Those
// three keys always hold tRPC's values, whatever Data says.
type Error struct {
	Code    Code
	Message string
	Data    map[string]any
	Cause   error
}

// NewError returns an *Error with the code and message.
func NewError(code Code, message string) *Error {
	return &Error{Code: code, Message: message}
}

// Errorf returns an *Error with the code and a formatted message. A %w verb
// also sets Cause.
func Errorf(code Code, format string, args ...any) *Error {
	err := fmt.Errorf(format, args...)
	return &Error{Code: code, Message: err.Error(), Cause: errors.Unwrap(err)}
}

// WithData sets e.Data and returns e, so it chains after NewError.
func (e *Error) WithData(data map[string]any) *Error {
	e.Data = data
	return e
}

func (e *Error) Error() string {
	if e.Message == "" {
		return string(e.Code)
	}
	return string(e.Code) + ": " + e.Message
}

// Unwrap returns Cause.
func (e *Error) Unwrap() error { return e.Cause }

// asError finds the *Error in err's chain, or wraps err as an internal error
// that hides its message from the client.
func asError(err error) *Error {
	var te *Error
	if errors.As(err, &te) {
		return te
	}
	return &Error{Code: InternalServerError, Message: "Internal server error", Cause: err}
}

// shape builds tRPC's default error shape: {message, code, data}. path is
// left out when empty, as tRPC does for errors outside a procedure.
func (e *Error) shape(path string) map[string]any {
	data := make(map[string]any, len(e.Data)+3)
	for k, v := range e.Data {
		data[k] = v
	}
	data["code"] = string(e.Code)
	data["httpStatus"] = e.Code.HTTPStatus()
	if path != "" {
		data["path"] = path
	} else {
		delete(data, "path")
	}
	msg := e.Message
	if msg == "" {
		msg = string(e.Code)
	}
	return map[string]any{
		"message": msg,
		"code":    e.Code.JSONRPCCode(),
		"data":    data,
	}
}
