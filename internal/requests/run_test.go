package requests_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/store/memstore"
)

const restartJob = "00000000-0000-4000-8000-000000000002"

func poll(t *testing.T, svc *requests.Service) requests.PollStats {
	t.Helper()
	st, err := svc.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce: %v", err)
	}
	return st
}

func load(t *testing.T, store *memstore.Store, id string) requests.Request {
	t.Helper()
	r, err := store.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", id, err)
	}
	return r
}

func lastEvent(t *testing.T, store *memstore.Store, id string) requests.Event {
	t.Helper()
	evs, err := store.Events(context.Background(), id)
	if err != nil || len(evs) == 0 {
		t.Fatalf("Events(%s) = %v, %v", id, evs, err)
	}
	return evs[len(evs)-1]
}

// insert stores r directly, as a crash or another instance would leave it.
func insert(t *testing.T, store *memstore.Store, r requests.Request) {
	t.Helper()
	if r.CatalogItemID == "" {
		r.CatalogItemID = "restart-service"
	}
	if r.Fields == nil {
		r.Fields = stagingRestart()
	}
	if r.RequesterSub == "" {
		r.RequesterSub, r.RequesterName = alice.Subject, alice.Name
	}
	if _, _, err := store.Create(context.Background(), r, ""); err != nil {
		t.Fatalf("store.Create: %v", err)
	}
}

// startStaging submits an auto-approved staging restart, which starts its run.
func startStaging(t *testing.T, svc *requests.Service) requests.Request {
	t.Helper()
	r := submit(t, svc, alice, "restart-service", stagingRestart())
	if r.Status != requests.StatusRunning {
		t.Fatalf("status = %s, want running", r.Status)
	}
	return r
}

func TestSubmitStagingRestartStartsRun(t *testing.T) {
	svc, _, _, runner, _ := newTestService(t)
	r := startStaging(t, svc)
	if r.RundeckExecID != "1" || r.RundeckStatus != "running" {
		t.Fatalf("exec id %q status %q, want 1 running", r.RundeckExecID, r.RundeckStatus)
	}
	if !r.StartedAt.Equal(testStart) {
		t.Fatalf("StartedAt = %v, want %v", r.StartedAt, testStart)
	}
	runs := runner.runCalls()
	want := map[string]string{"service": "checkout-api", "environment": "staging", "reason": "Pods keep crashing", "request_id": "r1"}
	if len(runs) != 1 || runs[0].JobID != restartJob || !reflect.DeepEqual(runs[0].Options, want) {
		t.Fatalf("runs = %+v", runs)
	}
	evs := events(t, svc, alice, r.ID)
	started := evs[len(evs)-1]
	if started.Action != "run_started" || started.ActorSub != "system" || started.Detail != "" ||
		started.From != requests.StatusApproved || started.To != requests.StatusRunning || !started.At.Equal(r.StartedAt) {
		t.Fatalf("run_started event = %+v", started)
	}
}

// The audit event of approved -> running is written before Rundeck is called,
// so nothing the run causes can appear in the timeline before it.
func TestRunStartedEventWrittenBeforeRunJob(t *testing.T) {
	svc, store, _, runner, _ := newTestService(t)
	var seen []requests.Event
	runner.setOnRun(func(options map[string]string) {
		evs, err := store.Events(context.Background(), options["request_id"])
		if err != nil {
			t.Errorf("Events: %v", err)
		}
		seen = evs
	})
	r := startStaging(t, svc)

	if len(seen) == 0 {
		t.Fatalf("RunJob saw no events")
	}
	last := seen[len(seen)-1]
	if last.Action != "run_started" || last.From != requests.StatusApproved || last.To != requests.StatusRunning || last.ActorSub != "system" {
		t.Fatalf("last event when RunJob was entered = %+v", last)
	}
	if got := actions(events(t, svc, alice, r.ID)); !reflect.DeepEqual(got, []string{"submitted", "auto_approved", "run_started"}) {
		t.Fatalf("events = %v, want no second run_started", got)
	}
}

