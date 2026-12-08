package requests_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/store/memstore"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/testclock"
)

var errFake = errors.New("fake: unavailable")

type createCall struct{ RequestTypeID, Summary, Description string }

type commentCall struct{ Key, Body string }

type transitionCall struct{ Key, Name string }

// fakeTickets is a Ticketing that records every call. failCreate and
// failComment make the next N calls of that kind fail; a transition whose
// name is in transitionMissing fails as if the request type lacked it.
type fakeTickets struct {
	mu                sync.Mutex
	next              int
	creates           []createCall
	comments          []commentCall
	transitions       []transitionCall
	failCreate        int
	failComment       int
	transitionMissing map[string]bool
}

var _ requests.Ticketing = (*fakeTickets)(nil)

func (f *fakeTickets) CreateTicket(_ context.Context, requestTypeID, summary, description string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates = append(f.creates, createCall{requestTypeID, summary, description})
	if f.failCreate > 0 {
		f.failCreate--
		return "", errFake
	}
	f.next++
	return "NW-" + strconv.Itoa(f.next), nil
}

func (f *fakeTickets) Comment(_ context.Context, key, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = append(f.comments, commentCall{key, body})
	if f.failComment > 0 {
		f.failComment--
		return errFake
	}
	return nil
}

func (f *fakeTickets) Transition(_ context.Context, key, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.transitions = append(f.transitions, transitionCall{key, name})
	if f.transitionMissing[name] {
		return fmt.Errorf("fake: transition %q not found for %s", name, key)
	}
	return nil
}

func (f *fakeTickets) setFailCreate(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failCreate = n
}

func (f *fakeTickets) createCalls() []createCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]createCall(nil), f.creates...)
}

func (f *fakeTickets) commentCalls() []commentCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]commentCall(nil), f.comments...)
}

func (f *fakeTickets) transitionCalls() []transitionCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]transitionCall(nil), f.transitions...)
}

type runCall struct {
	JobID   string
	Options map[string]string
}

// fakeRunner is a Runner that records RunJob calls and returns execution ids
// "1", "2", .... statuses scripts the answers of ExecutionStatus per
// execution id: each call takes the next one and the last one repeats.
type fakeRunner struct {
	mu       sync.Mutex
	next     int
	runs     []runCall
	statuses map[string][]string
	failRun  error
}

var _ requests.Runner = (*fakeRunner)(nil)

func (f *fakeRunner) RunJob(_ context.Context, jobID string, options map[string]string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	opts := make(map[string]string, len(options))
	for k, v := range options {
		opts[k] = v
	}
	f.runs = append(f.runs, runCall{jobID, opts})
	if f.failRun != nil {
		return "", f.failRun
	}
	f.next++
	return strconv.Itoa(f.next), nil
}

func (f *fakeRunner) ExecutionStatus(_ context.Context, execID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.statuses[execID]
	if len(list) == 0 {
		return "", fmt.Errorf("fake: no status scripted for execution %s", execID)
	}
	st := list[0]
	if len(list) > 1 {
		f.statuses[execID] = list[1:]
	}
	return st, nil
}

func (f *fakeRunner) runCalls() []runCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]runCall(nil), f.runs...)
}

var (
	alice = auth.Principal{Subject: "u-alice", Name: "Alice Petrova", Email: "alice@northwind.example"}
	bob   = auth.Principal{Subject: "u-bob", Name: "Bob Ivanov", Email: "bob@northwind.example", Groups: []string{auth.GroupApprovers}}
	carol = auth.Principal{Subject: "u-carol", Name: "Carol Dimitrova", Email: "carol@northwind.example", Groups: []string{auth.GroupAdmins}}
)

var testStart = time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

func loadCatalog(t *testing.T) *catalog.Catalog {
	t.Helper()
	c, err := catalog.Load("../../catalog/catalog.json")
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	return c
}

// newTestService wires a Service over a memstore and the fakes. The store and
// the service share one testclock set to 2026-12-08T09:00:00Z, and request ids
// are r1, r2, .... Log is left nil on purpose: the service must cope.
func newTestService(t *testing.T) (*requests.Service, *memstore.Store, *fakeTickets, *fakeRunner, *testclock.Clock) {
	t.Helper()
	clock := testclock.New(testStart)
	store := memstore.New(clock.Now)
	tickets := &fakeTickets{}
	runner := &fakeRunner{statuses: map[string][]string{}}
	var mu sync.Mutex
	n := 0
	svc, err := requests.NewService(requests.Deps{
		Store:   store,
		Catalog: loadCatalog(t),
		Tickets: tickets,
		Runner:  runner,
		Now:     clock.Now,
		NewID: func() string {
			mu.Lock()
			defer mu.Unlock()
			n++
			return "r" + strconv.Itoa(n)
		},
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc, store, tickets, runner, clock
}
