// Package storetest holds the contract tests every requests.Store must pass.
// The in-memory store runs them now; the DynamoDB store will run them too.
package storetest

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/testclock"
)

var t0 = time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

// Run executes the shared Store contract against stores built by newStore.
// The store must read time from the now function it is given.
func Run(t *testing.T, newStore func(t *testing.T, now func() time.Time) requests.Store) {
	t.Helper()
	cases := []struct {
		name string
		fn   func(t *testing.T, s requests.Store, clk *testclock.Clock)
	}{
		{"CreateAndGet", createAndGet},
		{"CreateKeepsSuppliedID", createKeepsSuppliedID},
		{"CreateDuplicateIDConflict", createDuplicateIDConflict},
		{"GetMissing", getMissing},
		{"IdempotentCreateReturnsFirst", idempotentCreateReturnsFirst},
		{"IdempotencyScopedPerUser", idempotencyScopedPerUser},
		{"IdempotencyExpiresAfter24h", idempotencyExpires},
		{"EmptyIdempotencyKeyAlwaysCreates", emptyIdempotencyKey},
		{"TransitionHappyPath", transitionHappyPath},
		{"TransitionSetsFinishedAt", transitionSetsFinishedAt},
		{"TransitionWrongFromConflict", transitionWrongFromConflict},
		{"TransitionInvalidEdge", transitionInvalidEdge},
		{"ConcurrentTransitionOnlyOneWins", concurrentTransition},
		{"ModifyRejectsStatusChange", modifyRejectsStatusChange},
		{"ReturnedCopiesAreIsolated", returnedCopiesAreIsolated},
		{"ListOrdering", listOrdering},
		{"JiraPendingFilter", jiraPendingFilter},
		{"EventsSeqAndRecent", eventsSeqAndRecent},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clk := testclock.New(t0)
			c.fn(t, newStore(t, clk.Now), clk)
		})
	}
}

func newReq(sub string) requests.Request {
	return requests.Request{
		CatalogItemID: "item",
		Title:         "Title",
		Fields:        map[string]any{"env": "prod", "count": float64(2)},
		RequesterSub:  sub,
		RequesterName: "Name " + sub,
		Status:        requests.StatusSubmitted,
	}
}

func mustCreate(t *testing.T, s requests.Store, sub, key string) requests.Request {
	t.Helper()
	r, created, err := s.Create(context.Background(), newReq(sub), key)
	if err != nil || !created {
		t.Fatalf("Create(%s, %q) = created %v, err %v", sub, key, created, err)
	}
	return r
}

// inStatus creates a request and walks it to the wanted status.
func inStatus(t *testing.T, s requests.Store, clk *testclock.Clock, want requests.Status) requests.Request {
	t.Helper()
	r := mustCreate(t, s, "u-alice", "")
	path := map[requests.Status][]requests.Status{
		requests.StatusSubmitted:       nil,
		requests.StatusPendingApproval: {requests.StatusPendingApproval},
		requests.StatusApproved:        {requests.StatusApproved},
		requests.StatusRunning:         {requests.StatusApproved, requests.StatusRunning},
	}[want]
	cur := requests.StatusSubmitted
	for _, next := range path {
		var err error
		r, err = s.Transition(context.Background(), r.ID, cur, next, clk.Now(), nil)
		if err != nil {
			t.Fatalf("setup transition %s->%s: %v", cur, next, err)
		}
		cur = next
	}
	return r
}

func createAndGet(t *testing.T, s requests.Store, clk *testclock.Clock) {
	ctx := context.Background()
	created, ok, err := s.Create(ctx, newReq("u-alice"), "k1")
	if err != nil || !ok {
		t.Fatalf("Create: created %v, err %v", ok, err)
	}
	if created.ID == "" || created.Version != 1 || !created.CreatedAt.Equal(t0) || !created.UpdatedAt.Equal(t0) || created.IdempotencyKey != "k1" {
		t.Fatalf("unexpected created request: %+v", created)
	}
	got, err := s.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !reflect.DeepEqual(got, created) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", got, created)
	}
}