func TestRunStartFailureMarksFailed(t *testing.T) {
	svc, store, tickets, runner, _ := newTestService(t)
	runner.setFailRun(errors.New("rundeck: status 503"))
	r := submit(t, svc, alice, "restart-service", stagingRestart())

	if r.Status != requests.StatusFailed {
		t.Fatalf("status = %s, want failed", r.Status)
	}
	if r.FinishedAt.IsZero() {
		t.Fatalf("FinishedAt not set")
	}
	got := actions(events(t, svc, alice, r.ID))
	if !reflect.DeepEqual(got, []string{"submitted", "auto_approved", "run_started", "failed"}) {
		t.Fatalf("events = %v, want exactly one run_started then failed", got)
	}
	if r.RundeckExecID != "" {
		t.Fatalf("RundeckExecID = %q, want empty", r.RundeckExecID)
	}
	last := lastEvent(t, store, r.ID)
	if !strings.Contains(last.Detail, "rundeck start failed") || !strings.Contains(last.Detail, "status 503") || last.ActorSub != "system" {
		t.Fatalf("last event = %+v", last)
	}
	trs := tickets.transitionCalls()
	if len(trs) != 2 || trs[1].Name != "Resolve" {
		t.Fatalf("transitions = %+v, want Start progress then Resolve", trs)
	}
}

func TestPollOnceSucceeded(t *testing.T) {
	svc, store, tickets, runner, _ := newTestService(t)
	r := startStaging(t, svc)
	runner.script("1", "succeeded")

	st := poll(t, svc)
	if st.Finished != 1 || st.Failed != 0 || st.Errors != 0 {
		t.Fatalf("stats = %+v", st)
	}
	got := load(t, store, r.ID)
	if got.Status != requests.StatusSucceeded || got.RundeckStatus != "succeeded" || got.FinishedAt.IsZero() {
		t.Fatalf("request = %s %q finished %v", got.Status, got.RundeckStatus, got.FinishedAt)
	}
	if last := lastEvent(t, store, r.ID); last.Action != "succeeded" || last.ActorSub != "system" {
		t.Fatalf("last event = %+v", last)
	}
	trs := tickets.transitionCalls()
	if len(trs) == 0 || trs[len(trs)-1] != (transitionCall{"NW-1", "Resolve"}) {
		t.Fatalf("transitions = %+v", trs)
	}
}

func TestPollOnceMapsTerminalStatuses(t *testing.T) {
	for _, status := range []string{"failed", "aborted", "timedout", "other"} {
		t.Run(status, func(t *testing.T) {
			svc, store, _, runner, _ := newTestService(t)
			r := startStaging(t, svc)
			runner.script("1", status)

			st := poll(t, svc)
			if st.Failed != 1 || st.Finished != 0 {
				t.Fatalf("stats = %+v", st)
			}
			got := load(t, store, r.ID)
			if got.Status != requests.StatusFailed || got.RundeckStatus != status {
				t.Fatalf("status %s rundeck %q", got.Status, got.RundeckStatus)
			}
			if last := lastEvent(t, store, r.ID); last.Action != "failed" || last.Detail != "rundeck status: "+status {
				t.Fatalf("last event = %+v", last)
			}
		})
	}
}

func TestPollOnceKeepsRunning(t *testing.T) {
	for _, status := range []string{"running", "scheduled", "retried"} {
		t.Run(status, func(t *testing.T) {
			svc, store, _, runner, clock := newTestService(t)
			r := startStaging(t, svc)
			runner.script("1", status)
			clock.Advance(59 * time.Minute)

			if st := poll(t, svc); st != (requests.PollStats{}) {
				t.Fatalf("stats = %+v, want zero", st)
			}
			if got := load(t, store, r.ID); got.Status != requests.StatusRunning {
				t.Fatalf("status = %s, want running", got.Status)
			}
		})
	}
}

