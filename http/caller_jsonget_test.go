package http

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The server promises 100 bytes and hangs up before sending them. JSONGet
// used to drop the read error and decode what it had.
func TestJSONGetReportsTruncatedBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			conn.Close()
		}
	}))
	defer srv.Close()
	if _, _, err := JSONGet(srv.URL, nil); err == nil {
		t.Fatal("JSONGet returned no error for a body cut short")
	}
}

// A body that isn't JSON used to reach goutils' JsonDecodeBytes, which calls
// log.Fatal and exits the process.
func TestJSONGetReturnsDecodeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html>not json</html>"))
	}))
	defer srv.Close()
	got, resp, err := JSONGet(srv.URL, nil)
	if err == nil {
		t.Fatalf("JSONGet = %v, want a decode error", got)
	}
	if resp == nil || resp.StatusCode != http.StatusOK {
		t.Errorf("resp = %v, want the 200 response alongside the error", resp)
	}
}

func TestJSONGetDecodesBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	got, _, err := JSONGet(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := got.(map[string]any); !ok || m["ok"] != true {
		t.Errorf("got %v, want map[ok:true]", got)
	}
}