func createKeepsSuppliedID(t *testing.T, s requests.Store, clk *testclock.Clock) {
	ctx := context.Background()
	in := newReq("u-alice")
	in.ID = "r1"
	created, ok, err := s.Create(ctx, in, "")
	if err != nil || !ok {
		t.Fatalf("Create: created %v, err %v", ok, err)
	}
	if created.ID != "r1" {
		t.Fatalf("returned ID = %q, want r1", created.ID)
	}
	got, err := s.Get(ctx, "r1")
	if err != nil || !reflect.DeepEqual(got, created) {
		t.Fatalf("Get(r1) = %+v, err %v; want %+v", got, err, created)
	}
}

func createDuplicateIDConflict(t *testing.T, s requests.Store, clk *testclock.Clock) {
	ctx := context.Background()
	in := newReq("u-alice")
	in.ID = "r1"
	first, _, err := s.Create(ctx, in, "")
	if err != nil {
		t.Fatal(err)
	}
	dup := newReq("u-bob")
	dup.ID = "r1"
	dup.Title = "other"
	if _, created, err := s.Create(ctx, dup, ""); !errors.Is(err, requests.ErrConflict) || created {
		t.Fatalf("duplicate ID: created %v, err %v; want ErrConflict", created, err)
	}
	got, _ := s.Get(ctx, "r1")
	if !reflect.DeepEqual(got, first) {
		t.Fatalf("first request changed:\n got %+v\nwant %+v", got, first)
	}
	all, _ := s.ListAll(ctx)
	if len(all) != 1 {
		t.Fatalf("ListAll = %d requests, want 1", len(all))
	}
}

func getMissing(t *testing.T, s requests.Store, clk *testclock.Clock) {
	if _, err := s.Get(context.Background(), "nope"); !errors.Is(err, requests.ErrNotFound) {
		t.Fatalf("Get missing: err = %v, want ErrNotFound", err)
	}
}

func idempotentCreateReturnsFirst(t *testing.T, s requests.Store, clk *testclock.Clock) {
	ctx := context.Background()
	first, created, err := s.Create(ctx, newReq("u-alice"), "same")
	if err != nil || !created {
		t.Fatalf("first Create: created %v, err %v", created, err)
	}
	clk.Advance(time.Minute)
	second := newReq("u-alice")
	second.Title = "different title"
	replay, created, err := s.Create(ctx, second, "same")
	if err != nil || created {
		t.Fatalf("replay Create: created %v, err %v", created, err)
	}
	if !reflect.DeepEqual(replay, first) {
		t.Fatalf("replay should return the first request unchanged:\n got %+v\nwant %+v", replay, first)
	}
	all, err := s.ListAll(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("ListAll = %d requests, err %v; want 1", len(all), err)
	}
}

// Review Focus 4: the same key from two users must not collide.
func idempotencyScopedPerUser(t *testing.T, s requests.Store, clk *testclock.Clock) {
	ctx := context.Background()
	a, createdA, errA := s.Create(ctx, newReq("u-alice"), "shared-key")
	b, createdB, errB := s.Create(ctx, newReq("u-bob"), "shared-key")
	if errA != nil || errB != nil {
		t.Fatalf("Create errors: %v, %v", errA, errB)
	}
	if !createdA || !createdB {
		t.Fatalf("both creates must report created: alice %v, bob %v", createdA, createdB)
	}
	if a.ID == b.ID {
		t.Fatalf("alice and bob got the same request %s", a.ID)
	}
	if b.RequesterSub != "u-bob" {
		t.Fatalf("bob's request belongs to %q", b.RequesterSub)
	}

	// Colons in sub or key must not make different (sub, key) pairs collide.
	c, createdC, errC := s.Create(ctx, newReq("a:b"), "c")
	d, createdD, errD := s.Create(ctx, newReq("a"), "b:c")
	if errC != nil || errD != nil || !createdC || !createdD {
		t.Fatalf("colon pair: created %v/%v, errors %v/%v", createdC, createdD, errC, errD)
	}
	if c.ID == d.ID || d.RequesterSub != "a" {
		t.Fatalf("(a:b, c) and (a, b:c) collided: %s vs %s (requester %q)", c.ID, d.ID, d.RequesterSub)
	}
}

