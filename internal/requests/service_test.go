package requests_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/policy"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
)

func prodRestart() map[string]any {
	return map[string]any{"service": "checkout-api", "environment": "production", "reason": "Pods keep crashing"}
}

func stagingRestart() map[string]any {
	return map[string]any{"service": "checkout-api", "environment": "staging", "reason": "Pods keep crashing"}
}

func submit(t *testing.T, svc *requests.Service, p auth.Principal, item string, fields map[string]any) requests.Request {
	t.Helper()
	r, created, err := svc.Submit(context.Background(), p, item, fields, "")
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if !created {
		t.Fatalf("Submit: created = false")
	}
	return r
}

func actions(evs []requests.Event) []string {
	out := make([]string, len(evs))
	for i, e := range evs {
		out[i] = e.Action
	}
	return out
}

func events(t *testing.T, svc *requests.Service, p auth.Principal, id string) []requests.Event {
	t.Helper()
	_, evs, err := svc.Get(context.Background(), p, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return evs
}

func wantValidation(t *testing.T, err error, want catalog.FieldErrors) {
	t.Helper()
	var ve *requests.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want *ValidationError", err)
	}
	if !reflect.DeepEqual(ve.Fields, want) {
		t.Fatalf("Fields = %v, want %v", ve.Fields, want)
	}
}

func TestSubmitProductionRestartWaitsForApproval(t *testing.T) {
	svc, _, tickets, _, _ := newTestService(t)
	r := submit(t, svc, alice, "restart-service", prodRestart())

	if r.Status != requests.StatusPendingApproval {
		t.Fatalf("status = %s, want pending_approval", r.Status)
	}
	if r.ID != "r1" || r.RequesterSub != "u-alice" || r.RequesterName != "Alice Petrova" {
		t.Fatalf("request = %+v", r)
	}
	if got := actions(events(t, svc, alice, r.ID)); !reflect.DeepEqual(got, []string{"submitted", "sent_for_approval"}) {
		t.Fatalf("events = %v", got)
	}
	creates := tickets.createCalls()
	if len(creates) != 1 {
		t.Fatalf("CreateTicket calls = %d, want 1", len(creates))
	}
	c := creates[0]
	if c.RequestTypeID != "12" || c.Summary != "Restart a service: checkout-api / production" {
		t.Fatalf("CreateTicket = %+v", c)
	}
	for _, want := range []string{"Alice Petrova", "service: checkout-api", "environment: production", "reason: Pods keep crashing", "Portal request r1"} {
		if !strings.Contains(c.Description, want) {
			t.Errorf("description %q lacks %q", c.Description, want)
		}
	}
	if r.JiraKey != "NW-1" {
		t.Fatalf("JiraKey = %q, want NW-1", r.JiraKey)
	}
	if len(r.JiraOutbox) != 0 {
		t.Fatalf("outbox = %v, want empty after sync", r.JiraOutbox)
	}
	comments := tickets.commentCalls()
	if len(comments) != 1 || comments[0].Key != "NW-1" || comments[0].Body != "Status changed from submitted to pending_approval by Portal." {
		t.Fatalf("comments = %+v", comments)
	}
}

func TestSubmitStagingRestartAutoApproved(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	r := submit(t, svc, alice, "restart-service", stagingRestart())

	if r.Status != requests.StatusRunning || r.RundeckExecID != "1" {
		t.Fatalf("status = %s, exec id = %q; want running, 1", r.Status, r.RundeckExecID)
	}
	evs := events(t, svc, alice, r.ID)
	if got := actions(evs); !reflect.DeepEqual(got, []string{"submitted", "auto_approved", "run_started"}) {
		t.Fatalf("events = %v", got)
	}
	if evs[0].ActorSub != "u-alice" || evs[1].ActorSub != "system" || evs[1].ActorName != "Portal" {
		t.Fatalf("actors = %+v", evs)
	}
	if evs[1].From != requests.StatusSubmitted || evs[1].To != requests.StatusApproved {
		t.Fatalf("auto_approved event = %+v", evs[1])
	}
}

