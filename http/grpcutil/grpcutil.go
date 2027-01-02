// Package grpcutil holds the servicekit/http helpers that understand gRPC
// status errors: mapping a status code to an HTTP status, writing a JSON error
// body or WebSocket error frame that carries the code.
//
// They live here rather than in servicekit/http so that a JSON-only server
// doesn't link google.golang.org/grpc (issue 17). Until v0.2.0 they were
// gohttp.SendJsonResponse, gohttp.ErrorToHttpCode, gohttp.WSConnWriteError and
// gohttp.WSConnJSONReaderWriter, with the same behaviour.
package grpcutil

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"

	conc "github.com/panyam/gocurrent"
	gut "github.com/panyam/goutils/utils"
	gohttp "github.com/panyam/servicekit/http"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// SendJSONResponse writes a JSON response to the http.ResponseWriter.
// If err is nil, resp is marshaled to JSON and written with status 200 OK.
// If err is non-nil, an appropriate HTTP error code is set based on the gRPC
// status code (if present), and an error object is returned in the response body.
//
// The function handles gRPC status errors by extracting the code and message,
// and maps them to appropriate HTTP status codes via ErrorToHTTPCode.
func SendJSONResponse(writer http.ResponseWriter, resp any, err error) {
	output := resp
	httpCode := ErrorToHTTPCode(err)
	if err != nil {
		if er, ok := status.FromError(err); ok {
			code := er.Code()
			msg := er.Message()
			output = gut.StrMap{
				"error":   code,
				"message": msg,
			}
		} else {
			output = gut.StrMap{
				"error": err.Error(),
			}
		}
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(httpCode)
	jsonResp, err := json.Marshal(output)
	if err != nil {
		slog.Warn("could not marshal JSON response", "component", "grpcutil", "err", err)
	}
	writer.Write(jsonResp)
}

// ErrorToHTTPCode converts a Go error to an appropriate HTTP status code.
// If err is nil, returns http.StatusOK (200).
// If err contains a gRPC status, maps it to the corresponding HTTP code:
//   - codes.PermissionDenied → 403 Forbidden
//   - codes.NotFound → 404 Not Found
//   - codes.AlreadyExists → 409 Conflict
//   - codes.InvalidArgument → 400 Bad Request
//   - Other errors → 500 Internal Server Error
func ErrorToHTTPCode(err error) int {
	httpCode := http.StatusOK
	if err != nil {
		httpCode = http.StatusInternalServerError
		if er, ok := status.FromError(err); ok {
			code := er.Code()
			// msg := er.Message()
			// see if we have a specific client error
			if code == codes.PermissionDenied {
				httpCode = http.StatusForbidden
			} else if code == codes.NotFound {
				httpCode = http.StatusNotFound
			} else if code == codes.AlreadyExists {
				httpCode = http.StatusConflict
			} else if code == codes.InvalidArgument {
				httpCode = http.StatusBadRequest
			}
		}
	}
	return httpCode
}

// WSConnWriteError writes an error message to a WebSocket connection.
// If err is nil or io.EOF, no message is sent and nil is returned.
// For gRPC status errors, the error code is extracted and sent as JSON.
// The message is sent as a text frame containing JSON: {"error": <code>}
func WSConnWriteError(wsConn gohttp.Socket, err error) error {
	if err != nil && err != io.EOF {
		// Some kind of streamer rpc error
		slog.Debug("stream failed, sending its error", "component", "grpcutil", "err", err)
		errdata := make(map[string]any)
		if er, ok := status.FromError(err); ok {
			errdata["error"] = er.Code()
		}
		jsonData, outerr := json.Marshal(errdata)
		if outerr == nil {
			outerr = wsConn.WriteMessage(gohttp.TextMessage, jsonData)
		}
		if outerr != nil {
			slog.Debug("could not send stream error", "component", "grpcutil", "err", outerr)
		}
		return outerr
	}
	return nil
}

// WSConnJSONReaderWriter creates concurrent reader and writer for JSON messages
// over a WebSocket connection. The reader decodes incoming JSON messages into
// StrMap (map[string]any), and the writer sends outgoing StrMap messages as JSON.
//
// The reader handles connection close errors gracefully by converting them to
// net.ErrClosed. The writer handles io.EOF as a normal stream end and uses
// WSConnWriteError for error messages.
//
// This is useful for creating bidirectional JSON message streams over WebSocket.
func WSConnJSONReaderWriter(conn gohttp.Socket) (reader *conc.Reader[gut.StrMap], writer *conc.Writer[conc.Message[gut.StrMap]]) {
	reader = conc.NewReader(func() (out gut.StrMap, err error) {
		_, data, err := conn.ReadMessage()
		var ce *gohttp.CloseError
		if errors.As(err, &ce) && ce.Code != gohttp.CloseCodeGoingAway && ce.Code != gohttp.CloseCodeNoStatus && ce.Code != gohttp.CloseCodeAbnormal {
			err = net.ErrClosed
		}
		if err != nil {
			return nil, err
		}
		err = json.Unmarshal(data, &out)
		return out, err
	})
	writer = conc.NewWriter(func(msg conc.Message[gut.StrMap]) error {
		if msg.Error == io.EOF {
			slog.Debug("stream ended", "component", "grpcutil")
			// do nothing
			// SendJSONResponse(rw, nil, msg.Error)
			return msg.Error
		} else if msg.Error != nil {
			return WSConnWriteError(conn, msg.Error)
		} else {
			return gohttp.WSConnWriteMessage(conn, msg.Value)
		}
	})
	return
}