func idempotencyExpires(t *testing.T, s requests.Store, clk *testclock.Clock) {
	ctx := context.Background()
	first := mustCreate(t, s, "u-alice", "k")
	clk.Advance(requests.IdempotencyTTL + time.Second)
	second, created, err := s.Create(ctx, newReq("u-alice"), "k")
	if err != nil || !created {
		t.Fatalf("Create after TTL: created %v, err %v", created, err)
	}
	if second.ID == first.ID {
		t.Fatalf("expired key must create a new request, got the same ID %s", second.ID)
	}
}

func emptyIdempotencyKey(t *testing.T, s requests.Store, clk *testclock.Clock) {
	a := mustCreate(t, s, "u-alice", "")
	b := mustCreate(t, s, "u-alice", "")
	if a.ID == b.ID {
		t.Fatalf("empty key must always create a new request, got %s twice", a.ID)
	}
}

func transitionHappyPath(t *testing.T, s requests.Store, clk *testclock.Clock) {
	r := inStatus(t, s, clk, requests.StatusApproved)
	clk.Advance(time.Minute)
	at := clk.Now()
	got, err := s.Transition(context.Background(), r.ID, requests.StatusApproved, requests.StatusRunning, at, func(r *requests.Request) {
		r.StartedAt = at
	})
	if err != nil {
		t.Fatalf("Transition: %v", err)
	}
	if got.Status != requests.StatusRunning || !got.UpdatedAt.Equal(at) || got.Version != r.Version+1 || !got.StartedAt.Equal(at) {
		t.Fatalf("unexpected result: %+v (before: version %d)", got, r.Version)
	}
	if !got.FinishedAt.IsZero() {
		t.Fatalf("FinishedAt set on a non-final status: %v", got.FinishedAt)
	}
	stored, _ := s.Get(context.Background(), r.ID)
	if !reflect.DeepEqual(stored, got) {
		t.Fatalf("stored differs from returned:\n got %+v\nwant %+v", stored, got)
	}
}

func transitionSetsFinishedAt(t *testing.T, s requests.Store, clk *testclock.Clock) {
	r := inStatus(t, s, clk, requests.StatusRunning)
	clk.Advance(time.Hour)
	at := clk.Now()
	got, err := s.Transition(context.Background(), r.ID, requests.StatusRunning, requests.StatusFailed, at, nil)
	if err != nil {
		t.Fatalf("Transition: %v", err)
	}
	if !got.FinishedAt.Equal(at) {
		t.Fatalf("FinishedAt = %v, want %v", got.FinishedAt, at)
	}
}

func transitionWrongFromConflict(t *testing.T, s requests.Store, clk *testclock.Clock) {
	r := inStatus(t, s, clk, requests.StatusPendingApproval)
	called := false
	_, err := s.Transition(context.Background(), r.ID, requests.StatusApproved, requests.StatusRunning, clk.Now(), func(*requests.Request) { called = true })
	if !errors.Is(err, requests.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if called {
		t.Fatal("mutate must not run on a conflict")
	}
	after, _ := s.Get(context.Background(), r.ID)
	if !reflect.DeepEqual(after, r) {
		t.Fatalf("request changed after a conflict:\n got %+v\nwant %+v", after, r)
	}
}

func transitionInvalidEdge(t *testing.T, s requests.Store, clk *testclock.Clock) {
	r := mustCreate(t, s, "u-alice", "")
	_, err := s.Transition(context.Background(), r.ID, requests.StatusSubmitted, requests.StatusSucceeded, clk.Now(), nil)
	if !errors.Is(err, requests.ErrInvalidTransition) {
		t.Fatalf("err = %v, want ErrInvalidTransition", err)
	}
	_, err = s.Transition(context.Background(), "missing", requests.StatusApproved, requests.StatusRunning, clk.Now(), nil)
	if !errors.Is(err, requests.ErrNotFound) {
		t.Fatalf("missing id: err = %v, want ErrNotFound", err)
	}
}

func concurrentTransition(t *testing.T, s requests.Store, clk *testclock.Clock) {
	r := inStatus(t, s, clk, requests.StatusApproved)
	const n = 10
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = s.Transition(context.Background(), r.ID, requests.StatusApproved, requests.StatusRunning, clk.Now(), nil)
		}()
	}
	wg.Wait()
	wins, conflicts := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, requests.ErrConflict):
			conflicts++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 || conflicts != n-1 {
		t.Fatalf("wins = %d, conflicts = %d; want 1 and %d", wins, conflicts, n-1)
	}
}

