package httpx

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func fastRetry(attempts int, idempotent bool) Retry {
	return Retry{Attempts: attempts, BaseDelay: time.Millisecond, MaxDelay: 20 * time.Millisecond, Idempotent: idempotent}
}

func getReq(url string) func(ctx context.Context) (*http.Request, error) {
	return func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	}
}

// statusServer answers with the given statuses in order, then repeats the last one.
func statusServer(t *testing.T, hits *atomic.Int32, headers map[string]string, statuses ...int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(hits.Add(1)) - 1
		if i >= len(statuses) {
			i = len(statuses) - 1
		}
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(statuses[i])
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRetriesOn503ThenSucceeds(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, &hits, nil, 503, 503, 200)
	resp, err := Do(context.Background(), srv.Client(), fastRetry(3, false), getReq(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || hits.Load() != 3 {
		t.Fatalf("status %d hits %d, want 200 and 3", resp.StatusCode, hits.Load())
	}
}

func TestReturnsLastResponseWhenAttemptsRunOut(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, &hits, nil, 503)
	resp, err := Do(context.Background(), srv.Client(), fastRetry(2, false), getReq(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 503 || hits.Load() != 2 {
		t.Fatalf("status %d hits %d, want 503 and 2", resp.StatusCode, hits.Load())
	}
}

func TestRetryAfterHonoredAndCapped(t *testing.T) {
	var hits atomic.Int32
	// Retry-After is set only on the first response.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	start := time.Now()
	resp, err := Do(context.Background(), srv.Client(), fastRetry(2, false), getReq(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	elapsed := time.Since(start)
	if resp.StatusCode != 200 || hits.Load() != 2 {
		t.Fatalf("status %d hits %d, want 200 and 2", resp.StatusCode, hits.Load())
	}
	if elapsed < 20*time.Millisecond || elapsed >= time.Second {
		t.Fatalf("elapsed %v, want >= 20ms (capped Retry-After) and < 1s", elapsed)
	}
}

func TestNoRetryOn500WhenNotIdempotent(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, &hits, nil, 500, 200)
	resp, err := Do(context.Background(), srv.Client(), fastRetry(3, false), getReq(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 500 || hits.Load() != 1 {
		t.Fatalf("status %d hits %d, want 500 and 1", resp.StatusCode, hits.Load())
	}
}

func TestRetryOn500WhenIdempotent(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, &hits, nil, 500, 200)
	resp, err := Do(context.Background(), srv.Client(), fastRetry(3, true), getReq(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || hits.Load() != 2 {
		t.Fatalf("status %d hits %d, want 200 and 2", resp.StatusCode, hits.Load())
	}
}

func TestNoRetryOn400(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, &hits, nil, 400, 200)
	resp, err := Do(context.Background(), srv.Client(), fastRetry(3, true), getReq(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 400 || hits.Load() != 1 {
		t.Fatalf("status %d hits %d, want 400 and 1", resp.StatusCode, hits.Load())
	}
}

func TestRetriesDialError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + ln.Addr().String()
	ln.Close()

	var calls int
	newReq := func(ctx context.Context) (*http.Request, error) {
		calls++
		return http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	}
	resp, err := Do(context.Background(), &http.Client{}, fastRetry(3, false), newReq)
	if err == nil {
		resp.Body.Close()
		t.Fatal("want an error from a closed listener")
	}
	if calls != 3 {
		t.Fatalf("newReq called %d times, want 3", calls)
	}
}

func TestTimeoutNotRetriedWhenNotIdempotent(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-time.After(200 * time.Millisecond):
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	client := &http.Client{Timeout: 50 * time.Millisecond}
	resp, err := Do(context.Background(), client, fastRetry(3, false), getReq(srv.URL))
	if err == nil {
		resp.Body.Close()
		t.Fatal("want a timeout error")
	}
	if hits.Load() != 1 {
		t.Fatalf("hits %d, want 1", hits.Load())
	}
}

func TestTimeoutRetriedWhenIdempotent(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			select {
			case <-time.After(200 * time.Millisecond):
			case <-r.Context().Done():
			}
		}
	}))
	defer srv.Close()
	client := &http.Client{Timeout: 50 * time.Millisecond}
	resp, err := Do(context.Background(), client, fastRetry(3, true), getReq(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || hits.Load() != 2 {
		t.Fatalf("status %d hits %d, want 200 and 2", resp.StatusCode, hits.Load())
	}
}

func TestStopsWhenContextCanceled(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, &hits, nil, 503)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := Retry{Attempts: 5, BaseDelay: 5 * time.Second, MaxDelay: 10 * time.Second}
	time.AfterFunc(20*time.Millisecond, cancel)

	done := make(chan error, 1)
	go func() {
		resp, err := Do(ctx, srv.Client(), r, getReq(srv.URL))
		if resp != nil {
			resp.Body.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Do did not return after cancel")
	}
}

func TestZeroAttemptsMeansOne(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, &hits, nil, 503)
	resp, err := Do(context.Background(), srv.Client(), Retry{}, getReq(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if hits.Load() != 1 {
		t.Fatalf("hits %d, want 1", hits.Load())
	}
}