func TestPollOnceRunTimeout(t *testing.T) {
	svc, store, _, runner, clock := newTestService(t)
	r := startStaging(t, svc)
	runner.script("1", "running")
	clock.Advance(61 * time.Minute)

	if st := poll(t, svc); st.Failed != 1 {
		t.Fatalf("stats = %+v", st)
	}
	if got := load(t, store, r.ID); got.Status != requests.StatusFailed {
		t.Fatalf("status = %s, want failed", got.Status)
	}
	if last := lastEvent(t, store, r.ID); last.Detail != "run_timeout" || last.ActorSub != "system" {
		t.Fatalf("last event = %+v", last)
	}
}

func TestPollOnceRunTimeoutWhenStatusCallFails(t *testing.T) {
	svc, store, _, _, clock := newTestService(t)
	r := startStaging(t, svc) // no status scripted: every status call fails
	clock.Advance(61 * time.Minute)

	st := poll(t, svc)
	if st.Errors != 1 || st.Failed != 1 {
		t.Fatalf("stats = %+v", st)
	}
	if last := lastEvent(t, store, r.ID); last.Detail != "run_timeout" {
		t.Fatalf("last event = %+v", last)
	}
}

// Review Focus 3: a crash between approved -> running and the Rundeck call
// leaves a running request with no execution id.
func TestPollOnceFailsRunningWithoutExecIDAfterStartTimeout(t *testing.T) {
	svc, store, _, runner, clock := newTestService(t)
	now := clock.Now()
	insert(t, store, requests.Request{ID: "stuck", Status: requests.StatusRunning, StartedAt: now.Add(-3 * time.Minute)})
	insert(t, store, requests.Request{ID: "fresh", Status: requests.StatusRunning, StartedAt: now.Add(-1 * time.Minute)})

	st := poll(t, svc)
	if st.Failed != 1 || st.Errors != 0 {
		t.Fatalf("stats = %+v", st)
	}
	stuck := load(t, store, "stuck")
	if stuck.Status != requests.StatusFailed || stuck.FinishedAt.IsZero() {
		t.Fatalf("stuck = %s finished %v", stuck.Status, stuck.FinishedAt)
	}
	last := lastEvent(t, store, "stuck")
	if last.Action != "failed" || last.Detail != "start_timeout" || last.ActorSub != "system" || last.From != requests.StatusRunning {
		t.Fatalf("last event = %+v", last)
	}
	if fresh := load(t, store, "fresh"); fresh.Status != requests.StatusRunning {
		t.Fatalf("fresh = %s, want running", fresh.Status)
	}
	if n := len(runner.runCalls()); n != 0 {
		t.Fatalf("RunJob calls = %d, want 0", n)
	}
}

func TestPollOnceStartsApproved(t *testing.T) {
	svc, store, _, runner, _ := newTestService(t)
	insert(t, store, requests.Request{ID: "a1", Status: requests.StatusApproved})
	runner.script("1", "running")

	if st := poll(t, svc); st.Started != 1 || st.Errors != 0 {
		t.Fatalf("stats = %+v", st)
	}
	got := load(t, store, "a1")
	if got.Status != requests.StatusRunning || got.RundeckExecID != "1" {
		t.Fatalf("a1 = %s exec %q", got.Status, got.RundeckExecID)
	}
	if st := poll(t, svc); st.Started != 0 {
		t.Fatalf("second pass stats = %+v", st)
	}
	runs := runner.runCalls()
	if len(runs) != 1 || runs[0].Options["request_id"] != "a1" {
		t.Fatalf("runs = %+v, want one for a1", runs)
	}
}

func TestConcurrentStartRunsJobOnce(t *testing.T) {
	svc, store, _, runner, _ := newTestService(t)
	insert(t, store, requests.Request{ID: "a1", Status: requests.StatusApproved})
	runner.script("1", "running")

	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			<-start
			if _, err := svc.PollOnce(context.Background()); err != nil {
				t.Errorf("PollOnce: %v", err)
			}
		})
	}
	close(start)
	wg.Wait()

	if n := len(runner.runCalls()); n != 1 {
		t.Fatalf("RunJob calls = %d, want 1", n)
	}
	if got := load(t, store, "a1"); got.Status != requests.StatusRunning || got.RundeckExecID != "1" {
		t.Fatalf("a1 = %s exec %q", got.Status, got.RundeckExecID)
	}
}