func TestSubmitValidationError(t *testing.T) {
	svc, store, tickets, _, _ := newTestService(t)
	_, _, err := svc.Submit(context.Background(), alice, "access-request", map[string]any{
		"application": "grafana", "role": "read",
		"justification": "Need dashboards for on-call", "duration_days": "30",
	}, "")
	wantValidation(t, err, catalog.FieldErrors{"duration_days": catalog.ErrNotInteger})

	all, _ := store.ListAll(context.Background())
	if len(all) != 0 {
		t.Fatalf("stored %d requests, want 0", len(all))
	}
	if len(tickets.createCalls()) != 0 {
		t.Fatalf("CreateTicket called")
	}
}

func TestSubmitUnknownItem(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	_, _, err := svc.Submit(context.Background(), alice, "make-coffee", map[string]any{}, "")
	wantValidation(t, err, catalog.FieldErrors{"catalogItemId": catalog.ErrUnknown})
}

func TestSubmitNormalizesAliases(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	f := prodRestart()
	f["environment"] = "prod"
	r := submit(t, svc, alice, "restart-service", f)
	if r.Fields["environment"] != "production" {
		t.Fatalf("environment = %v, want production", r.Fields["environment"])
	}
	if r.Status != requests.StatusPendingApproval {
		t.Fatalf("status = %s, want pending_approval", r.Status)
	}
}

func TestSubmitWholeNumberAutoApprovedAndLargeNeedsApproval(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	small := submit(t, svc, alice, "dev-environment", map[string]any{"name": "feature-x", "ttl_hours": float64(24), "size": "small"})
	if small.Status != requests.StatusRunning || small.Fields["ttl_hours"] != 24 || small.Fields["size"] != "S" {
		t.Fatalf("small = %s %v", small.Status, small.Fields)
	}
	large := submit(t, svc, alice, "dev-environment", map[string]any{"name": "feature-y", "ttl_hours": float64(48), "size": "M"})
	if large.Status != requests.StatusPendingApproval {
		t.Fatalf("large status = %s, want pending_approval", large.Status)
	}
}

func TestSubmitIdempotentReturnsFirst(t *testing.T) {
	svc, _, tickets, _, _ := newTestService(t)
	ctx := context.Background()
	first, created, err := svc.Submit(ctx, alice, "restart-service", prodRestart(), "key-1")
	if err != nil || !created {
		t.Fatalf("first Submit: created=%v err=%v", created, err)
	}
	second, created, err := svc.Submit(ctx, alice, "restart-service", prodRestart(), "key-1")
	if err != nil {
		t.Fatalf("second Submit: %v", err)
	}
	if created {
		t.Fatalf("second Submit: created = true")
	}
	if second.ID != first.ID {
		t.Fatalf("second ID = %s, want %s", second.ID, first.ID)
	}
	if n := len(tickets.createCalls()); n != 1 {
		t.Fatalf("CreateTicket calls = %d, want 1", n)
	}
	if got := actions(events(t, svc, alice, first.ID)); len(got) != 2 {
		t.Fatalf("events = %v, want 2", got)
	}
}

func TestSubmitSameKeyTwoUsersCreatesTwo(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	ctx := context.Background()
	a, createdA, err := svc.Submit(ctx, alice, "restart-service", prodRestart(), "shared-key")
	if err != nil || !createdA {
		t.Fatalf("alice Submit: created=%v err=%v", createdA, err)
	}
	b, createdB, err := svc.Submit(ctx, bob, "restart-service", prodRestart(), "shared-key")
	if err != nil || !createdB {
		t.Fatalf("bob Submit: created=%v err=%v", createdB, err)
	}
	if a.ID == b.ID || b.RequesterSub != "u-bob" {
		t.Fatalf("alice %s (%s), bob %s (%s)", a.ID, a.RequesterSub, b.ID, b.RequesterSub)
	}
}