func modifyRejectsStatusChange(t *testing.T, s requests.Store, clk *testclock.Clock) {
	ctx := context.Background()
	r := mustCreate(t, s, "u-alice", "")
	_, err := s.Modify(ctx, r.ID, func(r *requests.Request) {
		r.Status = requests.StatusApproved
		r.JiraKey = "SHOULD-NOT-STICK"
	})
	if !errors.Is(err, requests.ErrStatusChange) {
		t.Fatalf("err = %v, want ErrStatusChange", err)
	}
	after, _ := s.Get(ctx, r.ID)
	if !reflect.DeepEqual(after, r) {
		t.Fatalf("stored request changed:\n got %+v\nwant %+v", after, r)
	}

	got, err := s.Modify(ctx, r.ID, func(r *requests.Request) { r.JiraKey = "OPS-1" })
	if err != nil || got.JiraKey != "OPS-1" || got.Version != r.Version+1 {
		t.Fatalf("plain Modify: %+v, err %v", got, err)
	}
	if _, err := s.Modify(ctx, r.ID, nil); err != nil {
		t.Fatalf("Modify with nil mutate: %v", err)
	}
	if _, err := s.Modify(ctx, "missing", nil); !errors.Is(err, requests.ErrNotFound) {
		t.Fatalf("Modify missing: err = %v, want ErrNotFound", err)
	}
}

func returnedCopiesAreIsolated(t *testing.T, s requests.Store, clk *testclock.Clock) {
	ctx := context.Background()
	in := newReq("u-alice")
	in.JiraOutbox = []requests.JiraOp{{Kind: "comment", Body: "hello"}}
	r, _, err := s.Create(ctx, in, "")
	if err != nil {
		t.Fatal(err)
	}
	// Editing the input after Create, and the returned value, must not leak in.
	in.Fields["env"] = "hacked-input"
	in.JiraOutbox[0].Body = "hacked-input"
	r.Fields["env"] = "hacked-returned"
	r.JiraOutbox[0].Body = "hacked-returned"
	got, _ := s.Get(ctx, r.ID)
	if got.Fields["env"] != "prod" || got.JiraOutbox[0].Body != "hello" {
		t.Fatalf("store state was changed through a copy: %+v", got)
	}
	got.Fields["env"] = "hacked-get"
	got.JiraOutbox[0].Body = "hacked-get"
	again, _ := s.Get(ctx, r.ID)
	if again.Fields["env"] != "prod" || again.JiraOutbox[0].Body != "hello" {
		t.Fatalf("store state was changed through Get: %+v", again)
	}
}