func TestPollOnceAdvancesStaleSubmitted(t *testing.T) {
	svc, store, _, _, clock := newTestService(t)
	insert(t, store, requests.Request{ID: "old", Status: requests.StatusSubmitted, Fields: prodRestart()})
	clock.Advance(2 * time.Minute)
	insert(t, store, requests.Request{ID: "new", Status: requests.StatusSubmitted, Fields: prodRestart()})
	clock.Advance(time.Minute)

	if st := poll(t, svc); st.Errors != 0 {
		t.Fatalf("stats = %+v", st)
	}
	if got := load(t, store, "old"); got.Status != requests.StatusPendingApproval {
		t.Fatalf("old = %s, want pending_approval", got.Status)
	}
	if last := lastEvent(t, store, "old"); last.Action != "sent_for_approval" || last.ActorSub != "system" {
		t.Fatalf("old last event = %+v", last)
	}
	if got := load(t, store, "new"); got.Status != requests.StatusSubmitted {
		t.Fatalf("new = %s, want submitted", got.Status)
	}
}

func TestPollOnceStaleStagingSubmittedStartsRun(t *testing.T) {
	svc, store, _, runner, clock := newTestService(t)
	insert(t, store, requests.Request{ID: "old", Status: requests.StatusSubmitted})
	runner.script("1", "running")
	clock.Advance(3 * time.Minute)

	if st := poll(t, svc); st.Started != 1 || st.Errors != 0 {
		t.Fatalf("stats = %+v", st)
	}
	if got := load(t, store, "old"); got.Status != requests.StatusRunning {
		t.Fatalf("old = %s, want running", got.Status)
	}
	if n := len(runner.runCalls()); n != 1 {
		t.Fatalf("RunJob calls = %d, want 1", n)
	}
}

func TestJiraRetryCreateThenComments(t *testing.T) {
	svc, store, tickets, runner, clock := newTestService(t)
	tickets.setFailCreate(1)
	r := startStaging(t, svc)
	runner.script("1", "running")

	got := load(t, store, r.ID)
	if got.JiraKey != "" || got.JiraAttempts != 1 || !got.JiraNextAttempt.Equal(testStart.Add(30*time.Second)) {
		t.Fatalf("after Submit: key %q attempts %d next %v", got.JiraKey, got.JiraAttempts, got.JiraNextAttempt)
	}
	if n := len(tickets.createCalls()); n != 1 {
		t.Fatalf("CreateTicket calls = %d, want 1 (the run start must not retry inside the backoff)", n)
	}
	if len(got.JiraOutbox) != 3 {
		t.Fatalf("outbox = %+v, want 3 ops", got.JiraOutbox)
	}

	clock.Advance(10 * time.Second)
	if st := poll(t, svc); st.JiraSynced != 0 {
		t.Fatalf("+10s stats = %+v", st)
	}
	if n := len(tickets.createCalls()); n != 1 {
		t.Fatalf("+10s CreateTicket calls = %d, want 1", n)
	}

	clock.Advance(21 * time.Second)
	if st := poll(t, svc); st.JiraSynced != 1 {
		t.Fatalf("+31s stats = %+v", st)
	}
	got = load(t, store, r.ID)
	if got.JiraKey != "NW-1" || len(got.JiraOutbox) != 0 || got.JiraAttempts != 0 || !got.JiraNextAttempt.IsZero() {
		t.Fatalf("after retry: key %q outbox %v attempts %d next %v", got.JiraKey, got.JiraOutbox, got.JiraAttempts, got.JiraNextAttempt)
	}
	var bodies []string
	for _, c := range tickets.commentCalls() {
		bodies = append(bodies, c.Body)
	}
	want := []string{
		"Status changed from submitted to approved by Portal.",
		"Status changed from approved to running by Portal.",
	}
	if !reflect.DeepEqual(bodies, want) {
		t.Fatalf("comments = %q, want %q", bodies, want)
	}
	if trs := tickets.transitionCalls(); len(trs) != 1 || trs[0] != (transitionCall{"NW-1", "Start progress"}) {
		t.Fatalf("transitions = %+v", trs)
	}
}

