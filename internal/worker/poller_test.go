package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
)

// stub is a PollOncer that counts its calls and tracks how many run at once.
type stub struct {
	calls    atomic.Int64
	inFlight atomic.Int64
	maxSeen  atomic.Int64
	delay    time.Duration
	result   func(n int64) (requests.PollStats, error) // nil: zero stats, no error
}

func (s *stub) PollOnce(ctx context.Context) (requests.PollStats, error) {
	n := s.calls.Add(1)
	cur := s.inFlight.Add(1)
	defer s.inFlight.Add(-1)
	for {
		m := s.maxSeen.Load()
		if cur <= m || s.maxSeen.CompareAndSwap(m, cur) {
			break
		}
	}
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	if s.result != nil {
		return s.result(n)
	}
	return requests.PollStats{}, nil
}

// syncBuffer is a bytes.Buffer safe for concurrent use.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) lines(t *testing.T) []map[string]any {
	t.Helper()
	b.mu.Lock()
	text := b.buf.String()
	b.mu.Unlock()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		out = append(out, m)
	}
	return out
}

func jsonLogger(buf *syncBuffer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// start runs p in a goroutine and returns its cancel and a channel closed when
// Run has returned. The test cleanup cancels and waits.
func start(t *testing.T, p *Poller) (context.CancelFunc, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return cancel, done
}

// waitFor polls cond every few milliseconds until it holds or 5 s pass.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestPollerRunsUntilCanceled(t *testing.T) {
	s := &stub{}
	cancel, done := start(t, New(s, 10*time.Millisecond, nil))
	waitFor(t, "two passes", func() bool { return s.calls.Load() >= 2 })
	cancel()
	waitDone(t, done)
	after := s.calls.Load()
	time.Sleep(50 * time.Millisecond)
	if got := s.calls.Load(); got != after {
		t.Fatalf("PollOnce called %d more times after Run returned", got-after)
	}
}

func TestPollerContinuesAfterError(t *testing.T) {
	s := &stub{result: func(n int64) (requests.PollStats, error) {
		if n == 1 {
			return requests.PollStats{}, errors.New("store down")
		}
		return requests.PollStats{}, nil
	}}
	logs := &syncBuffer{}
	start(t, New(s, 10*time.Millisecond, jsonLogger(logs)))
	waitFor(t, "a second pass after the error", func() bool { return s.calls.Load() >= 2 })

	var found bool
	for _, l := range logs.lines(t) {
		if l["level"] == "ERROR" && strings.Contains(l["err"].(string), "store down") {
			found = true
		}
	}
	if !found {
		t.Errorf("the error was not logged at error level: %v", logs.lines(t))
	}
}

func TestPollerFirstPassAtOnce(t *testing.T) {
	s := &stub{}
	start(t, New(s, time.Hour, nil))
	waitFor(t, "the first pass", func() bool { return s.calls.Load() >= 1 })
}

func TestPollerPassesDoNotOverlap(t *testing.T) {
	s := &stub{delay: 20 * time.Millisecond}
	start(t, New(s, time.Millisecond, nil))
	waitFor(t, "four passes", func() bool { return s.calls.Load() >= 4 })
	if m := s.maxSeen.Load(); m != 1 {
		t.Fatalf("%d passes ran at once, want 1", m)
	}
}

func TestPollerNonPositiveIntervalMeansFiveSeconds(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second} {
		if p := New(&stub{}, d, nil); p.interval != 5*time.Second {
			t.Errorf("New(interval %v).interval = %v, want 5s", d, p.interval)
		}
	}
}

func TestPollerNewPanicsOnNilService(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("New(nil, ...) did not panic")
		}
	}()
	New(nil, time.Second, nil)
}

func TestPollerLogsPassCounts(t *testing.T) {
	s := &stub{result: func(n int64) (requests.PollStats, error) {
		switch n {
		case 1:
			return requests.PollStats{Started: 1, Finished: 2, Failed: 3, JiraSynced: 4}, nil
		case 2:
			return requests.PollStats{Errors: 1}, nil
		}
		return requests.PollStats{}, nil
	}}
	logs := &syncBuffer{}
	start(t, New(s, time.Millisecond, jsonLogger(logs)))
	waitFor(t, "five passes", func() bool { return s.calls.Load() >= 5 })

	var passes []map[string]any
	waitFor(t, "two pass lines", func() bool {
		passes = passes[:0]
		for _, l := range logs.lines(t) {
			if l["msg"] == "poll pass" {
				passes = append(passes, l)
			}
		}
		return len(passes) >= 2
	})
	if len(passes) != 2 {
		t.Fatalf("got %d poll pass lines, want 2 (passes with all-zero counts log nothing): %v", len(passes), passes)
	}
	first, second := passes[0], passes[1]
	if first["level"] != "INFO" || first["started"] != float64(1) || first["finished"] != float64(2) ||
		first["failed"] != float64(3) || first["jiraSynced"] != float64(4) || first["errors"] != float64(0) {
		t.Errorf("first pass line = %v", first)
	}
	if second["level"] != "WARN" || second["errors"] != float64(1) {
		t.Errorf("second pass line = %v, want level WARN with errors 1", second)
	}
}

func TestPollerNoErrorLogAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &stub{result: func(n int64) (requests.PollStats, error) {
		cancel()
		return requests.PollStats{}, context.Canceled
	}}
	logs := &syncBuffer{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		New(s, time.Millisecond, jsonLogger(logs)).Run(ctx)
	}()
	waitDone(t, done)
	if lines := logs.lines(t); len(lines) != 0 {
		t.Fatalf("logged after ctx was done: %v", lines)
	}
}