func listOrdering(t *testing.T, s requests.Store, clk *testclock.Clock) {
	ctx := context.Background()
	// a and b are created at the same instant: creation order breaks the tie.
	a := mustCreate(t, s, "u-alice", "")
	b := mustCreate(t, s, "u-alice", "")
	clk.Advance(time.Minute)
	c := mustCreate(t, s, "u-bob", "")
	clk.Advance(time.Minute)
	d := mustCreate(t, s, "u-alice", "")
	if _, err := s.Transition(ctx, a.ID, requests.StatusSubmitted, requests.StatusApproved, clk.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, c.ID, requests.StatusSubmitted, requests.StatusApproved, clk.Now(), nil); err != nil {
		t.Fatal(err)
	}

	ids := func(rs []requests.Request, err error) []string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(rs))
		for i, r := range rs {
			out[i] = r.ID
		}
		return out
	}
	check := func(label string, got, want []string) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", label, got, want)
		}
	}
	check("ListByRequester(alice)", ids(s.ListByRequester(ctx, "u-alice")), []string{d.ID, b.ID, a.ID})
	check("ListAll", ids(s.ListAll(ctx)), []string{d.ID, c.ID, b.ID, a.ID})
	check("ListByStatus(approved)", ids(s.ListByStatus(ctx, requests.StatusApproved)), []string{a.ID, c.ID})
	check("ListByStatus(submitted)", ids(s.ListByStatus(ctx, requests.StatusSubmitted)), []string{b.ID, d.ID})
	check("ListByRequester(nobody)", ids(s.ListByRequester(ctx, "u-nobody")), []string{})
}

func jiraPendingFilter(t *testing.T, s requests.Store, clk *testclock.Clock) {
	ctx := context.Background()
	noKey := mustCreate(t, s, "u-alice", "")
	synced := mustCreate(t, s, "u-alice", "")
	queued := mustCreate(t, s, "u-alice", "")
	future := clk.Now().Add(10 * time.Minute)
	if _, err := s.Modify(ctx, synced.ID, func(r *requests.Request) { r.JiraKey = "OPS-1" }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Modify(ctx, queued.ID, func(r *requests.Request) {
		r.JiraKey = "OPS-2"
		r.JiraOutbox = []requests.JiraOp{{Kind: "comment", Body: "x"}}
		r.JiraNextAttempt = future
	}); err != nil {
		t.Fatal(err)
	}

	pending := func(at time.Time) map[string]bool {
		t.Helper()
		rs, err := s.ListJiraPending(ctx, at)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, r := range rs {
			out[r.ID] = true
		}
		return out
	}
	got := pending(clk.Now())
	if !got[noKey.ID] || got[synced.ID] || got[queued.ID] || len(got) != 1 {
		t.Fatalf("now: pending = %v, want only the request without a Jira key", got)
	}
	clk.Advance(10 * time.Minute)
	got = pending(clk.Now())
	if !got[noKey.ID] || got[synced.ID] || !got[queued.ID] || len(got) != 2 {
		t.Fatalf("after NextAttempt: pending = %v, want noKey and queued", got)
	}
}

func eventsSeqAndRecent(t *testing.T, s requests.Store, clk *testclock.Clock) {
	ctx := context.Background()
	r1 := mustCreate(t, s, "u-alice", "")
	r2 := mustCreate(t, s, "u-bob", "")
	add := func(id, action string) requests.Event {
		t.Helper()
		clk.Advance(time.Second)
		e, err := s.AppendEvent(ctx, requests.Event{
			RequestID: id, At: clk.Now(), ActorSub: "u-alice", ActorName: "Alice",
			Action: action, From: requests.StatusSubmitted, To: requests.StatusApproved, Comment: "c", Detail: "d",
		})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e1 := add(r1.ID, "a1")
	e2 := add(r1.ID, "a2")
	e3 := add(r2.ID, "b1")
	e4 := add(r1.ID, "a3")
	if e1.Seq != 1 || e2.Seq != 2 || e3.Seq != 1 || e4.Seq != 3 {
		t.Fatalf("Seq = %d,%d,%d,%d; want 1,2,1,3", e1.Seq, e2.Seq, e3.Seq, e4.Seq)
	}
	got, err := s.Events(ctx, r1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []requests.Event{e1, e2, e4}) {
		t.Fatalf("Events(r1) = %+v", got)
	}
	recent, err := s.RecentEvents(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(recent, []requests.Event{e4, e3}) {
		t.Fatalf("RecentEvents(2) = %+v, want the newest two [a3, b1]", recent)
	}
	none, err := s.Events(ctx, "missing")
	if err != nil || len(none) != 0 {
		t.Fatalf("Events(missing) = %v, err %v; want empty", none, err)
	}
}