func TestJiraBackoff(t *testing.T) {
	cases := map[int]time.Duration{
		-1: 30 * time.Second, 0: 30 * time.Second,
		1: 30 * time.Second, 2: time.Minute, 3: 2 * time.Minute, 6: 16 * time.Minute,
		7: 30 * time.Minute, 10: 30 * time.Minute, 64: 30 * time.Minute, 1000: 30 * time.Minute,
	}
	for attempts, want := range cases {
		if got := requests.JiraBackoff(attempts); got != want {
			t.Errorf("JiraBackoff(%d) = %v, want %v", attempts, got, want)
		}
	}
}

func TestJiraOrderPreserved(t *testing.T) {
	svc, store, tickets, _, clock := newTestService(t)
	ctx := context.Background()
	r := submit(t, svc, alice, "restart-service", prodRestart())
	tickets.setFailComment(1)

	if _, err := svc.Reject(ctx, bob, r.ID, "No"); err != nil {
		t.Fatalf("Reject: %v", err)
	}
	if trs := tickets.transitionCalls(); len(trs) != 0 {
		t.Fatalf("transitions = %+v, want none: the comment before it failed", trs)
	}
	got := load(t, store, r.ID)
	if len(got.JiraOutbox) != 2 || got.JiraOutbox[0].Kind != requests.JiraOpComment || got.JiraOutbox[1].Kind != requests.JiraOpTransition {
		t.Fatalf("outbox = %+v", got.JiraOutbox)
	}

	clock.Advance(31 * time.Second)
	if st := poll(t, svc); st.JiraSynced != 1 {
		t.Fatalf("stats = %+v", st)
	}
	comments := tickets.commentCalls()
	if last := comments[len(comments)-1]; !strings.Contains(last.Body, "to rejected") {
		t.Fatalf("last comment = %q", last.Body)
	}
	if trs := tickets.transitionCalls(); len(trs) != 1 || trs[0].Name != "Decline" {
		t.Fatalf("transitions = %+v", trs)
	}
	if got := load(t, store, r.ID); len(got.JiraOutbox) != 0 || got.JiraAttempts != 0 {
		t.Fatalf("outbox %v attempts %d", got.JiraOutbox, got.JiraAttempts)
	}
}

func TestJiraTemporaryErrorStopsSyncAndBacksOff(t *testing.T) {
	svc, store, tickets, _, clock := newTestService(t)
	r := submit(t, svc, alice, "restart-service", prodRestart())
	tickets.setFailComment(2) // errFake is not permanent, as a 401 is not

	if _, err := svc.Cancel(context.Background(), alice, r.ID, ""); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	got := load(t, store, r.ID)
	if got.JiraAttempts != 1 || !got.JiraNextAttempt.Equal(clock.Now().Add(30*time.Second)) || len(got.JiraOutbox) != 2 {
		t.Fatalf("after 1st failure: attempts %d next %v outbox %v", got.JiraAttempts, got.JiraNextAttempt, got.JiraOutbox)
	}

	clock.Advance(30 * time.Second)
	poll(t, svc)
	got = load(t, store, r.ID)
	if got.JiraAttempts != 2 || !got.JiraNextAttempt.Equal(clock.Now().Add(time.Minute)) || len(got.JiraOutbox) != 2 {
		t.Fatalf("after 2nd failure: attempts %d next %v outbox %v", got.JiraAttempts, got.JiraNextAttempt, got.JiraOutbox)
	}
	if trs := tickets.transitionCalls(); len(trs) != 0 {
		t.Fatalf("transitions = %+v, want none", trs)
	}

	clock.Advance(time.Minute)
	poll(t, svc)
	if got := load(t, store, r.ID); len(got.JiraOutbox) != 0 || got.JiraAttempts != 0 {
		t.Fatalf("after recovery: outbox %v attempts %d", got.JiraOutbox, got.JiraAttempts)
	}
}

