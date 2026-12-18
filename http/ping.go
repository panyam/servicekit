package http

import (
	"crypto/tls"
	"log/slog"
	"net/http"
	"time"
)

var urlPingHttpClient *http.Client

func init() {
	if urlPingHttpClient == nil {
		transport := &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true,
			},
			MaxIdleConns:        10,
			MaxIdleConnsPerHost: 5,
		}
		urlPingHttpClient = &http.Client{
			Timeout:   10 * time.Second,
			Transport: transport,
		}
	}
}

// A simple utility that waits for a url to return a successful response
// before proceeding.  This can be used for things like waiting for a database
// or another service to become available before performing other activities.
type URLWaiter struct {
	Method             string
	Url                string
	Headers            map[string]string
	Payload            map[string]any
	DelayBetweenChecks time.Duration

	// Func versions of above so we can do something dynamcially on each iteration
	RequestFunc  func(iter int, prevError error) (*http.Request, error)
	ValidateFunc func(req *http.Request, resp *http.Response) error

	// Logger receives each attempt: failures and the final success at info
	// level, so a waiting startup shows progress. Nil means slog.Default().
	Logger *slog.Logger
}

// Runs the "waiter".
//
// Returns a tuple of:
//
//		success - whether the waited-upon eventually became active.
//		iter    - How many iterations where run before a success/failure
//	 	err     - Error encountered if the "wait" was a failure
func (u *URLWaiter) Run() (success bool, iter int, err error) {
	var req *http.Request
	var resp any
	if u.Method == "" {
		u.Method = "GET"
	}
	if u.DelayBetweenChecks <= 0 {
		u.DelayBetweenChecks = time.Second * 10
	}
	logger := orDefault(u.Logger).With("component", "urlwaiter", "url", u.Url)
	for iter = 0; ; iter += 1 {
		if u.RequestFunc != nil {
			req, err = u.RequestFunc(iter, err)
			if req == nil {
				logger.Debug("RequestFunc returned no request, giving up", "iter", iter, "err", err)
				return false, iter, err
			}
		} else {
			req, err = NewJSONRequest(u.Method, u.Url, u.Payload)
			if err == nil && u.Headers != nil {
				for k, v := range u.Headers {
					req.Header.Set(k, v)
				}
			}
		}
		if err != nil {
			logger.Debug("could not create request", "iter", iter, "err", err)
			return false, iter, err
		}
		resp, err = Call[any](req.Context(), req, WithClient(urlPingHttpClient))
		if err != nil {
			logger.Info("not ready, will retry", "iter", iter, "err", err)
		} else {
			logger.Info("ready", "iter", iter, "resp", resp)
			return
		}
		time.Sleep(u.DelayBetweenChecks)
	}
}
