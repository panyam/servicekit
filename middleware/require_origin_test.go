package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireOrigin(t *testing.T) {
	checker := NewOriginChecker([]string{"localhost", "*.example.com"})
	teapot := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	for _, tc := range []struct {
		name         string
		checker      *OriginChecker
		reject       http.Handler
		origin, host string
		want         int
	}{
		{"listed origin", checker, nil, "https://app.example.com", "api.internal", http.StatusOK},
		{"another site", checker, nil, "https://evil.com", "localhost:8090", http.StatusForbidden},
		{"curl to localhost", checker, nil, "", "localhost:8090", http.StatusOK},
		{"curl to a listed host", checker, nil, "", "app.example.com", http.StatusOK},
		{"DNS rebinding", checker, nil, "", "evil.com:8090", http.StatusForbidden},
		{"sandboxed page", checker, nil, "null", "localhost:8090", http.StatusForbidden},
		{"the caller's refusal", checker, teapot, "https://evil.com", "localhost:8090", http.StatusTeapot},
		{"no checker", nil, nil, "https://evil.com", "evil.com", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reached := false
			h := RequireOrigin(tc.checker, tc.reject)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
			r := httptest.NewRequest(http.MethodPost, "/api", nil)
			r.Host = tc.host
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Errorf("status = %d, want %d", w.Code, tc.want)
			}
			if reached != (tc.want == http.StatusOK) {
				t.Errorf("handler reached = %v with status %d", reached, w.Code)
			}
		})
	}
}

// A browser sends a preflight before a cross-origin JSON call, and it has to
// get an answer rather than the 403.
func TestRequireOriginInsideCORS(t *testing.T) {
	checker := NewOriginChecker([]string{"example.com"})
	h := CORS(checker)(RequireOrigin(checker, nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
	r := httptest.NewRequest(http.MethodOptions, "/api", nil)
	r.Header.Set("Origin", "https://evil.com")
	r.Header.Set("Access-Control-Request-Method", "POST")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("preflight = %d, allow-origin %q; want 204 with none", w.Code, w.Header().Get("Access-Control-Allow-Origin"))
	}
}