func TestJiraPermanentCommentErrorDropped(t *testing.T) {
	svc, store, tickets, _, _ := newTestService(t)
	r := submit(t, svc, alice, "restart-service", prodRestart())
	tickets.setPermanentComment(1)

	if _, err := svc.Reject(context.Background(), bob, r.ID, "No"); err != nil {
		t.Fatalf("Reject: %v", err)
	}
	if trs := tickets.transitionCalls(); len(trs) != 1 || trs[0].Name != "Decline" {
		t.Fatalf("transitions = %+v, want Decline sent after the dropped comment", trs)
	}
	got := load(t, store, r.ID)
	if len(got.JiraOutbox) != 0 || got.JiraAttempts != 0 || !got.JiraNextAttempt.IsZero() {
		t.Fatalf("outbox %v attempts %d next %v", got.JiraOutbox, got.JiraAttempts, got.JiraNextAttempt)
	}
}

func TestJiraTransitionNotFoundDropped(t *testing.T) {
	svc, store, tickets, runner, clock := newTestService(t)
	ctx := context.Background()
	r := startStaging(t, svc)
	tickets.setTransitionMissing("Resolve")
	runner.script("1", "succeeded")

	// Jira is in backoff while the run ends, so the Resolve transition and a
	// comment after it wait in the outbox together.
	if _, err := store.Modify(ctx, r.ID, func(x *requests.Request) {
		x.JiraAttempts, x.JiraNextAttempt = 1, clock.Now().Add(time.Minute)
	}); err != nil {
		t.Fatalf("Modify: %v", err)
	}
	poll(t, svc)
	if _, err := store.Modify(ctx, r.ID, func(x *requests.Request) {
		x.JiraOutbox = append(x.JiraOutbox, requests.JiraOp{Kind: requests.JiraOpComment, Body: "later note"})
	}); err != nil {
		t.Fatalf("Modify: %v", err)
	}
	if got := load(t, store, r.ID); len(got.JiraOutbox) != 3 || got.JiraOutbox[1].Body != "succeeded" {
		t.Fatalf("outbox = %+v, want comment, transition, later note", got.JiraOutbox)
	}

	clock.Advance(2 * time.Minute)
	if st := poll(t, svc); st.JiraSynced != 1 {
		t.Fatalf("stats = %+v", st)
	}
	trs := tickets.transitionCalls()
	if trs[len(trs)-1].Name != "Resolve" {
		t.Fatalf("transitions = %+v, want Resolve tried", trs)
	}
	comments := tickets.commentCalls()
	if comments[len(comments)-1].Body != "later note" {
		t.Fatalf("last comment = %q, want the op after the dropped transition", comments[len(comments)-1].Body)
	}
	got := load(t, store, r.ID)
	if len(got.JiraOutbox) != 0 || got.JiraAttempts != 0 {
		t.Fatalf("outbox %v attempts %d", got.JiraOutbox, got.JiraAttempts)
	}
	pending, err := store.ListJiraPending(ctx, clock.Now().Add(time.Hour))
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending = %v, %v; want none", pending, err)
	}
}

func TestRundeckStatusErrorContinues(t *testing.T) {
	svc, store, _, runner, _ := newTestService(t)
	r1 := startStaging(t, svc)
	r2 := startStaging(t, svc)
	runner.script(r2.RundeckExecID, "succeeded") // r1's status call fails

	st := poll(t, svc)
	if st.Errors != 1 || st.Finished != 1 {
		t.Fatalf("stats = %+v", st)
	}
	if got := load(t, store, r1.ID); got.Status != requests.StatusRunning {
		t.Fatalf("r1 = %s, want running", got.Status)
	}
	if got := load(t, store, r2.ID); got.Status != requests.StatusSucceeded {
		t.Fatalf("r2 = %s, want succeeded", got.Status)
	}
}

