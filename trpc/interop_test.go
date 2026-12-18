package trpc

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gohttp "github.com/panyam/servicekit/http"
)

type fixtureSession struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
}

type renameIn struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

// fixtureRouter serves the procedures interop/client.test.mjs calls. name
// is "A" or "B", and last records which server ran the latest subscription.
func fixtureRouter(name string, h *hub, last *atomic.Value) *Router {
	r := NewRouter(WithTransformer(SuperJSON))
	Query(r, "get-session", func(_ context.Context, in getIn) (fixtureSession, error) {
		if in.ID == "missing" {
			return fixtureSession{}, NewError(NotFound, "no session").WithData(map[string]any{"sessionId": in.ID})
		}
		return fixtureSession{ID: in.ID, CreatedAt: at}, nil
	})
	Mutation(r, "rename", func(_ context.Context, in renameIn) (renameIn, error) { return in, nil })
	Query(r, "whoami", func(ctx context.Context, _ struct{}) (map[string]string, error) {
		return map[string]string{"auth": Headers(ctx).Get("Authorization"), "token": ConnectionParams(ctx)["token"]}, nil
	})
	Subscription(r, "events", func(ctx context.Context, in streamIn, s *Sink[tick]) error {
		last.Store(name)
		ch, stop := h.listen()
		defer stop()
		if err := s.Live(); err != nil {
			return err
		}
		for {
			select {
			case ev := <-ch:
				if err := s.SendTracked("e"+itoa(ev.N), ev); err != nil {
					return err
				}
			case <-ctx.Done():
				return nil
			}
		}
	}, WithResume(h.store, func(in streamIn) string { return in.Stream }))
	Subscription(r, "fails", func(ctx context.Context, _ struct{}, s *Sink[tick]) error {
		return NewError(NotFound, "no stream")
	})
	return r
}

type fixtureServer struct {
	url    string
	cancel context.CancelFunc
	served chan error
}

func startFixture(t *testing.T, r *Router) *fixtureServer {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f := &fixtureServer{url: "http://" + ln.Addr().String(), cancel: cancel, served: make(chan error, 1)}
	go func() {
		f.served <- gohttp.ListenAndServeGraceful(&http.Server{Handler: r.Handler("/trpc")},
			gohttp.WithListener(ln), gohttp.WithContext(ctx), gohttp.WithDrainTimeout(time.Second),
			gohttp.WithOnShutdown(func() { r.Drain(2 * time.Second) }))
	}()
	t.Cleanup(func() {
		cancel()
		<-f.served
	})
	return f
}

// TestInterop runs interop/client.test.mjs, the real @trpc/client at the
// versions pinned in interop/package.json, against two Go servers that
// share an event store. CI sets TRPC_INTEROP=1 after `pnpm install`, which
// makes a missing install fail instead of skipping.
func TestInterop(t *testing.T) {
	dir := "interop"
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "@trpc", "client")); err != nil {
		if os.Getenv("TRPC_INTEROP") == "1" {
			t.Fatalf("TRPC_INTEROP=1 but %s has no node_modules: run pnpm install --frozen-lockfile there", dir)
		}
		t.Skip("interop suite not installed: run pnpm install in trpc/interop, or set TRPC_INTEROP=1 to require it")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node is not on PATH")
	}

	h := newHub()
	var last atomic.Value
	last.Store("")
	routerA := fixtureRouter("A", h, &last)
	a := startFixture(t, routerA)
	b := startFixture(t, fixtureRouter("B", h, &last))

	var mu sync.Mutex
	current := a.url
	ctl := http.NewServeMux()
	ctl.HandleFunc("GET /current", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Write([]byte("ws" + strings.TrimPrefix(current, "http") + "/trpc"))
	})
	ctl.HandleFunc("POST /publish", func(w http.ResponseWriter, req *http.Request) {
		n, _ := strconv.Atoi(req.URL.Query().Get("n"))
		h.publish("s", n)
	})
	ctl.HandleFunc("POST /restart", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		current = b.url
		mu.Unlock()
		a.cancel()
		if err := <-a.served; err != nil {
			t.Errorf("server A shutdown: %v", err)
		}
		a.served <- nil // for Cleanup
		h.publish("s", 4)
		w.Write([]byte("B"))
	})
	ctl.HandleFunc("GET /old-conns", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(strconv.Itoa(routerA.openConns())))
	})
	ctl.HandleFunc("GET /last-subscriber", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(last.Load().(string)))
	})
	ctlLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctlSrv := &http.Server{Handler: ctl}
	go ctlSrv.Serve(ctlLn)
	defer ctlSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--test", "--test-reporter=spec", "client.test.mjs")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TRPC_URL="+a.url, "TRPC_CONTROL=http://"+ctlLn.Addr().String())
	out, err := cmd.CombinedOutput()
	t.Logf("node --test:\n%s", out)
	if err != nil {
		t.Fatalf("interop suite failed: %v", err)
	}
}