func TestSubmitJiraDownStillSaves(t *testing.T) {
	svc, store, tickets, _, clock := newTestService(t)
	tickets.setFailCreate(1)
	r := submit(t, svc, alice, "restart-service", prodRestart())
	if r.JiraKey != "" {
		t.Fatalf("JiraKey = %q, want empty", r.JiraKey)
	}
	ctx := context.Background()
	got, err := store.Get(ctx, r.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got.Status != requests.StatusPendingApproval {
		t.Fatalf("status = %s", got.Status)
	}
	if now := clock.Now(); got.JiraNextAttempt.After(now) {
		clock.Advance(got.JiraNextAttempt.Sub(now))
	}
	clock.Advance(time.Second)
	pending, err := store.ListJiraPending(ctx, clock.Now())
	if err != nil {
		t.Fatalf("ListJiraPending: %v", err)
	}
	if len(pending) != 1 || pending[0].ID != r.ID {
		t.Fatalf("pending = %v, want [%s]", pending, r.ID)
	}
	if len(pending[0].JiraOutbox) == 0 {
		t.Fatalf("outbox empty, want the status comment kept for retry")
	}
}

func TestApproveByApprover(t *testing.T) {
	svc, _, tickets, _, _ := newTestService(t)
	r := submit(t, svc, alice, "restart-service", prodRestart())
	got, err := svc.Approve(context.Background(), bob, r.ID, "")
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if got.Status != requests.StatusRunning {
		t.Fatalf("status = %s, want running", got.Status)
	}
	evs := events(t, svc, alice, r.ID)
	if got := actions(evs); !reflect.DeepEqual(got, []string{"submitted", "sent_for_approval", "approved", "run_started"}) {
		t.Fatalf("events = %v", got)
	}
	approved := evs[2]
	if approved.ActorName != "Bob Ivanov" || approved.ActorSub != "u-bob" {
		t.Fatalf("approved event = %+v", approved)
	}
	comments := tickets.commentCalls()
	if len(comments) < 2 || comments[len(comments)-2].Body != "Status changed from pending_approval to approved by Bob Ivanov." {
		t.Fatalf("comments = %+v", comments)
	}
}

func TestApproveOwnRequestSelfApproval(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	r := submit(t, svc, bob, "restart-service", prodRestart())
	_, err := svc.Approve(context.Background(), bob, r.ID, "")
	if !errors.Is(err, policy.ErrSelfApproval) {
		t.Fatalf("err = %v, want ErrSelfApproval", err)
	}
}

func TestApproveByRequesterForbidden(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	r := submit(t, svc, alice, "restart-service", prodRestart())
	_, err := svc.Approve(context.Background(), alice, r.ID, "")
	if !errors.Is(err, policy.ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
}

func TestApproveTwiceConflict(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	r := submit(t, svc, alice, "restart-service", prodRestart())
	if _, err := svc.Approve(context.Background(), bob, r.ID, ""); err != nil {
		t.Fatalf("first Approve: %v", err)
	}
	_, err := svc.Approve(context.Background(), bob, r.ID, "")
	if !errors.Is(err, requests.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
}

func TestRejectRequiresComment(t *testing.T) {
	svc, _, tickets, _, clock := newTestService(t)
	ctx := context.Background()
	r := submit(t, svc, alice, "restart-service", prodRestart())

	_, err := svc.Reject(ctx, bob, r.ID, "  ")
	wantValidation(t, err, catalog.FieldErrors{"comment": catalog.ErrRequired})
	_, err = svc.Reject(ctx, bob, r.ID, strings.Repeat("я", 501))
	wantValidation(t, err, catalog.FieldErrors{"comment": catalog.ErrTooLong})

	clock.Advance(time.Minute)
	got, err := svc.Reject(ctx, bob, r.ID, " Use staging first ")
	if err != nil {
		t.Fatalf("Reject: %v", err)
	}
	if got.Status != requests.StatusRejected {
		t.Fatalf("status = %s, want rejected", got.Status)
	}
	if !got.FinishedAt.Equal(clock.Now()) {
		t.Fatalf("FinishedAt = %v, want %v", got.FinishedAt, clock.Now())
	}
	evs := events(t, svc, alice, r.ID)
	last := evs[len(evs)-1]
	if last.Action != "rejected" || last.Comment != "Use staging first" {
		t.Fatalf("last event = %+v", last)
	}
	comments := tickets.commentCalls()
	if want := "Status changed from pending_approval to rejected by Bob Ivanov.\n\nComment: Use staging first"; comments[len(comments)-1].Body != want {
		t.Fatalf("last comment = %q, want %q", comments[len(comments)-1].Body, want)
	}
	trs := tickets.transitionCalls()
	if len(trs) != 1 || trs[0] != (transitionCall{"NW-1", "Decline"}) {
		t.Fatalf("transitions = %+v", trs)
	}
}

func TestCancelOwnPending(t *testing.T) {
	svc, _, tickets, _, _ := newTestService(t)
	r := submit(t, svc, alice, "restart-service", prodRestart())
	got, err := svc.Cancel(context.Background(), alice, r.ID, "")
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if got.Status != requests.StatusCancelled {
		t.Fatalf("status = %s, want cancelled", got.Status)
	}
	evs := events(t, svc, alice, r.ID)
	if last := evs[len(evs)-1]; last.Action != "cancelled" || last.ActorSub != "u-alice" {
		t.Fatalf("last event = %+v", last)
	}
	if trs := tickets.transitionCalls(); len(trs) != 1 || trs[0].Name != "Cancel" {
		t.Fatalf("transitions = %+v", trs)
	}
}

func TestCancelCommentTooLong(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	r := submit(t, svc, alice, "restart-service", prodRestart())
	_, err := svc.Cancel(context.Background(), alice, r.ID, strings.Repeat("x", 501))
	wantValidation(t, err, catalog.FieldErrors{"comment": catalog.ErrTooLong})
}

func TestCancelOthersNotFound(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	r := submit(t, svc, bob, "restart-service", prodRestart())
	_, err := svc.Cancel(context.Background(), alice, r.ID, "")
	if !errors.Is(err, requests.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestApproverCannotCancelOthers(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	r := submit(t, svc, alice, "restart-service", prodRestart())
	_, err := svc.Cancel(context.Background(), bob, r.ID, "")
	if !errors.Is(err, policy.ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
}

func TestAdminCancelsAny(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	r := submit(t, svc, alice, "restart-service", prodRestart())
	got, err := svc.Cancel(context.Background(), carol, r.ID, "Duplicate")
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if got.Status != requests.StatusCancelled {
		t.Fatalf("status = %s, want cancelled", got.Status)
	}
}

func TestCancelFinalConflict(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	ctx := context.Background()
	r := submit(t, svc, alice, "restart-service", prodRestart())
	if _, err := svc.Reject(ctx, bob, r.ID, "No"); err != nil {
		t.Fatalf("Reject: %v", err)
	}
	_, err := svc.Cancel(ctx, alice, r.ID, "")
	if !errors.Is(err, requests.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
}

func TestGetHidesOthersRequests(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	ctx := context.Background()
	bobs := submit(t, svc, bob, "restart-service", prodRestart())
	alices := submit(t, svc, alice, "restart-service", prodRestart())

	if _, _, err := svc.Get(ctx, alice, bobs.ID); !errors.Is(err, requests.ErrNotFound) {
		t.Fatalf("alice Get bob's: err = %v, want ErrNotFound", err)
	}
	if _, _, err := svc.Get(ctx, alice, "nope"); !errors.Is(err, requests.ErrNotFound) {
		t.Fatalf("Get missing: err = %v, want ErrNotFound", err)
	}
	got, evs, err := svc.Get(ctx, bob, alices.ID)
	if err != nil {
		t.Fatalf("bob Get alice's: %v", err)
	}
	if got.ID != alices.ID || len(evs) != 2 {
		t.Fatalf("got %s with %d events", got.ID, len(evs))
	}
}

func TestApprovalsExcludesOwn(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	ctx := context.Background()
	bobs := submit(t, svc, bob, "restart-service", prodRestart())
	alices := submit(t, svc, alice, "restart-service", prodRestart())
	submit(t, svc, alice, "restart-service", stagingRestart()) // auto-approved, not pending

	list, err := svc.Approvals(ctx, bob)
	if err != nil {
		t.Fatalf("Approvals: %v", err)
	}
	if len(list) != 1 || list[0].ID != alices.ID {
		t.Fatalf("approvals = %v, want only %s (not %s)", list, alices.ID, bobs.ID)
	}
	if _, err := svc.Approvals(ctx, alice); !errors.Is(err, policy.ErrForbidden) {
		t.Fatalf("alice Approvals: err = %v, want ErrForbidden", err)
	}
}

func TestListAllAdminOnly(t *testing.T) {
	svc, _, _, _, _ := newTestService(t)
	ctx := context.Background()
	submit(t, svc, alice, "restart-service", prodRestart())
	submit(t, svc, bob, "restart-service", prodRestart())
	if _, err := svc.ListAll(ctx, bob); !errors.Is(err, policy.ErrForbidden) {
		t.Fatalf("bob ListAll: err = %v, want ErrForbidden", err)
	}
	all, err := svc.ListAll(ctx, carol)
	if err != nil || len(all) != 2 {
		t.Fatalf("carol ListAll: %d, %v", len(all), err)
	}
}

func TestAuditAdminOnly(t *testing.T) {
	svc, _, _, _, clock := newTestService(t)
	ctx := context.Background()
	r := submit(t, svc, alice, "restart-service", prodRestart())
	clock.Advance(time.Minute)
	if _, err := svc.Approve(ctx, bob, r.ID, ""); err != nil {
		t.Fatalf("Approve: %v", err)
	}

	if _, err := svc.Audit(ctx, alice, 10); !errors.Is(err, policy.ErrForbidden) {
		t.Fatalf("alice Audit: err = %v, want ErrForbidden", err)
	}
	evs, err := svc.Audit(ctx, carol, 10)
	if err != nil {
		t.Fatalf("carol Audit: %v", err)
	}
	if got := actions(evs); !reflect.DeepEqual(got, []string{"run_started", "approved", "sent_for_approval", "submitted"}) {
		t.Fatalf("audit = %v, want newest first", got)
	}
	for _, limit := range []int{0, -5} {
		evs, err := svc.Audit(ctx, carol, limit)
		if err != nil || len(evs) != 1 || evs[0].Action != "run_started" {
			t.Fatalf("Audit(limit=%d) = %v, %v; want the newest event only", limit, actions(evs), err)
		}
	}
}

func TestListMineNewestFirst(t *testing.T) {
	svc, _, _, _, clock := newTestService(t)
	first := submit(t, svc, alice, "restart-service", prodRestart())
	clock.Advance(time.Minute)
	submit(t, svc, bob, "restart-service", prodRestart())
	clock.Advance(time.Minute)
	second := submit(t, svc, alice, "restart-service", stagingRestart())

	list, err := svc.ListMine(context.Background(), alice)
	if err != nil {
		t.Fatalf("ListMine: %v", err)
	}
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		ids := make([]string, len(list))
		for i, r := range list {
			ids[i] = r.ID
		}
		t.Fatalf("ListMine = %v, want [%s %s]", ids, second.ID, first.ID)
	}
}

func TestNewServiceRejectsUnknownTransitionStatus(t *testing.T) {
	c, err := catalog.Parse([]byte(`{"items":[{"id":"x","title":"X","description":"d","fields":[],
		"approval":{"rule":"always"},"jira":{"requestTypeId":"1","transitions":{"done":"Resolve"}},
		"rundeck":{"jobId":"j"}}]}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	_, err = requests.NewService(requests.Deps{Store: nil, Catalog: c, Tickets: &fakeTickets{}, Runner: &fakeRunner{}})
	if err == nil {
		t.Fatalf("NewService accepted a nil store")
	}
	_, store, _, _, _ := newTestService(t)
	_, err = requests.NewService(requests.Deps{Store: store, Catalog: c, Tickets: &fakeTickets{}, Runner: &fakeRunner{}})
	if err == nil || !strings.Contains(err.Error(), "done") {
		t.Fatalf("err = %v, want an error naming the status %q", err, "done")
	}
}