func TestPollOnceCountsLocalJiraSyncFailure(t *testing.T) {
	var fm *failModify
	svc, store, tickets, _, clock := newTestServiceWith(t, func(m *memstore.Store) requests.Store {
		fm = &failModify{Store: m}
		return fm
	})
	ctx := context.Background()
	r1 := submit(t, svc, alice, "restart-service", prodRestart())
	r2 := submit(t, svc, alice, "restart-service", prodRestart())
	tickets.setFailComment(2) // each Reject's first comment fails: both wait in backoff
	for _, r := range []requests.Request{r1, r2} {
		if _, err := svc.Reject(ctx, bob, r.ID, "No"); err != nil {
			t.Fatalf("Reject %s: %v", r.ID, err)
		}
	}
	for _, r := range []requests.Request{r1, r2} {
		if got := load(t, store, r.ID); got.JiraKey == "" || len(got.JiraOutbox) != 2 || got.JiraAttempts != 1 {
			t.Fatalf("%s before poll: key %q outbox %v attempts %d", r.ID, got.JiraKey, got.JiraOutbox, got.JiraAttempts)
		}
	}

	fm.failFor(r1.ID) // r1's comment is sent, then removing it from the queue fails
	clock.Advance(31 * time.Second)
	st := poll(t, svc)
	if st.Errors != 1 || st.JiraSynced != 1 {
		t.Fatalf("stats = %+v, want Errors 1 and JiraSynced 1", st)
	}
	if got := load(t, store, r1.ID); len(got.JiraOutbox) != 2 {
		t.Fatalf("r1 outbox = %v, want both ops still queued", got.JiraOutbox)
	}
	if got := load(t, store, r2.ID); len(got.JiraOutbox) != 0 || got.JiraAttempts != 0 || !got.JiraNextAttempt.IsZero() {
		t.Fatalf("r2: outbox %v attempts %d next %v, want fully synced", got.JiraOutbox, got.JiraAttempts, got.JiraNextAttempt)
	}
}

// listSignal tells the test each time the service has listed the requests
// waiting for Jira, so concurrent passes can be lined up without sleeping.
type listSignal struct {
	*memstore.Store
	listed chan struct{}
}

func (l listSignal) ListJiraPending(ctx context.Context, now time.Time) ([]requests.Request, error) {
	rs, err := l.Store.ListJiraPending(ctx, now)
	l.listed <- struct{}{}
	return rs, err
}

func TestConcurrentJiraSyncCreatesOneTicket(t *testing.T) {
	const passes = 5
	listed := make(chan struct{}, passes)
	svc, store, tickets, runner, clock := newTestServiceWith(t, func(m *memstore.Store) requests.Store {
		return listSignal{Store: m, listed: listed}
	})
	ctx := context.Background()
	tickets.setFailCreate(1)
	r := submit(t, svc, alice, "restart-service", prodRestart())
	if _, err := svc.Approve(ctx, bob, r.ID, ""); err != nil { // queued: Jira is in backoff
		t.Fatalf("Approve: %v", err)
	}
	runner.script("1", "running")
	queued := load(t, store, r.ID).JiraOutbox
	if len(queued) != 4 {
		t.Fatalf("outbox = %+v, want 4 ops", queued)
	}
	clock.Advance(31 * time.Second)

	entered, release := tickets.gateCreate(passes)
	var wg sync.WaitGroup
	for range passes {
		wg.Go(func() {
			if _, err := svc.PollOnce(ctx); err != nil {
				t.Errorf("PollOnce: %v", err)
			}
		})
	}
	// Every pass has listed the request as still lacking a ticket, and one of
	// them is inside CreateTicket.
	for range passes {
		<-listed
	}
	<-entered
	release()
	wg.Wait()

	if n := len(tickets.createCalls()); n != 2 {
		t.Fatalf("CreateTicket calls = %d, want 2 (the failed one and one retry)", n)
	}
	seen := map[string]int{}
	for _, c := range tickets.commentCalls() {
		seen[c.Body]++
	}
	for _, op := range queued {
		if op.Kind == requests.JiraOpComment && seen[op.Body] != 1 {
			t.Errorf("comment %q sent %d times, want 1", op.Body, seen[op.Body])
		}
	}
	if trs := tickets.transitionCalls(); len(trs) != 1 {
		t.Fatalf("transitions = %+v, want 1", trs)
	}
	if got := load(t, store, r.ID); got.JiraKey != "NW-1" || len(got.JiraOutbox) != 0 {
		t.Fatalf("key %q outbox %v", got.JiraKey, got.JiraOutbox)
	}
}
